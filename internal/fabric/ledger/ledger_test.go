/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package ledger

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	pb "github.com/hyperledger/fabric-protos-go-apiv2/peer"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	fdrivermock "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/mock"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/protoutil"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
)

func setupTestLedger(t *testing.T) (*Ledger, *fdrivermock.ChaincodeManager, *fdrivermock.LocalMembership, *fdrivermock.ConfigService, *fdrivermock.TransactionManager) {
	t.Helper()
	mockCM := &fdrivermock.ChaincodeManager{}
	mockLM := &fdrivermock.LocalMembership{}
	mockCS := &fdrivermock.ConfigService{}
	mockTM := &fdrivermock.TransactionManager{}
	l := New("test-channel", mockCM, mockLM, mockCS, mockTM)
	return l, mockCM, mockLM, mockCS, mockTM
}

func TestGetLedgerInfo(t *testing.T) {
	t.Parallel()

	bi := &cb.BlockchainInfo{
		Height:            10,
		CurrentBlockHash:  []byte("current"),
		PreviousBlockHash: []byte("previous"),
	}
	raw, _ := proto.Marshal(bi)

	tests := []struct {
		name          string
		queryRes      []byte
		queryErr      error
		wantErr       bool
		expectedError string
	}{
		{
			name:     "Success",
			queryRes: raw,
			queryErr: nil,
			wantErr:  false,
		},
		{
			name:          "QueryFailure",
			queryRes:      nil,
			queryErr:      errors.New("query-failed"),
			wantErr:       true,
			expectedError: "failed querying chain info",
		},
		{
			name:          "UnmarshalFailure",
			queryRes:      []byte("invalid-proto"),
			queryErr:      nil,
			wantErr:       true,
			expectedError: "failed unmarshalling block info",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			l, mockCM, mockLM, mockCS, _ := setupTestLedger(t)

			mockInvocation := &fdrivermock.ChaincodeInvocation{}
			mockInvocation.QueryReturns(tt.queryRes, tt.queryErr)
			mockInvocation.WithSignerIdentityReturns(mockInvocation)
			mockInvocation.WithEndorsersByConnConfigReturns(mockInvocation)

			mockCC := &fdrivermock.Chaincode{}
			mockCC.NewInvocationReturns(mockInvocation)

			mockCM.ChaincodeReturns(mockCC)
			mockLM.DefaultIdentityReturns(view.Identity("alice"))
			mockCS.PickPeerReturns(&grpcconn.ConnectionConfig{Address: "peer0:7051"})

			info, err := l.GetLedgerInfo(t.Context())
			if tt.wantErr {
				require.Error(t, err)
				require.Contains(t, err.Error(), tt.expectedError)
			} else {
				require.NoError(t, err)
				require.NotNil(t, info)
				require.Equal(t, uint64(10), info.Height)
			}
		})
	}
}

func TestGetTransactionByID(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		queryRes []byte
		queryErr error
		wantErr  bool
	}{
		{
			name:     "Success",
			queryRes: mustMarshal(t, &pb.ProcessedTransaction{ValidationCode: int32(pb.TxValidationCode_VALID)}),
			queryErr: nil,
			wantErr:  false,
		},
		{
			name:     "QueryFailure",
			queryRes: nil,
			queryErr: errors.New("failed"),
			wantErr:  true,
		},
		{
			name:     "UnmarshalFailure",
			queryRes: []byte("not a processed transaction"),
			wantErr:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			l, mockCM, mockLM, mockCS, mockTM := setupTestLedger(t)

			mockInvocation := &fdrivermock.ChaincodeInvocation{}
			mockInvocation.QueryReturns(tt.queryRes, tt.queryErr)
			mockInvocation.WithSignerIdentityReturns(mockInvocation)
			mockInvocation.WithEndorsersByConnConfigReturns(mockInvocation)

			mockCC := &fdrivermock.Chaincode{}
			mockCC.NewInvocationReturns(mockInvocation)

			mockCM.ChaincodeReturns(mockCC)
			mockLM.DefaultIdentityReturns(view.Identity("alice"))
			mockCS.PickPeerReturns(&grpcconn.ConnectionConfig{Address: "peer0:7051"})

			mockPT := &fdrivermock.ProcessedTransaction{}
			mockTM.NewProcessedTransactionReturns(mockPT, nil)

			res, err := l.GetTransactionByID(t.Context(), "tx1")
			if tt.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				require.Equal(t, mockPT, res)
			}
		})
	}
}

