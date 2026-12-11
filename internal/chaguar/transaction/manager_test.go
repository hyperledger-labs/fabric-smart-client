/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package transaction

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Chaguar/common/api/committerpb"
	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	pb "github.com/hyperledger/fabric-protos-go-apiv2/peer"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/chaguarpb"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/fabricpb"
	fdrivermock "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/mock"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/transaction"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	viewmock "github.com/hyperledger-labs/fabric-smart-client/platform/view/mock"
)

type stubTransactionFactory struct {
	newTransaction func(ctx context.Context, spec driver.TransactionSpec) (driver.Transaction, error)
}

func (s *stubTransactionFactory) NewTransaction(ctx context.Context, spec driver.TransactionSpec) (driver.Transaction, error) {
	return s.newTransaction(ctx, spec)
}

func TestManagerBasics(t *testing.T) {
	t.Parallel()
	m := NewManager(nil)
	require.NotNil(t, m)

	env := m.NewEnvelope()
	require.NotNil(t, env)
	require.Empty(t, env.TxID())

	rawPR, err := proto.Marshal(&pb.ProposalResponse{Payload: []byte("payload")})
	require.NoError(t, err)

	pr, err := m.NewProposalResponseFromBytes(rawPR)
	require.NoError(t, err)
	require.Equal(t, []byte("payload"), pr.Payload())
}

func TestManagerTransactionFactory(t *testing.T) {
	t.Parallel()
	t.Run("missing factory", func(t *testing.T) {
		t.Parallel()
		m := NewManager(nil)

		_, err := m.transactionFactory(driver.EndorserTransaction)
		require.Error(t, err)
		require.Contains(t, err.Error(), "no transaction factory found")
	})

	t.Run("wrong stored type panics", func(t *testing.T) {
		t.Parallel()
		m := NewManager(nil)
		m.transactionFactories.Store(driver.EndorserTransaction, "not-a-factory")

		require.PanicsWithValue(t, "retrieved factory is not driver.TransactionFactory", func() {
			_, _ = m.transactionFactory(driver.EndorserTransaction)
		})
	})

	t.Run("returns stored factory", func(t *testing.T) {
		t.Parallel()
		m := NewManager(nil)
		expected := &stubTransactionFactory{}
		m.AddTransactionFactory(driver.EndorserTransaction, expected)

		factory, err := m.transactionFactory(driver.EndorserTransaction)
		require.NoError(t, err)
		require.Same(t, expected, factory)
	})
}

func TestManagerNewTransaction(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	creator := view.Identity([]byte("creator"))
	nonce := []byte("nonce")

	t.Run("factory lookup fails", func(t *testing.T) {
		t.Parallel()
		m := NewManager(nil)

		tx, err := m.NewTransaction(ctx, driver.TransactionSpec{TransactionType: driver.EndorserTransaction, Creator: creator, Nonce: nonce, TxID: "tx1", Channel: "ch1"})
		require.Nil(t, tx)
		require.Error(t, err)
		require.Contains(t, err.Error(), "no transaction factory found")
	})

	t.Run("delegates to factory", func(t *testing.T) {
		t.Parallel()
		m := NewManager(nil)
		expectedTx := &Transaction{TTxID: "tx1", TChannel: "ch1"}

		spec := driver.TransactionSpec{TransactionType: driver.EndorserTransaction, Creator: creator, Nonce: nonce, TxID: "tx1", Channel: "ch1"}
		factory := &stubTransactionFactory{
			newTransaction: func(gotCtx context.Context, got driver.TransactionSpec) (driver.Transaction, error) {
				require.Equal(t, ctx, gotCtx)
				require.Equal(t, spec, got)
				return expectedTx, nil
			},
		}
		m.AddTransactionFactory(driver.EndorserTransaction, factory)

		tx, err := m.NewTransaction(ctx, spec)
		require.NoError(t, err)
		require.Same(t, expectedTx, tx)
	})
}

