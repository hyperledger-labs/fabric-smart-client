/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package transaction_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/fabricpb"
	fdrivermock "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/mock"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/protoutil"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/transaction"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/transaction/mock"
	vmock "github.com/hyperledger-labs/fabric-smart-client/internal/view/mock"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

func TestManager_NewTransaction(t *testing.T) {
	t.Parallel()
	m := transaction.NewManager()

	ctx := t.Context()
	creator := []byte("creator")
	nonce := []byte("nonce")
	txid := "txid"
	channel := "testchannel"

	// Error when factory not found
	_, err := m.NewTransaction(ctx, driver.TransactionSpec{TransactionType: driver.EndorserTransaction, Creator: creator, Nonce: nonce, TxID: txid, Channel: channel})
	require.ErrorContains(t, err, "transaction type [3] not recognized")

	// Add factory and test success
	mockFactory := &fdrivermock.TransactionFactory{}
	mockTx := &fdrivermock.Transaction{}
	mockFactory.NewTransactionReturns(mockTx, nil)

	m.AddTransactionFactory(driver.EndorserTransaction, mockFactory)

	spec := driver.TransactionSpec{TransactionType: driver.EndorserTransaction, Creator: creator, Nonce: nonce, TxID: txid, Channel: channel}
	tx, err := m.NewTransaction(ctx, spec)
	require.NoError(t, err)
	require.NotNil(t, tx)
	_, got := mockFactory.NewTransactionArgsForCall(0)
	require.Equal(t, spec, got)
}

func TestManager_NewTransactionFromBytes(t *testing.T) {
	t.Parallel()
	m := transaction.NewManager()
	ctx := t.Context()

	// Error on invalid JSON
	_, err := m.NewTransactionFromBytes(ctx, "testchannel", []byte("invalid json"))
	require.Error(t, err)

	// Error when factory not found
	validJSON, err := json.Marshal(&transaction.SerializedTransaction{Type: driver.EndorserTransaction, Raw: []byte("raw tx")})
	require.NoError(t, err)

	_, err = m.NewTransactionFromBytes(ctx, "testchannel", validJSON)
	require.ErrorContains(t, err, "transaction type [3] not recognized")

	// Add factory and test success
	mockFactory := &fdrivermock.TransactionFactory{}
	mockTx := &fdrivermock.Transaction{}
	mockFactory.NewTransactionReturns(mockTx, nil)
	mockTx.SetFromBytesReturns(nil)

	m.AddTransactionFactory(driver.EndorserTransaction, mockFactory)

	tx, err := m.NewTransactionFromBytes(ctx, "testchannel", validJSON)
	require.NoError(t, err)
	require.NotNil(t, tx)
}

// endorsedFabricTx returns the JSON of an endorsed Fabric transaction, as WrappedTransaction.Bytes
// produces it, the same transaction as an envelope, and a manager that decodes both.
func endorsedFabricTx(t *testing.T) (jsonRaw, envRaw []byte, m *transaction.Manager) {
	t.Helper()
	f := newEndorsableTx(t)
	require.NoError(t, f.tx.SetRWSet(t.Context()))
	require.NoError(t, f.tx.EndorseWithIdentity(t.Context(), view.Identity("endorser")))
	jsonRaw, err := (&transaction.WrappedTransaction{Transaction: f.tx, TransactionType: driver.EndorserTransaction}).Bytes()
	require.NoError(t, err)
	envRaw, err = fabricpb.EnvelopeFromJSON(jsonRaw)
	require.NoError(t, err)
	m = transaction.NewManager()
	m.AddTransactionFactory(driver.EndorserTransaction, transaction.NewEndorserTransactionFactory("network", f.provider, f.sigService))
	return jsonRaw, envRaw, m
}

func TestNewTransactionFromBytesReadsEnvelope(t *testing.T) {
	t.Parallel()
	jsonRaw, envRaw, m := endorsedFabricTx(t)

	fromJSON, err := m.NewTransactionFromBytes(t.Context(), "channel", jsonRaw)
	require.NoError(t, err)
	fromEnv, err := m.NewTransactionFromBytes(t.Context(), "channel", envRaw)
	require.NoError(t, err)

	require.Equal(t, "txid", fromJSON.ID())
	require.Equal(t, fromJSON.ID(), fromEnv.ID())
	plainResults, envResults := resultsOf(t, fromJSON), resultsOf(t, fromEnv)
	require.Equal(t, []byte("rwset-bytes"), plainResults)
	require.Equal(t, plainResults, envResults)
}

