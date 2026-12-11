/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fabric

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	fdrivermock "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

func TestProposalResponse(t *testing.T) {
	t.Parallel()

	mpr := &fdrivermock.ProposalResponse{}
	pr := NewProposalResponse(mpr)

	mpr.ResponseStatusReturns(200)
	require.Equal(t, int32(200), pr.ResponseStatus())

	mpr.ResponseMessageReturns("ok")
	require.Equal(t, "ok", pr.ResponseMessage())

	mpr.EndorserReturns([]byte("endorser"))
	require.Equal(t, []byte("endorser"), pr.Endorser())

	mpr.PayloadReturns([]byte("payload"))
	require.Equal(t, []byte("payload"), pr.Payload())

	mpr.EndorserSignatureReturns([]byte("sig"))
	require.Equal(t, []byte("sig"), pr.EndorserSignature())

	mpr.ResultsReturns([]byte("results"))
	require.Equal(t, []byte("results"), pr.Results())

	mpr.BytesReturns([]byte("bytes"), nil)
	b, err := pr.Bytes()
	require.NoError(t, err)
	require.Equal(t, []byte("bytes"), b)

	mpr.VerifyEndorsementReturns(nil)
	require.NoError(t, pr.VerifyEndorsement(nil))
}

func TestProposal(t *testing.T) {
	t.Parallel()

	mp := &fdrivermock.Proposal{}
	p := &Proposal{p: mp}

	mp.HeaderReturns([]byte("header"))
	require.Equal(t, []byte("header"), p.Header())

	mp.PayloadReturns([]byte("payload"))
	require.Equal(t, []byte("payload"), p.Payload())
}

func TestSignedProposalWrapper(t *testing.T) {
	t.Parallel()

	msp := &fdrivermock.SignedProposal{}
	sp := &SignedProposal{s: msp}

	msp.ProposalBytesReturns([]byte("bytes"))
	require.Equal(t, []byte("bytes"), sp.ProposalBytes())

	msp.SignatureReturns([]byte("sig"))
	require.Equal(t, []byte("sig"), sp.Signature())

	msp.ProposalHashReturns([]byte("hash"))
	require.Equal(t, []byte("hash"), sp.ProposalHash())

	msp.ChaincodeNameReturns("cc")
	require.Equal(t, "cc", sp.ChaincodeName())

	msp.ChaincodeVersionReturns("v1")
	require.Equal(t, "v1", sp.ChaincodeVersion())
}