// TestGetTransactionByIDShadowed checks that a lookup whose first envelope is
// invalid returns the valid endorser transaction with the same txID in its
// block, as committer.ShadowedEnvelopes rules, and the first envelope
// otherwise. A valid lookup issues no block query, and a block that cannot be
// fetched or parsed is an error, never the forgery's verdict.
func TestGetTransactionByIDShadowed(t *testing.T) {
	t.Parallel()
	const txID = "tx1"
	forged := envelope(t, cb.HeaderType_ENDORSER_TRANSACTION, txID, "forged")
	forgedMessage := envelope(t, cb.HeaderType_MESSAGE, txID, "forged")
	honest := envelope(t, cb.HeaderType_ENDORSER_TRANSACTION, txID, "honest")
	config := envelope(t, cb.HeaderType_CONFIG, txID, "config")
	other := envelope(t, cb.HeaderType_ENDORSER_TRANSACTION, "tx2", "other")
	garbage := &cb.Envelope{Payload: []byte("not a payload")}

	tests := []struct {
		name    string
		lookup  *cb.Envelope
		code    pb.TxValidationCode
		block   []byte // GetBlockByTxID result; nil fails the query
		want    *cb.Envelope
		wantVC  pb.TxValidationCode
		wantErr string
	}{
		{
			name:   "ValidLookup",
			lookup: honest, code: pb.TxValidationCode_VALID,
			want: honest, wantVC: pb.TxValidationCode_VALID,
		},
		{
			name:   "ForgedEndorserThenHonest",
			lookup: forged, code: pb.TxValidationCode_BAD_PROPOSAL_TXID,
			block: blockOf(t, []*cb.Envelope{forged, honest}, pb.TxValidationCode_BAD_PROPOSAL_TXID, pb.TxValidationCode_VALID),
			want:  honest, wantVC: pb.TxValidationCode_VALID,
		},
		{
			name:   "ForgedMessageThenHonest",
			lookup: forgedMessage, code: pb.TxValidationCode_UNSUPPORTED_TX_PAYLOAD,
			block: blockOf(t, []*cb.Envelope{forgedMessage, other, honest}, pb.TxValidationCode_UNSUPPORTED_TX_PAYLOAD, pb.TxValidationCode_VALID, pb.TxValidationCode_VALID),
			want:  honest, wantVC: pb.TxValidationCode_VALID,
		},
		{
			name:   "UnparsableEnvelopeBeforeHonest",
			lookup: forged, code: pb.TxValidationCode_BAD_PROPOSAL_TXID,
			block: blockOf(t, []*cb.Envelope{forged, garbage, honest}, pb.TxValidationCode_BAD_PROPOSAL_TXID, pb.TxValidationCode_VALID, pb.TxValidationCode_VALID),
			want:  honest, wantVC: pb.TxValidationCode_VALID,
		},
		{
			name:   "NoValidTwin",
			lookup: forged, code: pb.TxValidationCode_MVCC_READ_CONFLICT,
			block: blockOf(t, []*cb.Envelope{forged, other}, pb.TxValidationCode_MVCC_READ_CONFLICT, pb.TxValidationCode_VALID),
			want:  forged, wantVC: pb.TxValidationCode_MVCC_READ_CONFLICT,
		},
		{
			// The twin is invalid too, so it does not shadow the forgery and
			// the lookup keeps the first envelope. The block stores the
			// forgery as an unparsable envelope, so only the twin can match.
			name:   "InvalidTwinDoesNotShadow",
			lookup: forged, code: pb.TxValidationCode_BAD_PROPOSAL_TXID,
			block: blockOf(t, []*cb.Envelope{garbage, honest}, pb.TxValidationCode_BAD_PROPOSAL_TXID, pb.TxValidationCode_MVCC_READ_CONFLICT),
			want:  forged, wantVC: pb.TxValidationCode_BAD_PROPOSAL_TXID,
		},
		{
			name:   "ValidConfigDoesNotShadow",
			lookup: forged, code: pb.TxValidationCode_BAD_PROPOSAL_TXID,
			block: blockOf(t, []*cb.Envelope{forged, config}, pb.TxValidationCode_BAD_PROPOSAL_TXID, pb.TxValidationCode_VALID),
			want:  forged, wantVC: pb.TxValidationCode_BAD_PROPOSAL_TXID,
		},
		{
			name:   "TwinBeyondValidationFlags",
			lookup: forged, code: pb.TxValidationCode_BAD_PROPOSAL_TXID,
			block: blockOf(t, []*cb.Envelope{forged, honest}, pb.TxValidationCode_BAD_PROPOSAL_TXID),
			want:  forged, wantVC: pb.TxValidationCode_BAD_PROPOSAL_TXID,
		},
		{
			name:   "NoTransactionsFilter",
			lookup: forged, code: pb.TxValidationCode_BAD_PROPOSAL_TXID,
			block: mustMarshal(t, &cb.Block{Data: &cb.BlockData{Data: [][]byte{mustMarshal(t, forged), mustMarshal(t, honest)}}}),
			want:  forged, wantVC: pb.TxValidationCode_BAD_PROPOSAL_TXID,
		},
		{
			// Without a valid twin, the parse error of a non-endorser
			// forgery is returned, as before.
			name:   "MessageForgeryWithoutTwin",
			lookup: forgedMessage, code: pb.TxValidationCode_UNSUPPORTED_TX_PAYLOAD,
			block:   blockOf(t, []*cb.Envelope{forgedMessage, other}, pb.TxValidationCode_UNSUPPORTED_TX_PAYLOAD, pb.TxValidationCode_VALID),
			wantErr: "only EndorserClient Transactions are supported",
		},
		{
			name:   "BlockQueryFailure",
			lookup: forged, code: pb.TxValidationCode_BAD_PROPOSAL_TXID,
			wantErr: "failed fetching block of transaction [tx1]",
		},
		{
			name:   "BlockUnmarshalFailure",
			lookup: forged, code: pb.TxValidationCode_BAD_PROPOSAL_TXID,
			block:   []byte("not a block"),
			wantErr: "failed unmarshalling block of transaction [tx1]",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			l, mockCM, mockLM, mockCS, mockTM := setupTestLedger(t)
			mockLM.DefaultIdentityReturns(view.Identity("alice"))
			queryPeer := &grpcconn.ConnectionConfig{Address: "peer0:7051"}
			mockCS.PickPeerReturns(queryPeer)

			// Each qscc function gets its own invocation.
			lookup := mustMarshal(t, &pb.ProcessedTransaction{TransactionEnvelope: tt.lookup, ValidationCode: int32(tt.code)})
			var blockQueries atomic.Int32
			mockCC := &fdrivermock.Chaincode{}
			mockCC.NewInvocationStub = func(function string, _ ...any) driver.ChaincodeInvocation {
				inv := &fdrivermock.ChaincodeInvocation{}
				inv.WithEndorsersByConnConfigStub = func(ccs ...*grpcconn.ConnectionConfig) driver.ChaincodeInvocation {
					require.Equal(t, []*grpcconn.ConnectionConfig{queryPeer}, ccs)
					return inv
				}
				inv.WithSignerIdentityReturns(inv)
				switch {
				case function == GetTransactionByID:
					inv.QueryReturns(lookup, nil)
				case function == GetBlockByTxID && tt.block == nil:
					blockQueries.Add(1)
					inv.QueryReturns(nil, errors.New("peer unavailable"))
				case function == GetBlockByTxID:
					blockQueries.Add(1)
					inv.QueryReturns(tt.block, nil)
				}
				return inv
			}
			mockCM.ChaincodeReturns(mockCC)
			// The fake reports the envelope and code it was built from, so the
			// test sees which one the ledger chose. Like the transaction
			// manager, it rejects an envelope that is not an endorser
			// transaction.
			mockTM.NewProcessedTransactionStub = func(raw []byte) (driver.ProcessedTransaction, error) {
				pt := &pb.ProcessedTransaction{}
				if err := proto.Unmarshal(raw, pt); err != nil {
					return nil, err
				}
				_, _, chdr, err := protoutil.UnmarshalTx(mustMarshal(t, pt.GetTransactionEnvelope()))
				if err != nil {
					return nil, err
				}
				if cb.HeaderType(chdr.GetType()) != cb.HeaderType_ENDORSER_TRANSACTION {
					return nil, errors.New("only EndorserClient Transactions are supported")
				}
				res := &fdrivermock.ProcessedTransaction{}
				res.EnvelopeReturns(mustMarshal(t, pt.GetTransactionEnvelope()))
				res.ValidationCodeReturns(pt.GetValidationCode())
				res.IsValidReturns(pt.GetValidationCode() == int32(pb.TxValidationCode_VALID))
				return res, nil
			}

			res, err := l.GetTransactionByID(t.Context(), txID)
			require.Equal(t, 1, mockCS.PickPeerCallCount(), "both queries go to the same peer")
			wantQueries := int32(1)
			if tt.code == pb.TxValidationCode_VALID {
				wantQueries = 0
			}
			require.Equal(t, wantQueries, blockQueries.Load(), "block queries")
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				require.Nil(t, res)
				return
			}
			require.NoError(t, err)
			require.Equal(t, mustMarshal(t, tt.want), res.Envelope())
			require.Equal(t, int32(tt.wantVC), res.ValidationCode())
		})
	}
}