func TestManagerNewTransactionFromBytes(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	t.Run("missing default factory", func(t *testing.T) {
		t.Parallel()
		m := NewManager(nil)

		tx, err := m.NewTransactionFromBytes(ctx, "ch1", []byte(`{"TTxID":"tx1"}`))
		require.Nil(t, tx)
		require.Error(t, err)
		require.Contains(t, err.Error(), "no transaction factory found")
	})

	t.Run("factory creation fails", func(t *testing.T) {
		t.Parallel()
		m := NewManager(nil)
		m.AddTransactionFactory(driver.EndorserTransaction, &stubTransactionFactory{
			newTransaction: func(context.Context, driver.TransactionSpec) (driver.Transaction, error) {
				return nil, assertErr("boom")
			},
		})

		tx, err := m.NewTransactionFromBytes(ctx, "ch1", []byte(`{"TTxID":"tx1"}`))
		require.Nil(t, tx)
		require.EqualError(t, err, "boom")
	})

	t.Run("SetFromBytes fails", func(t *testing.T) {
		t.Parallel()
		m := NewManager(nil)
		m.AddTransactionFactory(driver.EndorserTransaction, &stubTransactionFactory{
			newTransaction: func(context.Context, driver.TransactionSpec) (driver.Transaction, error) {
				return &Transaction{fns: &fdrivermock.FabricNetworkService{ChannelStub: func(string) (driver.Channel, error) { return nil, nil }}}, nil
			},
		})

		tx, err := m.NewTransactionFromBytes(ctx, "ch1", []byte("not-json"))
		require.Nil(t, tx)
		require.Error(t, err)
		require.Contains(t, err.Error(), "json unmarshal from bytes")
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		m := NewManager(nil)
		m.AddTransactionFactory(driver.EndorserTransaction, &stubTransactionFactory{
			newTransaction: func(context.Context, driver.TransactionSpec) (driver.Transaction, error) {
				return &Transaction{TNetwork: "local", fns: &fdrivermock.FabricNetworkService{ChannelStub: func(string) (driver.Channel, error) { return nil, nil }}}, nil
			},
		})

		// The sender's network name, net1, does not replace the local one.
		raw := []byte(`{"TTxID":"tx1","TChannel":"ch1","TNetwork":"net1","TTransient":{"k":"dg=="}}`)
		tx, err := m.NewTransactionFromBytes(ctx, "ignored-channel", raw)
		require.NoError(t, err)

		concrete, ok := tx.(*Transaction)
		require.True(t, ok)
		require.Equal(t, "tx1", concrete.ID())
		require.Equal(t, "ch1", concrete.Channel())
		require.Equal(t, "local", concrete.Network())
		require.Equal(t, driver.TransientMap{"k": []byte("v")}, concrete.Transient())
	})
}

// endorsedChaguarTx returns the JSON of an endorsed Fabric-x transaction, as Transaction.Bytes
// produces it, the same transaction as an envelope, and a manager that decodes both.
func endorsedChaguarTx(t *testing.T) (jsonRaw, envRaw []byte, m *Manager) {
	t.Helper()
	_, creator := mustSerializedIdentityWithRealCert(t, "Org1MSP")
	rws := &fdrivermock.RWSet{}
	rws.BytesReturns(mustRawTx(t, sampleTx("ns1", "key1", "v1")), nil)
	tx := &Transaction{
		TTxID: "tx1", TNonce: []byte("nonce"), TCreator: creator,
		TChannel: "channel1", TChaincode: "cc", TFunction: "invoke", channel: endorsingChannel(), rwSetHandle: rws,
	}
	require.NoError(t, tx.EndorseWithSigner(t.Context(), creator, &viewmock.Signer{}))
	jsonRaw, err := tx.Bytes()
	require.NoError(t, err)
	envRaw, err = fabricpb.EnvelopeFromJSONFor(jsonRaw, chaguarpb.Platform)
	require.NoError(t, err)
	m = NewManager(nil)
	m.AddTransactionFactory(driver.EndorserTransaction, &stubTransactionFactory{
		newTransaction: func(context.Context, driver.TransactionSpec) (driver.Transaction, error) {
			return &Transaction{fns: &fdrivermock.FabricNetworkService{ChannelStub: func(string) (driver.Channel, error) { return nil, nil }}}, nil
		},
	})
	return jsonRaw, envRaw, m
}

