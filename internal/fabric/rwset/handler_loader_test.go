/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package rwset_test

import (
	"errors"
	"testing"

	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	"github.com/stretchr/testify/require"

	fdrivermock "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/mock"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/rwset"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/rwset/fake"
	rwsetmock "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/rwset/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

func TestEndorserTransactionHandlerLoad(t *testing.T) {
	t.Parallel()

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		results := []byte("rwset-bytes")
		_, payl, chdr, _, _, _ := rwset.BuildTestEnvelope(t, cb.HeaderType_ENDORSER_TRANSACTION, results)
		expectedRWS := &fake.RWSet{NamespacesList: []driver.Namespace{"ns1"}}
		inspector := &rwsetmock.RWSetInspector{}
		inspector.NewRWSetFromBytesReturns(expectedRWS, nil)

		h := rwset.NewEndorserTransactionHandler("test-network", "mychannel", inspector)
		rws, tx, err := h.Load(t.Context(), payl, chdr)
		require.NoError(t, err)
		require.Same(t, expectedRWS, rws)
		_, txID, rwset := inspector.NewRWSetFromBytesArgsForCall(0)
		require.Equal(t, chdr.TxId, txID)
		require.Equal(t, results, rwset)
		require.Equal(t, chdr.TxId, tx.ID())
		require.Equal(t, "test-network", tx.Network())
		require.Equal(t, "mychannel", tx.Channel())
	})

	t.Run("unpack error", func(t *testing.T) {
		t.Parallel()
		_, payl, chdr, _, _, _ := rwset.BuildTestEnvelope(t, cb.HeaderType_CONFIG, []byte("rwset"))
		h := rwset.NewEndorserTransactionHandler("test-network", "mychannel", &rwsetmock.RWSetInspector{})
		_, _, err := h.Load(t.Context(), payl, chdr)
		require.Error(t, err)
		require.ErrorContains(t, err, "failed unpacking envelope")
	})

	t.Run("rwset inspector error", func(t *testing.T) {
		t.Parallel()
		_, payl, chdr, _, _, _ := rwset.BuildTestEnvelope(t, cb.HeaderType_ENDORSER_TRANSACTION, []byte("rwset"))
		inspector := &rwsetmock.RWSetInspector{}
		inspector.NewRWSetFromBytesReturns(nil, errors.New("new-rwset-failed"))
		h := rwset.NewEndorserTransactionHandler("test-network", "mychannel", inspector)
		_, _, err := h.Load(t.Context(), payl, chdr)
		require.ErrorContains(t, err, "new-rwset-failed")
	})
}

func TestEndorserTransactionReaderRead(t *testing.T) {
	t.Parallel()

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		results := rwset.BuildValidRWSetBytes(t)
		_, payl, chdr, _, _, _ := rwset.BuildTestEnvelope(t, cb.HeaderType_ENDORSER_TRANSACTION, results)

		reader := rwset.NewEndorserTransactionReader("test-network")
		rws, err := reader.Read(payl, chdr)
		require.NoError(t, err)

		_, in := rws.ReadSet.Get("ns1", "k1")
		require.True(t, in)
		require.Equal(t, []byte("v2"), rws.WriteSet.Get("ns1", "k2"))
		require.Equal(t, []byte("mv1"), rws.MetaWriteSet.Get("ns1", "k3")["m1"])
	})

	t.Run("populate error", func(t *testing.T) {
		t.Parallel()
		_, payl, chdr, _, _, _ := rwset.BuildTestEnvelope(t, cb.HeaderType_ENDORSER_TRANSACTION, []byte("bad-rwset"))
		reader := rwset.NewEndorserTransactionReader("test-network")
		_, err := reader.Read(payl, chdr)
		require.Error(t, err)
		require.ErrorContains(t, err, "provided invalid read-write set bytes")
	})
}