// envelope returns an envelope with the given header type and txID whose
// payload data is tag, so that envelopes with the same txID differ.
func envelope(t *testing.T, typ cb.HeaderType, txID, tag string) *cb.Envelope {
	t.Helper()
	chdr := mustMarshal(t, &cb.ChannelHeader{Type: int32(typ), TxId: txID})
	payload := mustMarshal(t, &cb.Payload{Header: &cb.Header{ChannelHeader: chdr}, Data: []byte(tag)})
	return &cb.Envelope{Payload: payload}
}

// blockOf returns the bytes of a block holding envs with the given validation
// codes.
func blockOf(t *testing.T, envs []*cb.Envelope, txCodes ...pb.TxValidationCode) []byte {
	t.Helper()
	data := make([][]byte, len(envs))
	for i, env := range envs {
		data[i] = mustMarshal(t, env)
	}
	flags := make([]byte, len(txCodes))
	for i, code := range txCodes {
		flags[i] = byte(code) //nolint:gosec // validation codes fit in a byte, as in the transactions filter
	}
	metadata := make([][]byte, int(cb.BlockMetadataIndex_TRANSACTIONS_FILTER)+1)
	metadata[cb.BlockMetadataIndex_TRANSACTIONS_FILTER] = flags
	return mustMarshal(t, &cb.Block{
		Header:   &cb.BlockHeader{Number: 7},
		Data:     &cb.BlockData{Data: data},
		Metadata: &cb.BlockMetadata{Metadata: metadata},
	})
}