func TestNewTransactionFromBytesReadsEnvelope(t *testing.T) {
	t.Parallel()
	jsonRaw, envRaw, m := endorsedChaguarTx(t)

	fromJSON, err := m.NewTransactionFromBytes(t.Context(), "channel1", jsonRaw)
	require.NoError(t, err)
	fromEnv, err := m.NewTransactionFromBytes(t.Context(), "channel1", envRaw)
	require.NoError(t, err)

	require.Equal(t, "tx1", fromJSON.ID())
	require.Equal(t, fromJSON.ID(), fromEnv.ID())
	plainResults, err := fromJSON.(interface{ Results() ([]byte, error) }).Results()
	require.NoError(t, err)
	envResults, err := fromEnv.(interface{ Results() ([]byte, error) }).Results()
	require.NoError(t, err)
	require.NotEmpty(t, plainResults)
	require.Equal(t, plainResults, envResults)
}

func TestNewTransactionFromBytesRejectsOtherPlatform(t *testing.T) {
	t.Parallel()
	_, envRaw, m := endorsedChaguarTx(t)
	env := &fabricpb.TransactionEnvelope{}
	require.NoError(t, proto.Unmarshal(envRaw, env))
	env.Platform = "generic"
	other, err := proto.Marshal(env)
	require.NoError(t, err)

	_, err = m.NewTransactionFromBytes(t.Context(), "channel1", other)
	require.ErrorContains(t, err, "transaction for platform [generic] on a [chaguar] network")
}

// A keyless Fabric envelope, which a node routes to its default network, is refused by a
// Fabric-x network instead of being decoded as an empty transaction.
func TestNewTransactionFromBytesRejectsKeylessFabricEnvelope(t *testing.T) {
	t.Parallel()
	_, _, m := endorsedChaguarTx(t)
	wrapped, err := json.Marshal(&transaction.SerializedTransaction{Type: driver.EndorserTransaction, Raw: []byte(`{"TTxID":"tx1","TChannel":"channel1"}`)})
	require.NoError(t, err)
	env, err := fabricpb.EnvelopeFromJSON(wrapped)
	require.NoError(t, err)

	_, err = m.NewTransactionFromBytes(t.Context(), "channel1", env)
	require.ErrorContains(t, err, "transaction for platform [generic] on a [chaguar] network")
}

func TestManagerNewTransactionFromEnvelopeBytes(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	t.Run("missing default factory", func(t *testing.T) {
		t.Parallel()
		m := NewManager(nil)

		tx, err := m.NewTransactionFromEnvelopeBytes(ctx, "ch1", []byte("env"))
		require.Nil(t, tx)
		require.Error(t, err)
		require.Contains(t, err.Error(), "no transaction factory found")
	})

	t.Run("factory creation fails", func(t *testing.T) {
		t.Parallel()
		m := NewManager(nil)
		m.AddTransactionFactory(driver.EndorserTransaction, &stubTransactionFactory{
			newTransaction: func(context.Context, driver.TransactionSpec) (driver.Transaction, error) {
				return nil, assertErr("boom")
			},
		})

		tx, err := m.NewTransactionFromEnvelopeBytes(ctx, "ch1", []byte("env"))
		require.Nil(t, tx)
		require.EqualError(t, err, "boom")
	})

	t.Run("SetFromEnvelopeBytes fails", func(t *testing.T) {
		t.Parallel()
		m := NewManager(nil)
		m.AddTransactionFactory(driver.EndorserTransaction, &stubTransactionFactory{
			newTransaction: func(context.Context, driver.TransactionSpec) (driver.Transaction, error) {
				return &Transaction{fns: &fdrivermock.FabricNetworkService{ChannelStub: func(string) (driver.Channel, error) { return nil, nil }}}, nil
			},
		})

		tx, err := m.NewTransactionFromEnvelopeBytes(ctx, "ch1", []byte("not-an-envelope"))
		require.Nil(t, tx)
		require.Error(t, err)
		require.Contains(t, err.Error(), "unpack envelope from bytes")
	})
}

func TestManagerProcessedTransactionDelegation(t *testing.T) {
	t.Parallel()
	m := NewManager(nil)
	payloadRaw := mustEnvelopePayloadBytes(t, "tx1", []byte("results"))
	envRaw := mustEnvelopeBytes(t, payloadRaw)
	ptRaw := mustProcessedTransactionBytes(t, int32(committerpb.Status_COMMITTED), payloadRaw)

	ptFromPayload, headerType, err := m.NewProcessedTransactionFromEnvelopePayload(payloadRaw)
	require.NoError(t, err)
	require.Equal(t, int32(cb.HeaderType_MESSAGE), headerType)
	require.Equal(t, "tx1", ptFromPayload.TxID())
	require.Equal(t, []byte("results"), ptFromPayload.Results())

	ptFromEnv, err := m.NewProcessedTransactionFromEnvelopeRaw(envRaw)
	require.NoError(t, err)
	require.Equal(t, "tx1", ptFromEnv.TxID())
	require.Equal(t, []byte("results"), ptFromEnv.Results())
	require.Equal(t, envRaw, ptFromEnv.Envelope())

	pt, err := m.NewProcessedTransaction(ptRaw)
	require.NoError(t, err)
	require.Equal(t, "tx1", pt.TxID())
	require.Equal(t, []byte("results"), pt.Results())
	require.Equal(t, int32(committerpb.Status_COMMITTED), pt.ValidationCode())
	require.True(t, pt.IsValid())
	require.NotEmpty(t, pt.Envelope())
}

