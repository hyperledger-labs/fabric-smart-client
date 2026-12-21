/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package chaguarpb_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"testing"
	"time"

	"github.com/Chaguar/common/api/applicationpb"
	msppb "github.com/hyperledger/fabric-protos-go-apiv2/msp"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/chaguarpb"
	"github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/transaction"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/fabricpb"
	fdrivermock "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/mock"
	vmock "github.com/hyperledger-labs/fabric-smart-client/internal/view/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

// chaguarNode is a Chaguar transaction manager wired to mocks that let its
// transactions endorse themselves with an X.509 identity.
type chaguarNode struct {
	manager  *transaction.Manager
	channel  *fdrivermock.Channel
	identity []byte
}

func newChaguarNode(t *testing.T) *chaguarNode {
	t.Helper()
	n := &chaguarNode{channel: &fdrivermock.Channel{}, identity: x509Identity(t, "Org1MSP")}
	rawTx, err := proto.Marshal(&applicationpb.Tx{Namespaces: []*applicationpb.TxNamespace{{
		NsId:        "ns1",
		BlindWrites: []*applicationpb.Write{{Key: []byte("k"), Value: []byte("v")}},
	}}})
	require.NoError(t, err)
	rwset := &fdrivermock.RWSet{}
	rwset.BytesReturns(rawTx, nil)
	vault := &fdrivermock.Vault{}
	vault.NewRWSetReturns(rwset, nil)
	vault.NewRWSetFromBytesReturns(rwset, nil)
	n.channel.VaultReturns(vault)
	n.channel.MetadataServiceReturns(&fdrivermock.MetadataService{})
	n.channel.ChannelMembershipReturns(certIDs{ChannelMembership: &fdrivermock.ChannelMembership{}})
	signer := &vmock.Signer{}
	signer.SignReturns([]byte("sig"), nil)
	sigService := &vmock.SigService{}
	sigService.GetSignerReturns(signer, nil)
	fns := &fdrivermock.FabricNetworkService{}
	fns.NameReturns("network")
	fns.ChannelReturns(n.channel, nil)
	fns.SignerServiceReturns(sigService)

	n.manager = transaction.NewManager(fns)
	n.manager.AddTransactionFactory(driver.EndorserTransaction, transaction.NewFactory(fns))
	return n
}

// certIDs is a channel membership that gives every certificate the ID "cert-id".
type certIDs struct{ *fdrivermock.ChannelMembership }

func (certIDs) CertificateID([]byte) (string, error) { return "cert-id", nil }

func x509Identity(t *testing.T, mspID string) []byte {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: mspID},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &priv.PublicKey, priv)
	require.NoError(t, err)
	raw, err := proto.Marshal(&msppb.SerializedIdentity{Mspid: mspID, IdBytes: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})})
	require.NoError(t, err)
	return raw
}

// endorsedTx returns the JSON of a transaction endorsed on n, with key as its channel key.
func (n *chaguarNode) endorsedTx(t *testing.T, key *driver.ChannelKey) (*transaction.Transaction, []byte) {
	t.Helper()
	n.channel.ChannelKeyReturns(key, nil)
	tx, err := n.manager.NewTransaction(t.Context(), driver.TransactionSpec{TransactionType: driver.EndorserTransaction, Creator: n.identity, Nonce: []byte("nonce"), TxID: "txid", Channel: "channel"})
	require.NoError(t, err)
	sent := tx.(*transaction.Transaction)
	sent.SetProposal(driver.ProposalSpec{Chaincode: "mycc", Version: "1.0", Function: "invoke", Params: []string{"a1", "a2"}})
	require.NoError(t, sent.SetRWSet(t.Context()))
	require.NoError(t, sent.EndorseWithIdentity(t.Context(), n.identity))
	sent.TTransient["k"] = []byte("v")
	raw, err := sent.Bytes()
	require.NoError(t, err)
	return sent, raw
}

func TestRoundTripChaguar(t *testing.T) {
	t.Parallel()
	key := &driver.ChannelKey{Platform: chaguarpb.Platform, Channel: "channel", GenesisHash: []byte("genesis")}
	sent, raw := newChaguarNode(t).endorsedTx(t, key)

	env, err := fabricpb.EnvelopeFromJSON(raw)
	require.NoError(t, err)
	var msg fabricpb.TransactionEnvelope
	require.NoError(t, proto.Unmarshal(env, &msg))
	require.Equal(t, chaguarpb.Platform, msg.GetPlatform())
	var payload chaguarpb.Transaction
	require.NoError(t, proto.Unmarshal(msg.GetPayload(), &payload))
	require.Equal(t, "txid", payload.GetBase().GetTxId())

	back, err := fabricpb.JSONFor(env, chaguarpb.Platform)
	require.NoError(t, err)
	decoded, err := newChaguarNode(t).manager.NewTransactionFromBytes(t.Context(), "channel", back)
	require.NoError(t, err)
	got := decoded.(*transaction.Transaction)

	require.Equal(t, sent.ID(), got.ID())
	require.Equal(t, sent.TFunction, got.TFunction)
	require.Equal(t, sent.TParameters, got.TParameters)
	require.Equal(t, sent.TTransient, got.TTransient)
	require.Equal(t, sent.TSignedProposal.ProposalBytes, got.TSignedProposal.ProposalBytes)
	require.Equal(t, sent.TSignedProposal.Signature, got.TSignedProposal.Signature)
	require.Len(t, got.TProposalResponses, len(sent.TProposalResponses))
	for i := range sent.TProposalResponses {
		require.Equal(t, sent.TProposalResponses[i].Payload, got.TProposalResponses[i].Payload)
		require.True(t, proto.Equal(sent.TProposalResponses[i].Endorsement, got.TProposalResponses[i].Endorsement))
	}

	var flat transaction.Transaction
	require.NoError(t, json.Unmarshal(back, &flat))
	require.Equal(t, key, flat.Key)
	require.NotEqual(t, raw, back)
	require.True(t, fabricpb.SameTransactionJSON(raw, back), "the JSON reads back as the same transaction")
	sent.TParameters[0] = []byte("other")
	other, err := sent.Bytes()
	require.NoError(t, err)
	require.False(t, fabricpb.SameTransactionJSON(other, back))
}