func TestTransaction(t *testing.T) {
	t.Parallel()

	mtx := &fdrivermock.Transaction{}
	tx := NewTransaction(nil, mtx)

	mtx.CreatorReturns([]byte("creator"))
	require.Equal(t, view.Identity("creator"), tx.Creator())

	mtx.NonceReturns([]byte("nonce"))
	require.Equal(t, []byte("nonce"), tx.Nonce())

	mtx.IDReturns("tx1")
	require.Equal(t, "tx1", tx.ID())

	mtx.NetworkReturns("net1")
	require.Equal(t, "net1", tx.Network())

	mtx.ChannelReturns("ch1")
	require.Equal(t, "ch1", tx.Channel())

	mtx.FunctionReturns("func1")
	require.Equal(t, "func1", tx.Function())

	mtx.ParametersReturns([][]byte{[]byte("param1")})
	require.Equal(t, [][]byte{[]byte("param1")}, tx.Parameters())

	mtx.ChaincodeReturns("cc1")
	require.Equal(t, "cc1", tx.Chaincode())

	mtx.ChaincodeVersionReturns("v1")
	require.Equal(t, "v1", tx.ChaincodeVersion())

	mtx.SetFromBytesReturns(nil)
	require.NoError(t, tx.SetFromBytes([]byte("raw")))

	mtx.SetFromEnvelopeBytesReturns(nil)
	require.NoError(t, tx.SetFromEnvelopeBytes([]byte("raw")))

	mp := &fdrivermock.Proposal{}
	mtx.ProposalReturns(mp)
	require.NotNil(t, tx.Proposal())

	msp := &fdrivermock.SignedProposal{}
	mtx.SignedProposalReturns(msp)
	require.NotNil(t, tx.SignedProposal())

	proposal := driver.ProposalSpec{Chaincode: "cc", Version: "v1", Function: "func", Params: []string{"p1"}}
	tx.SetProposal(proposal)
	require.Equal(t, proposal, mtx.SetProposalArgsForCall(0))

	tx.AppendParameter([]byte("p"))
	require.Equal(t, 1, mtx.AppendParameterCallCount())

	mtx.SetParameterAtReturns(nil)
	require.NoError(t, tx.SetParameterAt(0, []byte("p")))

	mtx.TransientReturns(driver.TransientMap{})
	require.NotNil(t, tx.Transient())

	mrws := &fdrivermock.RWSet{}

	tx.Close()
	require.Equal(t, 1, mtx.CloseCallCount())

	mtx.GetRWSetReturns(mrws, nil)
	rws, err := tx.GetRWSet(t.Context())
	require.NoError(t, err)
	require.NotNil(t, rws)

	mtx.BytesReturns([]byte("bytes"), nil)
	b, err := tx.Bytes()
	require.NoError(t, err)
	require.Equal(t, []byte("bytes"), b)

	mtx.EndorseReturns(nil)
	require.NoError(t, tx.Endorse(t.Context()))

	mtx.EndorseWithIdentityReturns(nil)
	require.NoError(t, tx.EndorseWithIdentity(t.Context(), []byte("id")))

	mtx.EndorseProposalReturns(nil)
	require.NoError(t, tx.EndorseProposal(t.Context()))

	mtx.EndorseProposalResponseWithIdentityReturns(nil)
	require.NoError(t, tx.EndorseProposalResponseWithIdentity(t.Context(), []byte("id")))

	mpr := &fdrivermock.ProposalResponse{}
	pr := NewProposalResponse(mpr)
	mtx.AppendProposalResponseReturns(nil)
	require.NoError(t, tx.AppendProposalResponse(pr))

	mtx.ProposalResponsesReturns([]driver.ProposalResponse{mpr}, nil)
	prs, err := tx.ProposalResponses()
	require.NoError(t, err)
	require.Len(t, prs, 1)

	mtx.ProposalResponseReturns([]byte("pr"), nil)
	prBytes, err := tx.ProposalResponse()
	require.NoError(t, err)
	require.Equal(t, []byte("pr"), prBytes)

	mtx.BytesNoTransientReturns([]byte("bnt"), nil)
	bnt, err := tx.BytesNoTransient()
	require.NoError(t, err)
	require.Equal(t, []byte("bnt"), bnt)

	menv := &fdrivermock.Envelope{}
	mtx.EnvelopeReturns(menv, nil)
	env, err := tx.Envelope()
	require.NoError(t, err)
	require.NotNil(t, env)

	require.Nil(t, tx.FabricNetworkService())
}

type mockTxManager struct {
	driver.TransactionManager
	mtx  *fdrivermock.Transaction
	spec driver.TransactionSpec
}

func (m *mockTxManager) NewTransaction(_ context.Context, spec driver.TransactionSpec) (driver.Transaction, error) {
	m.spec = spec
	return m.mtx, nil
}

func (m *mockTxManager) NewTransactionFromBytes(_ context.Context, _ string, _ []byte) (driver.Transaction, error) {
	return m.mtx, nil
}

func (m *mockTxManager) NewTransactionFromEnvelopeBytes(_ context.Context, _ string, _ []byte) (driver.Transaction, error) {
	return m.mtx, nil
}

func (*mockTxManager) NewEnvelope() driver.Envelope {
	return &fdrivermock.Envelope{}
}

func (*mockTxManager) NewProposalResponseFromBytes(_ []byte) (driver.ProposalResponse, error) {
	return &fdrivermock.ProposalResponse{}, nil
}

func (*mockTxManager) ComputeTxID(id *driver.TxIDComponents) (string, error) {
	id.Nonce = []byte("nonce")
	id.Creator = []byte("creator")
	return "computed_txid@" + id.Channel, nil
}