func TestNewTransactionFromBytesRejectsOtherPlatform(t *testing.T) {
	t.Parallel()
	_, envRaw, m := endorsedFabricTx(t)
	env := &fabricpb.TransactionEnvelope{}
	require.NoError(t, proto.Unmarshal(envRaw, env))
	env.Platform = "other"
	other, err := proto.Marshal(env)
	require.NoError(t, err)

	_, err = m.NewTransactionFromBytes(t.Context(), "channel", other)
	require.ErrorContains(t, err, "transaction for platform [other] on a [fabric] network")
}

func TestEndorserTransactionFactory(t *testing.T) {
	t.Parallel()
	mockChannelProvider := &mock.ChannelProvider{}
	mockSigService := &vmock.SigService{}
	mockChannel := &fdrivermock.Channel{}

	mockChannelProvider.ChannelReturns(mockChannel, nil)

	factory := transaction.NewEndorserTransactionFactory("testnetwork", mockChannelProvider, mockSigService)

	ctx := t.Context()
	creator := []byte("creator")
	nonce := []byte("nonce")
	txid := "txid"
	channelName := "testchannel"

	tx, err := factory.NewTransaction(ctx, driver.TransactionSpec{Channel: channelName, Nonce: nonce, Creator: creator, TxID: txid})
	require.NoError(t, err)
	require.NotNil(t, tx)
	require.Equal(t, txid, tx.ID())
	require.Equal(t, channelName, tx.Channel())
	require.Equal(t, view.Identity(creator), tx.Creator())
	require.Equal(t, nonce, tx.Nonce())
	require.Equal(t, "testnetwork", tx.Network())

	// A zero spec gets a fresh nonce and a txID, and no creator.
	tx, err = factory.NewTransaction(ctx, driver.TransactionSpec{Channel: channelName})
	require.NoError(t, err)
	require.NotEmpty(t, tx.Nonce())
	require.NotEmpty(t, tx.ID())
	require.Nil(t, tx.Creator())
}

// keyedTransaction is a driver.Transaction bound to a channel with key, or whose
// key cannot be read if err is set.
type keyedTransaction struct {
	*fdrivermock.Transaction
	key *driver.ChannelKey
	err error
}

func (k *keyedTransaction) ChannelKey(context.Context) (*driver.ChannelKey, error) {
	return k.key, k.err
}

// Both encodings carry the transaction type and the key of its channel.
func TestWrappedTransaction_Bytes(t *testing.T) {
	t.Parallel()
	key := &driver.ChannelKey{Platform: "fabric", Channel: "ch1", GenesisHash: []byte("genesis")}
	mockTx := &fdrivermock.Transaction{}
	mockTx.BytesReturns([]byte("raw transaction"), nil)
	mockTx.BytesNoTransientReturns([]byte("raw no transient"), nil)
	wt := transaction.WrappedTransaction{Transaction: &keyedTransaction{Transaction: mockTx, key: key}, TransactionType: driver.EndorserTransaction}

	for _, c := range []struct {
		encode func() ([]byte, error)
		want   string
	}{
		{wt.Bytes, "raw transaction"},
		{wt.BytesNoTransient, "raw no transient"},
	} {
		b, err := c.encode()
		require.NoError(t, err)
		var st transaction.SerializedTransaction
		require.NoError(t, json.Unmarshal(b, &st))
		require.Equal(t, driver.EndorserTransaction, st.Type)
		require.Equal(t, []byte(c.want), st.Raw)
		require.Equal(t, key, st.Key)
	}
}

// A transaction whose key cannot be read yet serializes without one, so it can
// still be stored and hashed locally.
func TestWrappedTransaction_BytesWhileKeyUnreadable(t *testing.T) {
	t.Parallel()
	mockTx := &fdrivermock.Transaction{}
	mockTx.BytesReturns([]byte("raw transaction"), nil)
	wt := transaction.WrappedTransaction{Transaction: &keyedTransaction{Transaction: mockTx, err: errors.New("ledger unavailable")}, TransactionType: driver.EndorserTransaction}

	b, err := wt.Bytes()
	require.NoError(t, err)
	require.NotContains(t, string(b), `"Key"`)
}

// A transaction that exposes no key serializes without one.
func TestWrappedTransaction_BytesWithoutKey(t *testing.T) {
	t.Parallel()
	mockTx := &fdrivermock.Transaction{}
	mockTx.BytesReturns([]byte("raw transaction"), nil)
	wt := transaction.WrappedTransaction{Transaction: mockTx, TransactionType: driver.EndorserTransaction}

	b, err := wt.Bytes()
	require.NoError(t, err)
	require.NotContains(t, string(b), `"Key"`)
}