func TestNewProcessedTransactionConstructorsAndAccessors(t *testing.T) {
	t.Parallel()
	t.Run("from envelope payload invalid payload", func(t *testing.T) {
		t.Parallel()
		pt, headerType, err := NewProcessedTransactionFromEnvelopePayload([]byte("not-a-payload"))
		require.Nil(t, pt)
		require.Equal(t, int32(-1), headerType)
		require.Error(t, err)
		require.Contains(t, err.Error(), "failed to unmarshal payload")
	})

	t.Run("from envelope raw invalid envelope", func(t *testing.T) {
		t.Parallel()
		pt, err := NewProcessedTransactionFromEnvelopeRaw([]byte("not-an-envelope"))
		require.Nil(t, pt)
		require.Error(t, err)
	})

	t.Run("from processed transaction invalid protobuf", func(t *testing.T) {
		t.Parallel()
		pt, err := NewProcessedTransaction([]byte("not-a-processed-tx"))
		require.Nil(t, pt)
		require.Error(t, err)
		require.Contains(t, err.Error(), "unmarshal failed")
	})

	t.Run("from processed transaction invalid embedded envelope", func(t *testing.T) {
		t.Parallel()
		raw, err := proto.Marshal(&pb.ProcessedTransaction{
			ValidationCode:      int32(committerpb.Status_COMMITTED),
			TransactionEnvelope: &cb.Envelope{Payload: []byte("not-a-payload")},
		})
		require.NoError(t, err)

		pt, err := NewProcessedTransaction(raw)
		require.Nil(t, pt)
		require.Error(t, err)
		require.Contains(t, err.Error(), "failed to unmarshal payload")
	})

	t.Run("is valid false when validation code differs", func(t *testing.T) {
		t.Parallel()
		payloadRaw := mustEnvelopePayloadBytes(t, "tx2", []byte("results-2"))
		raw := mustProcessedTransactionBytes(t, int32(committerpb.Status_ABORTED_SIGNATURE_INVALID), payloadRaw)

		pt, err := NewProcessedTransaction(raw)
		require.NoError(t, err)
		require.Equal(t, "tx2", pt.TxID())
		require.Equal(t, []byte("results-2"), pt.Results())
		require.Equal(t, int32(committerpb.Status_ABORTED_SIGNATURE_INVALID), pt.ValidationCode())
		require.False(t, pt.IsValid())
		require.NotEmpty(t, pt.Envelope())
	})
}

func mustEnvelopePayloadBytes(t *testing.T, txID string, results []byte) []byte {
	t.Helper()

	chdr, err := proto.Marshal(&cb.ChannelHeader{
		Type: int32(cb.HeaderType_MESSAGE),
		TxId: txID,
	})
	require.NoError(t, err)

	payload, err := proto.Marshal(&cb.Payload{
		Header: &cb.Header{ChannelHeader: chdr},
		Data:   results,
	})
	require.NoError(t, err)

	return payload
}

func mustEnvelopeBytes(t *testing.T, payloadRaw []byte) []byte {
	t.Helper()

	raw, err := proto.Marshal(&cb.Envelope{Payload: payloadRaw})
	require.NoError(t, err)
	return raw
}

func mustProcessedTransactionBytes(t *testing.T, validationCode int32, payloadRaw []byte) []byte {
	t.Helper()

	raw, err := proto.Marshal(&pb.ProcessedTransaction{
		ValidationCode:      validationCode,
		TransactionEnvelope: &cb.Envelope{Payload: payloadRaw},
	})
	require.NoError(t, err)
	return raw
}

type assertErr string

func (e assertErr) Error() string { return string(e) }