func TestLoaderGetRWSetFromEnv(t *testing.T) {
	t.Parallel()

	t.Run("envelope missing", func(t *testing.T) {
		t.Parallel()
		envelopeService := &fake.EnvelopeService{}
		loader := rwset.NewLoader(
			"network",
			"channel",
			envelopeService,
			nil,
			nil,
			nil,
		)
		_, _, err := loader.GetRWSetFromEnv(t.Context(), "tx1")
		require.Error(t, err)
		require.ErrorContains(t, err, "envelope does not exist")
	})

	t.Run("load envelope error", func(t *testing.T) {
		t.Parallel()
		envelopeService := &fake.EnvelopeService{ExistsValue: true, LoadErr: errors.New("load-failed")}
		loader := rwset.NewLoader(
			"network",
			"channel",
			envelopeService,
			nil,
			nil,
			nil,
		)
		_, _, err := loader.GetRWSetFromEnv(t.Context(), "tx1")
		require.Error(t, err)
		require.ErrorContains(t, err, "cannot load envelope")
	})

	t.Run("invalid envelope bytes", func(t *testing.T) {
		t.Parallel()
		envelopeService := &fake.EnvelopeService{ExistsValue: true, Envelope: []byte("bad-envelope")}
		loader := rwset.NewLoader(
			"network",
			"channel",
			envelopeService,
			nil,
			nil,
			nil,
		)
		_, _, err := loader.GetRWSetFromEnv(t.Context(), "tx1")
		require.Error(t, err)
		require.ErrorContains(t, err, "failed unmarshalling envelope")
	})

	t.Run("nil payload header", func(t *testing.T) {
		t.Parallel()
		env := &cb.Envelope{Payload: rwset.MustMarshalProto(t, &cb.Payload{Data: []byte("data")})}
		envelopeService := &fake.EnvelopeService{ExistsValue: true, Envelope: rwset.MustMarshalProto(t, env)}
		loader := rwset.NewLoader(
			"network",
			"mychannel",
			envelopeService,
			nil,
			nil,
			nil,
		)

		var err error
		require.NotPanics(t, func() {
			_, _, err = loader.GetRWSetFromEnv(t.Context(), "tx1")
		})
		require.ErrorContains(t, err, "channel mismatch, expected [mychannel], got []")
	})

	t.Run("unsupported header type", func(t *testing.T) {
		t.Parallel()
		env, _, chdr, _, _, _ := rwset.BuildTestEnvelope(t, cb.HeaderType_CONFIG, []byte("rwset"))
		envelopeService := &fake.EnvelopeService{ExistsValue: true, Envelope: rwset.MustMarshalProto(t, env)}
		loader := rwset.NewLoader(
			"network",
			"mychannel",
			envelopeService,
			nil,
			nil,
			nil,
		)
		_, _, err := loader.GetRWSetFromEnv(t.Context(), chdr.TxId)
		require.Error(t, err)
		require.ErrorContains(t, err, "header type not supported")
	})

	t.Run("channel mismatch", func(t *testing.T) {
		t.Parallel()
		env, _, chdr, _, _, _ := rwset.BuildTestEnvelope(t, cb.HeaderType_ENDORSER_TRANSACTION, []byte("rwset"))
		envelopeService := &fake.EnvelopeService{ExistsValue: true, Envelope: rwset.MustMarshalProto(t, env)}
		loader := rwset.NewLoader(
			"network",
			"channel",
			envelopeService,
			nil,
			nil,
			nil,
		)
		_, _, err := loader.GetRWSetFromEnv(t.Context(), chdr.TxId)
		require.ErrorContains(t, err, "channel mismatch, expected [channel], got [mychannel]")
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		env, _, chdr, _, _, _ := rwset.BuildTestEnvelope(t, cb.HeaderType_ENDORSER_TRANSACTION, []byte("rwset"))
		expectedRWS := &fake.RWSet{NamespacesList: []driver.Namespace{"ns1"}}
		expectedTx := &fake.ProcessTransaction{IDValue: chdr.TxId, NetworkValue: "network", ChannelValue: "mychannel"}
		handler := &rwsetmock.RWSetPayloadHandler{}
		handler.LoadReturns(expectedRWS, expectedTx, nil)
		envelopeService := &fake.EnvelopeService{ExistsValue: true, Envelope: rwset.MustMarshalProto(t, env)}

		loader := rwset.NewLoader(
			"network",
			"mychannel",
			envelopeService,
			nil,
			nil,
			nil,
		)
		loader.SetHandler(handler)

		rws, tx, err := loader.GetRWSetFromEnv(t.Context(), chdr.TxId)
		require.NoError(t, err)
		require.Same(t, expectedRWS, rws)
		require.Same(t, expectedTx, tx)
		_, payl, header := handler.LoadArgsForCall(0)
		require.Equal(t, chdr.TxId, header.TxId)
		require.NotNil(t, payl)
	})
}