// TestWrappedTransaction_ChannelKey checks that fabric.Transaction.ChannelKey sees the
// channel key of a Fabric transaction returned by Manager.NewTransaction, propagates read
// errors, and returns nil when the wrapped transaction exposes no key.
func TestWrappedTransaction_ChannelKey(t *testing.T) {
	t.Parallel()
	key := &driver.ChannelKey{Platform: "fabric", Channel: "ch1", GenesisHash: []byte("genesis")}
	ch := &fdrivermock.Channel{}
	ch.ChannelKeyReturns(key, nil)
	cp := &mock.ChannelProvider{}
	cp.ChannelReturns(ch, nil)

	m := transaction.NewManager()
	m.AddTransactionFactory(driver.EndorserTransaction, transaction.NewEndorserTransactionFactory("net1", cp, nil))
	dtx, err := m.NewTransaction(t.Context(), driver.TransactionSpec{
		Channel:         "ch1",
		TransactionType: driver.EndorserTransaction,
	})
	require.NoError(t, err)

	ftx := fabric.NewTransaction(nil, dtx)
	got, err := ftx.ChannelKey(t.Context())
	require.NoError(t, err)
	require.Equal(t, key, got)

	wantErr := errors.New("ledger unavailable")
	ch.ChannelKeyReturns(nil, wantErr)
	got, err = ftx.ChannelKey(t.Context())
	require.ErrorIs(t, err, wantErr)
	require.Nil(t, got)

	plain := fabric.NewTransaction(nil, &transaction.WrappedTransaction{
		Transaction:     &fdrivermock.Transaction{},
		TransactionType: driver.EndorserTransaction,
	})
	got, err = plain.ChannelKey(t.Context())
	require.NoError(t, err)
	require.Nil(t, got)
}

func TestManager_ComputeTxID(t *testing.T) {
	t.Parallel()
	m := transaction.NewManager()
	id, err := m.ComputeTxID(&driver.TxIDComponents{Nonce: []byte("nonce"), Creator: []byte("creator")})
	require.NoError(t, err)
	require.Equal(t, protoutil.ComputeTxID([]byte("nonce"), []byte("creator")), id)
}

func TestManager_NewEnvelope(t *testing.T) {
	t.Parallel()
	m := transaction.NewManager()
	env := m.NewEnvelope()
	require.NotNil(t, env)
}

func TestManager_NewProposalResponseFromBytes(t *testing.T) {
	t.Parallel()
	m := transaction.NewManager()
	_, err := m.NewProposalResponseFromBytes([]byte("invalid"))
	require.Error(t, err)
}

func TestManager_NewTransactionFromEnvelopeBytes(t *testing.T) {
	t.Parallel()
	m := transaction.NewManager()
	ctx := t.Context()
	_, err := m.NewTransactionFromEnvelopeBytes(ctx, "testchannel", []byte("invalid"))
	require.Error(t, err)
}

func TestManager_NewProcessedTransactionFromEnvelopePayload(t *testing.T) {
	t.Parallel()
	m := transaction.NewManager()
	_, _, err := m.NewProcessedTransactionFromEnvelopePayload([]byte("invalid"))
	require.Error(t, err)
}

func TestManager_NewProcessedTransactionFromEnvelopeRaw(t *testing.T) {
	t.Parallel()
	m := transaction.NewManager()
	_, err := m.NewProcessedTransactionFromEnvelopeRaw([]byte("invalid"))
	require.Error(t, err)
}

func TestManager_NewProcessedTransaction(t *testing.T) {
	t.Parallel()
	m := transaction.NewManager()
	_, err := m.NewProcessedTransaction([]byte("invalid"))
	require.Error(t, err)
}