// A sender whose channel key cannot be read yet sends an envelope without a genesis hash; the
// store, which cannot tell the platform of such JSON, keeps it as JSON.
func TestKeylessChaguar(t *testing.T) {
	t.Parallel()
	_, raw := newChaguarNode(t).endorsedTx(t, nil)

	_, err := fabricpb.EnvelopeFromJSON(raw)
	require.ErrorIs(t, err, fabricpb.ErrNoChannelKey)

	env, err := fabricpb.EnvelopeFromJSONFor(raw, chaguarpb.Platform)
	require.NoError(t, err)
	var msg fabricpb.TransactionEnvelope
	require.NoError(t, proto.Unmarshal(env, &msg))
	require.Empty(t, msg.GetChannelGenesisHash())
	back, err := fabricpb.JSONFor(env, chaguarpb.Platform)
	require.NoError(t, err)
	_, err = newChaguarNode(t).manager.NewTransactionFromBytes(t.Context(), "channel", back)
	require.NoError(t, err)
}

// A transaction names the platform chaguar, and an envelope that names it fabricx, as v0.31
// nodes write, is refused as one of an unknown platform.
func TestFabricxRefused(t *testing.T) {
	t.Parallel()
	require.Equal(t, "chaguar", chaguarpb.Platform)
	key := &driver.ChannelKey{Platform: chaguarpb.Platform, Channel: "channel", GenesisHash: []byte("genesis")}
	_, raw := newChaguarNode(t).endorsedTx(t, key)
	env, err := fabricpb.EnvelopeFromJSON(raw)
	require.NoError(t, err)
	var msg fabricpb.TransactionEnvelope
	require.NoError(t, proto.Unmarshal(env, &msg))
	require.Equal(t, "chaguar", msg.GetPlatform())

	msg.Platform = "fabricx"
	old, err := proto.Marshal(&msg)
	require.NoError(t, err)
	_, err = fabricpb.JSONFor(old, "")
	require.ErrorIs(t, err, fabricpb.ErrNoFormat)
	_, err = fabricpb.JSONFromEnvelope(old)
	require.ErrorIs(t, err, fabricpb.ErrNoFormat)
	_, err = fabricpb.JSONFor(old, chaguarpb.Platform)
	require.ErrorContains(t, err, "transaction for platform [fabricx] on a [chaguar] network")
}

func TestChaguarFormat(t *testing.T) {
	t.Parallel()
	_, ok := fabricpb.TransactionFormatOf(chaguarpb.Platform)
	require.True(t, ok)
}

func TestChaguarRejects(t *testing.T) {
	t.Parallel()
	key := &driver.ChannelKey{Platform: chaguarpb.Platform, Channel: "channel", GenesisHash: []byte("genesis")}
	_, raw := newChaguarNode(t).endorsedTx(t, key)
	env, err := fabricpb.EnvelopeFromJSON(raw)
	require.NoError(t, err)
	valid := &fabricpb.TransactionEnvelope{}
	require.NoError(t, proto.Unmarshal(env, valid))

	for name, tc := range map[string]struct {
		edit func(e *fabricpb.TransactionEnvelope)
		want string
	}{
		"channel mismatch": {func(e *fabricpb.TransactionEnvelope) { e.Channel = "other" }, "[other]"},
		"no base":          {func(e *fabricpb.TransactionEnvelope) { e.Payload = nil }, "no transaction"},
		"bad payload":      {func(e *fabricpb.TransactionEnvelope) { e.Payload = []byte{0xff} }, "unmarshal transaction"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := proto.CloneOf(valid)
			tc.edit(e)
			bad, err := proto.Marshal(e)
			require.NoError(t, err)
			_, err = fabricpb.JSONFromEnvelope(bad)
			require.ErrorContains(t, err, tc.want)
		})
	}

	for name, tc := range map[string]struct {
		raw  string
		want string
	}{
		"unknown field":        {`{"TTxID":"tx","TChannel":"channel","Extra":1,"Key":{"platform":"chaguar","channel":"channel"}}`, "unknown field"},
		"key channel mismatch": {`{"TTxID":"tx","TChannel":"channel","Key":{"platform":"chaguar","channel":"other"}}`, "[other]"},
		"no transaction ID":    {`{"TChannel":"channel","Key":{"platform":"chaguar","channel":"channel"}}`, "no transaction ID"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := fabricpb.EnvelopeFromJSON([]byte(tc.raw))
			require.ErrorContains(t, err, tc.want)
		})
	}
}