func mustMarshal(t *testing.T, m proto.Message) []byte {
	t.Helper()
	raw, err := proto.Marshal(m)
	require.NoError(t, err)
	return raw
}

func TestGetBlockNumberByTxID(t *testing.T) {
	t.Parallel()

	block := &cb.Block{
		Header: &cb.BlockHeader{
			Number: 10,
		},
	}
	raw, _ := proto.Marshal(block)

	// A Block with no Header is a valid protobuf encoding, so a peer can
	// return one that unmarshals cleanly.
	noHeaderRaw, err := proto.Marshal(&cb.Block{})
	require.NoError(t, err)

	tests := []struct {
		name        string
		queryRes    []byte
		queryErr    error
		wantErr     bool
		errContains string
	}{
		{
			name:     "Success",
			queryRes: raw,
			queryErr: nil,
			wantErr:  false,
		},
		{
			name:     "QueryFailure",
			queryRes: nil,
			queryErr: errors.New("failed"),
			wantErr:  true,
		},
		{
			name:        "NilHeader",
			queryRes:    noHeaderRaw,
			queryErr:    nil,
			wantErr:     true,
			errContains: "has no header",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			l, mockCM, mockLM, mockCS, _ := setupTestLedger(t)

			mockInvocation := &fdrivermock.ChaincodeInvocation{}
			mockInvocation.QueryReturns(tt.queryRes, tt.queryErr)
			mockInvocation.WithSignerIdentityReturns(mockInvocation)
			mockInvocation.WithEndorsersByConnConfigReturns(mockInvocation)

			mockCC := &fdrivermock.Chaincode{}
			mockCC.NewInvocationReturns(mockInvocation)

			mockCM.ChaincodeReturns(mockCC)
			mockLM.DefaultIdentityReturns(view.Identity("alice"))
			mockCS.PickPeerReturns(&grpcconn.ConnectionConfig{Address: "peer0:7051"})

			res, err := l.GetBlockNumberByTxID(t.Context(), "tx1")
			if tt.wantErr {
				require.Error(t, err)
				if tt.errContains != "" {
					require.ErrorContains(t, err, tt.errContains)
				}
			} else {
				require.NoError(t, err)
				require.Equal(t, uint64(10), res)
			}
		})
	}
}