func TestTransactionManager(t *testing.T) {
	t.Parallel()

	mfnsInner := &fdrivermock.FabricNetworkService{}

	// FNS wrapping
	fns := NewNetworkService(nil, mfnsInner, "net1")

	mtxm := &mockTxManager{mtx: &fdrivermock.Transaction{}}
	mfnsInner.TransactionManagerReturns(mtxm)

	mockCh := &fdrivermock.Channel{}
	mockCh.NameReturns("mychannel")
	mfnsInner.ChannelReturns(mockCh, nil)

	tm := &TransactionManager{fns: fns}

	tx, err := tm.NewTransaction(t.Context(), WithChannel("mychannel"), WithTransactionType(driver.EndorserTransaction),
		WithCreator([]byte("creator")), WithNonce([]byte("nonce")), WithTxID("txid"))
	require.NoError(t, err)
	require.NotNil(t, tx)
	require.Equal(t, driver.TransactionSpec{
		TransactionType: driver.EndorserTransaction,
		Creator:         []byte("creator"),
		Nonce:           []byte("nonce"),
		TxID:            "txid",
		Channel:         "mychannel",
	}, mtxm.spec)

	tx, err = tm.NewTransactionFromBytes(t.Context(), []byte("raw"), WithChannel("mychannel"))
	require.NoError(t, err)
	require.NotNil(t, tx)

	tx, err = tm.NewTransactionFromEnvelopeBytes(t.Context(), []byte("raw"), WithChannel("mychannel"))
	require.NoError(t, err)
	require.NotNil(t, tx)

	env := tm.NewEnvelope()
	require.NotNil(t, env)

	pr, err := tm.NewProposalResponseFromBytes([]byte("raw"))
	require.NoError(t, err)
	require.NotNil(t, pr)

	id := &driver.TxIDComponents{Creator: []byte("c"), Channel: "mychannel"}
	res, err := tm.ComputeTxID(id)
	require.NoError(t, err)
	require.Equal(t, "computed_txid@mychannel", res)
	require.Equal(t, []byte("nonce"), id.Nonce)
	require.Equal(t, []byte("creator"), id.Creator)

	// test error cases for missing channels: the manager propagates the
	// channel-lookup error unchanged, so assert on its distinctive message.
	mfnsInner.ChannelReturns(nil, errors.New("channel unavailable"))

	_, err = tm.NewTransaction(t.Context(), WithChannel("badchan"))
	require.ErrorContains(t, err, "channel unavailable")

	_, err = tm.NewTransactionFromBytes(t.Context(), []byte("raw"), WithChannel("badchan"))
	require.ErrorContains(t, err, "channel unavailable")

	_, err = tm.NewTransactionFromEnvelopeBytes(t.Context(), []byte("raw"), WithChannel("badchan"))
	require.ErrorContains(t, err, "channel unavailable")

	// a network option must name the network of the manager
	_, err = tm.NewTransaction(t.Context(), WithNetwork("net1"), WithChannel("mychannel"))
	require.NoError(t, err)
	_, err = tm.NewTransaction(t.Context(), WithNetwork("net2"))
	require.ErrorContains(t, err, "names network [net2], not [net1]")

	// option errors propagate unchanged
	badOpt := func(*transactionOptions) error { return errors.New("bad opt") }
	_, err = tm.NewTransaction(t.Context(), badOpt)
	require.ErrorContains(t, err, "bad opt")
	_, err = tm.NewTransactionFromBytes(t.Context(), []byte("raw"), badOpt)
	require.ErrorContains(t, err, "bad opt")
	_, err = tm.NewTransactionFromEnvelopeBytes(t.Context(), []byte("raw"), badOpt)
	require.ErrorContains(t, err, "bad opt")
}

func TestMetadataService(t *testing.T) {
	t.Parallel()

	mms := &mockMetaSvc{existsReturns: true}
	ms := &MetadataService{ms: mms}

	ctx := t.Context()
	require.True(t, ms.Exists(ctx, "txid"))

	err := ms.StoreTransient(ctx, "txid", TransientMap{"k": []byte("v")})
	require.NoError(t, err)

	tm, err := ms.LoadTransient(ctx, "txid")
	require.NoError(t, err)
	require.Nil(t, tm)
}
