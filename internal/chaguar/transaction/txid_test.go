/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package transaction

import (
	"testing"

	"github.com/Chaguar/common/protoutil"
	msppb "github.com/hyperledger/fabric-protos-go-apiv2/msp"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/membership"
	fdrivermock "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/endorser"
)

// TestEnvelopeTxIDPassesOrdererCheck builds a transaction with the factory and checks the
// envelope's headers as the Chaguar orderer does: the channel header's txID must be
// ComputeTxID over the signature header's nonce and creator.
func TestEnvelopeTxIDPassesOrdererCheck(t *testing.T) {
	t.Parallel()

	_, x509Creator := mustSerializedIdentityWithRealCert(t, "Org1MSP")
	idemixCreator, err := proto.Marshal(&msppb.SerializedIdentity{Mspid: "IdemixMSP", IdBytes: []byte("idemix-identity")})
	require.NoError(t, err)

	for name, tc := range map[string]struct {
		creator []byte
		idemix  bool
	}{
		"x509":   {creator: x509Creator},
		"idemix": {creator: idemixCreator, idemix: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tmpl, fakeFNS := envelopeReadyTx(t)
			membership := newSHA256CertIDs()
			membership.IsIdemixMSPReturns(tc.idemix, nil)
			ch := &fdrivermock.Channel{}
			ch.ChannelMembershipReturns(membership)
			fakeFNS.ChannelReturns(ch, nil)

			dtx, err := NewFactory(fakeFNS).NewTransaction(t.Context(), driver.TransactionSpec{Channel: "testchannel", Creator: tc.creator})
			require.NoError(t, err)
			tx := dtx.(*Transaction)
			tx.TProposalResponses = tmpl.TProposalResponses

			env, err := tx.createSCEnvelope()
			require.NoError(t, err)
			payload, err := protoutil.UnmarshalPayload(env.Payload)
			require.NoError(t, err)
			chdr, err := protoutil.UnmarshalChannelHeader(payload.Header.ChannelHeader)
			require.NoError(t, err)
			shdr, err := protoutil.UnmarshalSignatureHeader(payload.Header.SignatureHeader)
			require.NoError(t, err)
			require.Equal(t, tx.ID(), chdr.TxId)
			require.NoError(t, protoutil.CheckTxID(chdr.TxId, shdr.Nonce, shdr.Creator))
		})
	}
}

// x509Network returns a network service whose channel has an X.509 membership, with a Manager
// as its transaction manager.
func x509Network() (*fdrivermock.FabricNetworkService, *fdrivermock.ChannelMembership) {
	membership := newSHA256CertIDs()
	ch := &fdrivermock.Channel{}
	ch.NameReturns("testchannel")
	ch.ChannelMembershipReturns(membership)
	fns := &fdrivermock.FabricNetworkService{}
	fns.ChannelReturns(ch, nil)
	fns.TransactionManagerReturns(NewManager(fns))
	return fns, membership.ChannelMembership
}

// Manager.ComputeTxID gives the txID the factory derives, so an application can compute a
// transaction's txID before creating it, as Panurus does for its token requests.
func TestManagerComputeTxIDMatchesFactory(t *testing.T) {
	t.Parallel()
	fns, membership := x509Network()
	_, creator := mustSerializedIdentityWithRealCert(t, "Org1MSP")

	id := &driver.TxIDComponents{Creator: creator, Channel: "testchannel"}
	txID, err := fns.TransactionManager().ComputeTxID(id)
	require.NoError(t, err)
	require.NotEmpty(t, id.Nonce)
	tx, err := NewFactory(fns).NewTransaction(t.Context(), driver.TransactionSpec{Channel: "testchannel", Nonce: id.Nonce, Creator: creator})
	require.NoError(t, err)
	require.Equal(t, tx.ID(), txID)
	require.Equal(t, "testchannel", fns.ChannelArgsForCall(0))

	membership.IsIdemixMSPReturns(false, driver.ErrNotInitialized)
	_, err = fns.TransactionManager().ComputeTxID(id)
	require.ErrorIs(t, err, driver.ErrNotInitialized)
}

// The Chaguar channel membership is what channelCertificateIDs asserts to.
var _ certificateIDs = (*membership.Service)(nil)

// A channel membership that does not compute certificate IDs gives no txID: FSC never
// falls back to hashing the certificate itself.
func TestComputeTxIDNeedsCertificateIDs(t *testing.T) {
	t.Parallel()
	_, creator := mustSerializedIdentityWithRealCert(t, "Org1MSP")
	ch := &fdrivermock.Channel{}
	ch.NameReturns("testchannel")
	ch.ChannelMembershipReturns(&fdrivermock.ChannelMembership{})

	_, err := computeTxID(ch, []byte("nonce"), creator)
	require.ErrorContains(t, err, "channel membership of [testchannel] does not compute certificate IDs")
}

// ValidateReceived accepts the txID the factory derives for a Chaguar transaction and refuses
// any other, including one derived over the full creator, as v0.30 did, for an X.509 creator.
// For an Idemix creator, the envelope carries the full creator, so that derivation is the one.
func TestValidateReceivedChecksTxID(t *testing.T) {
	t.Parallel()
	fns, membership := x509Network()
	_, creator := mustSerializedIdentityWithRealCert(t, "Org1MSP")
	dtx, err := NewFactory(fns).NewTransaction(t.Context(), driver.TransactionSpec{Channel: "testchannel", Creator: creator})
	require.NoError(t, err)
	tx := fabric.NewTransaction(fabric.NewNetworkService(nil, fns, "net"), dtx)
	require.NoError(t, endorser.ValidateReceived(tx))

	chaguarTx := dtx.(*Transaction)
	chaguarTx.TTxID = "chosen-by-sender"
	require.ErrorIs(t, endorser.ValidateReceived(tx), endorser.ErrRejectedTransaction)

	chaguarTx.TTxID = protoutil.ComputeTxID(chaguarTx.Nonce(), creator)
	require.ErrorIs(t, endorser.ValidateReceived(tx), endorser.ErrRejectedTransaction)
	membership.IsIdemixMSPReturns(true, nil)
	require.NoError(t, endorser.ValidateReceived(tx))
}