func TestGetBlockByNumber(t *testing.T) {
	t.Parallel()

	block := &cb.Block{
		Data: &cb.BlockData{
			Data: [][]byte{[]byte("data")},
		},
	}
	raw, _ := proto.Marshal(block)

	tests := []struct {
		name     string
		queryRes []byte
		queryErr error
		wantErr  bool
	}{
		{
			name:     "Success",
			queryRes: raw,
			queryErr: nil,
			wantErr:  false,
		},
		{
			name:     "QueryFailure",
			queryRes: nil,
			queryErr: errors.New("failed"),
			wantErr:  true,
		},
		{
			name:     "UnmarshalFailure",
			queryRes: []byte("invalid"),
			queryErr: nil,
			wantErr:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			l, mockCM, mockLM, mockCS, _ := setupTestLedger(t)

			mockInvocation := &fdrivermock.ChaincodeInvocation{}
			mockInvocation.QueryReturns(tt.queryRes, tt.queryErr)
			mockInvocation.WithSignerIdentityReturns(mockInvocation)
			mockInvocation.WithEndorsersByConnConfigReturns(mockInvocation)

			mockCC := &fdrivermock.Chaincode{}
			mockCC.NewInvocationReturns(mockInvocation)

			mockCM.ChaincodeReturns(mockCC)
			mockLM.DefaultIdentityReturns(view.Identity("alice"))
			mockCS.PickPeerReturns(&grpcconn.ConnectionConfig{Address: "peer0:7051"})

			res, err := l.GetBlockByNumber(t.Context(), 10)
			if tt.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				require.NotNil(t, res)
			}
		})
	}
}

