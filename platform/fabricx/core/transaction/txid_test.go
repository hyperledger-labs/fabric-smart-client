/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package transaction

import (
	"testing"

	"github.com/hyperledger/fabric-protos-go-apiv2/msp"
	"github.com/hyperledger/fabric-x-common/protoutil"
	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/proto"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/endorser"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabricx/core/transaction/mock"
)

// TestEnvelopeTxIDPassesOrdererCheck builds a transaction with the factory and checks the
// envelope's headers as the Chaguar orderer does: the channel header's txID must be
// ComputeTxID over the signature header's nonce and creator.
func TestEnvelopeTxIDPassesOrdererCheck(t *testing.T) {
	t.Parallel()

	_, x509Creator := mustSerializedIdentityWithRealCert(t, "Org1MSP")
	idemixCreator, err := proto.Marshal(&msp.SerializedIdentity{Mspid: "IdemixMSP", IdBytes: []byte("idemix-identity")})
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
			membership := &mock.ChannelMembership{}
			membership.IsIdemixMSPReturns(tc.idemix, nil)
			ch := &mock.Channel{}
			ch.ChannelMembershipReturns(membership)
			fakeFNS.ChannelReturns(ch, nil)

			dtx, err := NewFactory(fakeFNS).NewTransaction(t.Context(), "testchannel", nil, tc.creator, "", nil)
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
func x509Network() (*mock.FabricNetworkService, *mock.ChannelMembership) {
	membership := &mock.ChannelMembership{}
	ch := &mock.Channel{}
	ch.NameReturns("testchannel")
	ch.ChannelMembershipReturns(membership)
	fns := &mock.FabricNetworkService{}
	fns.ChannelReturns(ch, nil)
	fns.TransactionManagerReturns(NewManager(fns))
	return fns, membership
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
	tx, err := NewFactory(fns).NewTransaction(t.Context(), "testchannel", id.Nonce, creator, "", nil)
	require.NoError(t, err)
	require.Equal(t, tx.ID(), txID)
	require.Equal(t, "testchannel", fns.ChannelArgsForCall(0))

	membership.IsIdemixMSPReturns(false, driver.ErrNotInitialized)
	_, err = fns.TransactionManager().ComputeTxID(id)
	require.ErrorIs(t, err, driver.ErrNotInitialized)
}

// ValidateReceived accepts the txID the factory derives for a Chaguar transaction and refuses
// any other, including one derived over the full creator, as v0.30 did, for an X.509 creator.
// For an Idemix creator, the envelope carries the full creator, so that derivation is the one.
func TestValidateReceivedChecksTxID(t *testing.T) {
	t.Parallel()
	fns, membership := x509Network()
	_, creator := mustSerializedIdentityWithRealCert(t, "Org1MSP")
	dtx, err := NewFactory(fns).NewTransaction(t.Context(), "testchannel", nil, creator, "", nil)
	require.NoError(t, err)
	tx := fabric.NewTransaction(fabric.NewNetworkService(nil, fns, "net"), dtx)
	require.NoError(t, endorser.ValidateReceived(tx))

	xtx := dtx.(*Transaction)
	xtx.TTxID = "chosen-by-sender"
	require.ErrorIs(t, endorser.ValidateReceived(tx), endorser.ErrInvalidTransaction)

	xtx.TTxID = protoutil.ComputeTxID(xtx.Nonce(), creator)
	require.ErrorIs(t, endorser.ValidateReceived(tx), endorser.ErrInvalidTransaction)
	membership.IsIdemixMSPReturns(true, nil)
	require.NoError(t, endorser.ValidateReceived(tx))
}