func TestLoaderGetRWSetFromETx(t *testing.T) {
	t.Parallel()

	t.Run("transaction missing", func(t *testing.T) {
		t.Parallel()
		transactionService := &fake.EndorserTransactionService{}
		loader := rwset.NewLoader(
			"network",
			"channel",
			nil,
			transactionService,
			nil,
			nil,
		)
		_, _, err := loader.GetRWSetFromETx(t.Context(), "tx1")
		require.Error(t, err)
		require.ErrorContains(t, err, "transaction does not exist")
	})

	t.Run("load transaction error", func(t *testing.T) {
		t.Parallel()
		transactionService := &fake.EndorserTransactionService{ExistsValue: true, LoadErr: errors.New("load-etx-failed")}
		loader := rwset.NewLoader(
			"network",
			"channel",
			nil,
			transactionService,
			nil,
			nil,
		)
		_, _, err := loader.GetRWSetFromETx(t.Context(), "tx1")
		require.Error(t, err)
		require.ErrorContains(t, err, "cannot load etx")
	})

	t.Run("new transaction error", func(t *testing.T) {
		t.Parallel()
		transactionService := &fake.EndorserTransactionService{ExistsValue: true, Transaction: []byte("tx-bytes")}
		transactionManager := &fdrivermock.TransactionManager{}
		transactionManager.NewTransactionFromBytesReturns(nil, errors.New("new-tx-failed"))
		loader := rwset.NewLoader(
			"network",
			"channel",
			nil,
			transactionService,
			transactionManager,
			nil,
		)
		_, _, err := loader.GetRWSetFromETx(t.Context(), "tx1")
		require.ErrorContains(t, err, "new-tx-failed")
	})

	t.Run("get rwset error", func(t *testing.T) {
		t.Parallel()
		transactionService := &fake.EndorserTransactionService{ExistsValue: true, Transaction: []byte("tx-bytes")}
		transactionManager := &fdrivermock.TransactionManager{}
		transactionManager.NewTransactionFromBytesReturns(&fake.Transaction{RWSetErr: errors.New("get-rwset-failed")}, nil)
		loader := rwset.NewLoader(
			"network",
			"channel",
			nil,
			transactionService,
			transactionManager,
			nil,
		)
		_, _, err := loader.GetRWSetFromETx(t.Context(), "tx1")
		require.ErrorContains(t, err, "get-rwset-failed")
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		expectedRWS := &fake.RWSet{NamespacesList: []driver.Namespace{"ns1"}}
		expectedTx := &fake.Transaction{RWSetValue: expectedRWS}
		transactionService := &fake.EndorserTransactionService{ExistsValue: true, Transaction: []byte("tx-bytes")}
		transactionManager := &fdrivermock.TransactionManager{}
		transactionManager.NewTransactionFromBytesReturns(expectedTx, nil)
		loader := rwset.NewLoader(
			"network",
			"channel",
			nil,
			transactionService,
			transactionManager,
			nil,
		)
		rws, tx, err := loader.GetRWSetFromETx(t.Context(), "tx1")
		require.NoError(t, err)
		require.Same(t, expectedRWS, rws)
		require.Same(t, expectedTx, tx)
		_, _, raw := transactionManager.NewTransactionFromBytesArgsForCall(0)
		require.Equal(t, []byte("tx-bytes"), raw)
	})
}