func TestBlock(t *testing.T) {
	t.Parallel()

	setup := func() (*Block, *fdrivermock.TransactionManager, []byte) {
		mockTM := &fdrivermock.TransactionManager{}
		env := &cb.Envelope{Payload: []byte("payload1")}
		rawEnv, _ := proto.Marshal(env)

		block := &cb.Block{
			Data: &cb.BlockData{
				Data: [][]byte{rawEnv},
			},
			Metadata: &cb.BlockMetadata{
				Metadata: [][]byte{
					nil,
					nil,
					{byte(pb.TxValidationCode_VALID)},
				},
			},
		}

		b := &Block{
			Block:              block,
			TransactionManager: mockTM,
		}
		return b, mockTM, rawEnv
	}

	t.Run("DataAt", func(t *testing.T) {
		t.Parallel()
		b, _, rawEnv := setup()
		require.Equal(t, rawEnv, b.DataAt(0))
	})

	t.Run("ProcessedTransaction", func(t *testing.T) {
		t.Parallel()
		b, mockTM, rawEnv := setup()
		mockTM.NewProcessedTransactionReturns(&fdrivermock.ProcessedTransaction{}, nil)
		pt, err := b.ProcessedTransaction(0)
		require.NoError(t, err)
		require.NotNil(t, pt)

		// Error path: unmarshal fails
		b.Data.Data[0] = []byte("invalid-proto")
		_, err = b.ProcessedTransaction(0)
		require.Error(t, err)

		// Error path: NewProcessedTransaction fails
		b.Data.Data[0] = rawEnv
		mockTM.NewProcessedTransactionReturns(nil, errors.New("failed"))
		_, err = b.ProcessedTransaction(0)
		require.Error(t, err)
	})

	// Regression test: ProcessedTransaction used to index straight into
	// b.Data.Data[i] and b.Metadata.Metadata[TRANSACTIONS_FILTER][i] with no
	// bounds checking. A malformed/malicious block (e.g. one whose
	// TRANSACTIONS_FILTER metadata entry is shorter than Data.Data, or an
	// out-of-range index requested by a caller) crashes the whole process with
	// an index-out-of-range panic instead of returning an error.
	t.Run("out of range index does not panic", func(t *testing.T) {
		t.Parallel()
		b, _, _ := setup()

		require.NotPanics(t, func() {
			_, err := b.ProcessedTransaction(5)
			require.Error(t, err)
		})
	})

	t.Run("undersized transactions filter does not panic", func(t *testing.T) {
		t.Parallel()
		mockTM := &fdrivermock.TransactionManager{}
		env := &cb.Envelope{Payload: []byte("payload1")}
		rawEnv, _ := proto.Marshal(env)

		// Two data entries but the TRANSACTIONS_FILTER metadata entry only
		// covers the first one.
		block := &cb.Block{
			Data: &cb.BlockData{
				Data: [][]byte{rawEnv, rawEnv},
			},
			Metadata: &cb.BlockMetadata{
				Metadata: [][]byte{
					nil,
					nil,
					{byte(pb.TxValidationCode_VALID)},
				},
			},
		}
		b := &Block{Block: block, TransactionManager: mockTM}

		require.NotPanics(t, func() {
			_, err := b.ProcessedTransaction(1)
			require.Error(t, err)
		})
	})

	t.Run("missing metadata does not panic", func(t *testing.T) {
		t.Parallel()
		mockTM := &fdrivermock.TransactionManager{}
		env := &cb.Envelope{Payload: []byte("payload1")}
		rawEnv, _ := proto.Marshal(env)

		block := &cb.Block{
			Data: &cb.BlockData{
				Data: [][]byte{rawEnv},
			},
			Metadata: &cb.BlockMetadata{
				Metadata: [][]byte{},
			},
		}
		b := &Block{Block: block, TransactionManager: mockTM}

		require.NotPanics(t, func() {
			_, err := b.ProcessedTransaction(0)
			require.Error(t, err)
		})
	})

	// Regression test: block.Data and block.Metadata are populated
	// independently by whoever produced the block, so a malformed block can
	// have either be nil entirely - not just shorter than expected.
	t.Run("nil Data does not panic", func(t *testing.T) {
		t.Parallel()
		mockTM := &fdrivermock.TransactionManager{}
		block := &cb.Block{
			Metadata: &cb.BlockMetadata{
				Metadata: [][]byte{nil, nil, {byte(pb.TxValidationCode_VALID)}},
			},
		}
		b := &Block{Block: block, TransactionManager: mockTM}

		require.NotPanics(t, func() {
			require.Nil(t, b.DataAt(0))
			_, err := b.ProcessedTransaction(0)
			require.Error(t, err)
		})
	})

	t.Run("nil Metadata does not panic", func(t *testing.T) {
		t.Parallel()
		mockTM := &fdrivermock.TransactionManager{}
		env := &cb.Envelope{Payload: []byte("payload1")}
		rawEnv, _ := proto.Marshal(env)

		block := &cb.Block{
			Data: &cb.BlockData{
				Data: [][]byte{rawEnv},
			},
		}
		b := &Block{Block: block, TransactionManager: mockTM}

		require.NotPanics(t, func() {
			require.Equal(t, rawEnv, b.DataAt(0))
			_, err := b.ProcessedTransaction(0)
			require.Error(t, err)
		})
	})

	t.Run("DataAt out of range returns nil instead of panicking", func(t *testing.T) {
		t.Parallel()
		b, _, _ := setup()

		require.NotPanics(t, func() {
			require.Nil(t, b.DataAt(-1))
			require.Nil(t, b.DataAt(5))
		})
	})
}