func TestManager_NewTransactionFromEnvelopeBytesDispatch(t *testing.T) {
	t.Parallel()
	raw := mustMarshal(t, createValidEnvelope(t))
	factoryErr := errors.New("factory down")
	setErr := errors.New("bad envelope")
	tests := []struct {
		name    string
		setup   func(m *transaction.Manager, factory *fdrivermock.TransactionFactory, tx *fdrivermock.Transaction)
		wantErr error
	}{
		{
			name: "success",
			setup: func(m *transaction.Manager, factory *fdrivermock.TransactionFactory, _ *fdrivermock.Transaction) {
				m.AddTransactionFactory(driver.EndorserTransaction, factory)
			},
		},
		{
			name: "factory fails",
			setup: func(m *transaction.Manager, factory *fdrivermock.TransactionFactory, _ *fdrivermock.Transaction) {
				m.AddTransactionFactory(driver.EndorserTransaction, factory)
				factory.NewTransactionReturns(nil, factoryErr)
			},
			wantErr: factoryErr,
		},
		{
			name: "envelope is rejected",
			setup: func(m *transaction.Manager, factory *fdrivermock.TransactionFactory, tx *fdrivermock.Transaction) {
				m.AddTransactionFactory(driver.EndorserTransaction, factory)
				tx.SetFromEnvelopeBytesReturns(setErr)
			},
			wantErr: setErr,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			m := transaction.NewManager()
			factory := &fdrivermock.TransactionFactory{}
			tx := &fdrivermock.Transaction{}
			factory.NewTransactionReturns(tx, nil)
			tc.setup(m, factory, tx)

			got, err := m.NewTransactionFromEnvelopeBytes(t.Context(), "testchannel", raw)
			if tc.wantErr != nil {
				require.ErrorIs(t, err, tc.wantErr)
				require.Nil(t, got)
				return
			}
			require.NoError(t, err)
			wrapped, ok := got.(*transaction.WrappedTransaction)
			require.True(t, ok)
			require.Same(t, tx, wrapped.Transaction)
			require.Equal(t, driver.EndorserTransaction, wrapped.TransactionType)
			_, spec := factory.NewTransactionArgsForCall(0)
			require.Equal(t, "testchannel", spec.Channel)
			require.Equal(t, raw, tx.SetFromEnvelopeBytesArgsForCall(0))
		})
	}

	t.Run("unregistered type", func(t *testing.T) {
		t.Parallel()
		_, err := transaction.NewManager().NewTransactionFromEnvelopeBytes(t.Context(), "testchannel", raw)
		require.EqualError(t, err, "transaction type [3] not recognized")
	})
}

func TestManager_FactoryErrors(t *testing.T) {
	t.Parallel()
	factoryErr := errors.New("factory down")
	newManager := func(tx driver.Transaction, err error) *transaction.Manager {
		factory := &fdrivermock.TransactionFactory{}
		factory.NewTransactionReturns(tx, err)
		m := transaction.NewManager()
		m.AddTransactionFactory(driver.EndorserTransaction, factory)
		return m
	}
	serialized, err := json.Marshal(&transaction.SerializedTransaction{Type: driver.EndorserTransaction, Raw: []byte("raw tx")})
	require.NoError(t, err)

	t.Run("NewTransaction", func(t *testing.T) {
		t.Parallel()
		tx, err := newManager(nil, factoryErr).NewTransaction(t.Context(), driver.TransactionSpec{TransactionType: driver.EndorserTransaction, Channel: "ch"})
		require.ErrorIs(t, err, factoryErr)
		require.Nil(t, tx)
	})

	t.Run("NewTransactionFromBytes factory fails", func(t *testing.T) {
		t.Parallel()
		tx, err := newManager(nil, factoryErr).NewTransactionFromBytes(t.Context(), "ch", serialized)
		require.ErrorIs(t, err, factoryErr)
		require.Nil(t, tx)
	})

	t.Run("NewTransactionFromBytes payload is rejected", func(t *testing.T) {
		t.Parallel()
		inner := &fdrivermock.Transaction{}
		setErr := errors.New("bad payload")
		inner.SetFromBytesReturns(setErr)
		tx, err := newManager(inner, nil).NewTransactionFromBytes(t.Context(), "ch", serialized)
		require.ErrorIs(t, err, setErr)
		require.Nil(t, tx)
		require.Equal(t, []byte("raw tx"), inner.SetFromBytesArgsForCall(0))
	})

	t.Run("EndorserTransactionFactory without a channel", func(t *testing.T) {
		t.Parallel()
		provider := &mock.ChannelProvider{}
		channelErr := errors.New("unknown channel")
		provider.ChannelReturns(nil, channelErr)
		factory := transaction.NewEndorserTransactionFactory("network", provider, &vmock.SigService{})
		tx, err := factory.NewTransaction(t.Context(), driver.TransactionSpec{Channel: "ch"})
		require.ErrorIs(t, err, channelErr)
		require.Nil(t, tx)
	})

	t.Run("WrappedTransaction.Bytes", func(t *testing.T) {
		t.Parallel()
		inner := &fdrivermock.Transaction{}
		bytesErr := errors.New("marshal failed")
		inner.BytesReturns(nil, bytesErr)
		wt := transaction.WrappedTransaction{Transaction: inner, TransactionType: driver.EndorserTransaction}
		_, err := wt.Bytes()
		require.ErrorIs(t, err, bytesErr)
	})
}

// resultsOf returns the results of an endorser transaction the manager built,
// unwrapping the transaction type the manager adds.
func resultsOf(t *testing.T, tx driver.Transaction) []byte {
	t.Helper()
	if w, ok := tx.(*transaction.WrappedTransaction); ok {
		tx = w.Transaction
	}
	results, err := tx.(*transaction.Transaction).Results()
	require.NoError(t, err)
	return results
}