func TestLoaderGetInspectingRWSetFromEnv(t *testing.T) {
	t.Parallel()

	t.Run("invalid envelope", func(t *testing.T) {
		t.Parallel()
		loader := rwset.NewLoader("network", "channel", nil, nil, nil, &rwsetmock.RWSetInspector{})
		_, _, err := loader.GetInspectingRWSetFromEnv(t.Context(), "tx1", []byte("bad-envelope"))
		require.Error(t, err)
		require.ErrorContains(t, err, "failed unmarshalling envelope")
	})

	t.Run("unpack error", func(t *testing.T) {
		t.Parallel()
		env, _, chdr, _, _, _ := rwset.BuildTestEnvelope(t, cb.HeaderType_CONFIG, []byte("rwset"))
		loader := rwset.NewLoader("network", "channel", nil, nil, nil, &rwsetmock.RWSetInspector{})
		_, _, err := loader.GetInspectingRWSetFromEnv(t.Context(), chdr.TxId, rwset.MustMarshalProto(t, env))
		require.Error(t, err)
		require.ErrorContains(t, err, "failed unpacking envelope")
	})

	t.Run("inspect error", func(t *testing.T) {
		t.Parallel()
		env, _, chdr, _, _, _ := rwset.BuildTestEnvelope(t, cb.HeaderType_ENDORSER_TRANSACTION, []byte("rwset"))
		inspector := &rwsetmock.RWSetInspector{}
		inspector.InspectRWSetReturns(nil, errors.New("inspect-failed"))
		loader := rwset.NewLoader(
			"network",
			"mychannel",
			nil,
			nil,
			nil,
			inspector,
		)
		_, _, err := loader.GetInspectingRWSetFromEnv(t.Context(), chdr.TxId, rwset.MustMarshalProto(t, env))
		require.ErrorContains(t, err, "inspect-failed")
	})

	t.Run("channel mismatch", func(t *testing.T) {
		t.Parallel()
		env, _, chdr, _, _, _ := rwset.BuildTestEnvelope(t, cb.HeaderType_ENDORSER_TRANSACTION, []byte("rwset"))
		loader := rwset.NewLoader("network", "channel", nil, nil, nil, &rwsetmock.RWSetInspector{})
		_, _, err := loader.GetInspectingRWSetFromEnv(t.Context(), chdr.TxId, rwset.MustMarshalProto(t, env))
		require.ErrorContains(t, err, "channel mismatch, expected [channel], got [mychannel]")
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		results := []byte("rwset")
		env, _, chdr, _, _, _ := rwset.BuildTestEnvelope(t, cb.HeaderType_ENDORSER_TRANSACTION, results)
		expectedRWS := &fake.RWSet{NamespacesList: []driver.Namespace{"ns1"}}
		inspector := &rwsetmock.RWSetInspector{}
		inspector.InspectRWSetReturns(expectedRWS, nil)
		loader := rwset.NewLoader(
			"network",
			"mychannel",
			nil,
			nil,
			nil,
			inspector,
		)
		rws, tx, err := loader.GetInspectingRWSetFromEnv(t.Context(), chdr.TxId, rwset.MustMarshalProto(t, env))
		require.NoError(t, err)
		require.Same(t, expectedRWS, rws)
		_, rwsetBytes, _ := inspector.InspectRWSetArgsForCall(0)
		require.Equal(t, results, rwsetBytes)
		require.Equal(t, chdr.TxId, tx.ID())
		require.Equal(t, "network", tx.Network())
		require.Equal(t, "mychannel", tx.Channel())
	})
}