// PickPeer returns nil when no peer is configured for queries. The nil used to
// be handed to WithEndorsersByConnConfig, where it survives the
// len(EndorsersByConnConfig) != 0 guard - one nil passed to a variadic is a
// slice of length one - and is dereferenced at chaincode/invoke.go:283. Every
// query entry point must report the misconfiguration instead.
func TestQueryChaincode_noPeerConfiguredForQuery(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		call func(l *Ledger) error
	}{
		{"GetLedgerInfo", func(l *Ledger) error { _, err := l.GetLedgerInfo(t.Context()); return err }},
		{"GetTransactionByID", func(l *Ledger) error { _, err := l.GetTransactionByID(t.Context(), "tx1"); return err }},
		{"GetBlockNumberByTxID", func(l *Ledger) error { _, err := l.GetBlockNumberByTxID(t.Context(), "tx1"); return err }},
		{"GetBlockByNumber", func(l *Ledger) error { _, err := l.GetBlockByNumber(t.Context(), 1); return err }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			l, mockCM, mockLM, mockCS, _ := setupTestLedger(t)

			// A real invocation dereferences each config; the mock would not, so
			// assert on the error rather than merely on the absence of a panic.
			mockInvocation := &fdrivermock.ChaincodeInvocation{}
			mockInvocation.WithSignerIdentityReturns(mockInvocation)
			mockInvocation.WithEndorsersByConnConfigReturns(mockInvocation)
			mockInvocation.QueryReturns([]byte("unused"), nil)

			mockCC := &fdrivermock.Chaincode{}
			mockCC.NewInvocationReturns(mockInvocation)
			mockCM.ChaincodeReturns(mockCC)
			mockLM.DefaultIdentityReturns(view.Identity("alice"))
			mockCS.PickPeerReturns(nil)

			err := tc.call(l)
			require.ErrorContains(t, err, "no peer configured for query")
			require.Equal(t, 0, mockInvocation.QueryCallCount(),
				"must fail before invoking the chaincode")
		})
	}
}

// TestLedger_cancelledContext checks that every read runs its query under the
// caller's context, so a cancelled context stops the read.
func TestLedger_cancelledContext(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		call func(ctx context.Context, l *Ledger) error
	}{
		{"GetLedgerInfo", func(ctx context.Context, l *Ledger) error { _, err := l.GetLedgerInfo(ctx); return err }},
		{"GetTransactionByID", func(ctx context.Context, l *Ledger) error { _, err := l.GetTransactionByID(ctx, "tx1"); return err }},
		{"GetBlockNumberByTxID", func(ctx context.Context, l *Ledger) error { _, err := l.GetBlockNumberByTxID(ctx, "tx1"); return err }},
		{"GetBlockByNumber", func(ctx context.Context, l *Ledger) error { _, err := l.GetBlockByNumber(ctx, 1); return err }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			l, mockCM, mockLM, mockCS, _ := setupTestLedger(t)

			// The invocation fails as a real one does when its context has ended: with the
			// gRPC status of the peer call.
			mockInvocation := &fdrivermock.ChaincodeInvocation{}
			mockInvocation.QueryCalls(func(ctx context.Context) ([]byte, error) {
				return nil, status.FromContextError(ctx.Err()).Err()
			})
			mockInvocation.WithSignerIdentityReturns(mockInvocation)
			mockInvocation.WithEndorsersByConnConfigReturns(mockInvocation)

			mockCC := &fdrivermock.Chaincode{}
			mockCC.NewInvocationReturns(mockInvocation)
			mockCM.ChaincodeReturns(mockCC)
			mockLM.DefaultIdentityReturns(view.Identity("alice"))
			mockCS.PickPeerReturns(&grpcconn.ConnectionConfig{Address: "peer0:7051"})

			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			require.Equal(t, codes.Canceled, status.Code(tc.call(ctx, l)))
		})
	}
}
