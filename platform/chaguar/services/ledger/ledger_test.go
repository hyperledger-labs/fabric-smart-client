/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package ledger_test

import (
	"context"
	"errors"
	"testing"

	"github.com/Chaguar/common/api/committerpb"
	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"

	finalitymock "github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/finality/mock"
	cmock "github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/mock"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/protoutil"
	"github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/services/ledger"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

// newLedger returns a ledger that makes every call on client.
func newLedger(client committerpb.SidecarServiceClient, queryService *cmock.QueryService) driver.Ledger {
	return ledger.NewWithClientFactory(func(*grpc.ClientConn) (committerpb.SidecarServiceClient, *grpc.ClientConn, error) {
		return client, nil, nil
	}, queryService)
}

func TestLedger_GetLedgerInfo(t *testing.T) {
	t.Parallel()
	fakeBlockClient := &finalitymock.SidecarServiceClient{}
	fakeQueryService := &cmock.QueryService{}
	l := newLedger(fakeBlockClient, fakeQueryService)

	expectedInfo := &cb.BlockchainInfo{
		Height:            10,
		CurrentBlockHash:  []byte("current"),
		PreviousBlockHash: []byte("previous"),
	}
	fakeBlockClient.GetBlockchainInfoReturns(expectedInfo, nil)

	info, err := l.GetLedgerInfo(t.Context())
	require.NoError(t, err)
	require.Equal(t, expectedInfo.Height, info.Height)
	require.Equal(t, expectedInfo.CurrentBlockHash, info.CurrentBlockHash)
	require.Equal(t, expectedInfo.PreviousBlockHash, info.PreviousBlockHash)

	require.Equal(t, 1, fakeBlockClient.GetBlockchainInfoCallCount())
	argCtx, _, _ := fakeBlockClient.GetBlockchainInfoArgsForCall(0)
	require.Equal(t, t.Context(), argCtx)
}

// ctxKey marks the context a test passes to a read.
type ctxKey struct{}

func TestLedger_GetTransactionByID(t *testing.T) {
	t.Parallel()
	fakeBlockClient := &finalitymock.SidecarServiceClient{}
	fakeQueryService := &cmock.QueryService{}
	l := newLedger(fakeBlockClient, fakeQueryService)

	txID := "test-tx"

	// Create a valid envelope for HeaderType_MESSAGE
	chdr := &cb.ChannelHeader{
		Type: int32(cb.HeaderType_MESSAGE),
		TxId: txID,
	}
	chdrRaw, err := protoutil.Marshal(chdr)
	require.NoError(t, err)

	payload := &cb.Payload{
		Header: &cb.Header{
			ChannelHeader: chdrRaw,
		},
		Data: []byte("rwset-data"),
	}
	payloadRaw, err := protoutil.Marshal(payload)
	require.NoError(t, err)

	expectedEnv := &cb.Envelope{Payload: payloadRaw}
	fakeBlockClient.GetTxByIDReturns(expectedEnv, nil)

	expectedStatus := int32(committerpb.Status_COMMITTED)
	fakeQueryService.GetTransactionStatusReturns(expectedStatus, nil)

	ctx := context.WithValue(t.Context(), ctxKey{}, "caller")
	pt, err := l.GetTransactionByID(ctx, txID)
	require.NoError(t, err)
	require.Equal(t, txID, pt.TxID())
	require.Equal(t, expectedStatus, pt.ValidationCode())
	require.True(t, pt.IsValid())
	require.Equal(t, []byte("rwset-data"), pt.Results())

	// Both calls run under the caller's context.
	require.Equal(t, 1, fakeBlockClient.GetTxByIDCallCount())
	argCtx, argTxID, _ := fakeBlockClient.GetTxByIDArgsForCall(0)
	require.Equal(t, txID, argTxID.TxId)
	require.Equal(t, ctx, argCtx)

	require.Equal(t, 1, fakeQueryService.GetTransactionStatusCallCount())
	argCtx, argStatusQueryTxID := fakeQueryService.GetTransactionStatusArgsForCall(0)
	require.Equal(t, txID, argStatusQueryTxID)
	require.Equal(t, ctx, argCtx)
}

// TestLedger_GetTransactionByID_NilPayloadHeaderDoesNotPanic covers a payload with no
// Header field: unpackResults must unmarshal the channel header via the nil-safe
// GetHeader() accessor instead of dereferencing a nil Header. A nil ChannelHeader decodes
// to the zero-value HeaderType (HeaderType_MESSAGE), so this is accepted rather than
// rejected.
func TestLedger_GetTransactionByID_NilPayloadHeaderDoesNotPanic(t *testing.T) {
	t.Parallel()
	fakeBlockClient := &finalitymock.SidecarServiceClient{}
	fakeQueryService := &cmock.QueryService{}
	l := newLedger(fakeBlockClient, fakeQueryService)

	txID := "test-tx"

	payload := &cb.Payload{Data: []byte("rwset-data")}
	payloadRaw, err := protoutil.Marshal(payload)
	require.NoError(t, err)

	expectedEnv := &cb.Envelope{Payload: payloadRaw}
	fakeBlockClient.GetTxByIDReturns(expectedEnv, nil)
	fakeQueryService.GetTransactionStatusReturns(int32(committerpb.Status_COMMITTED), nil)

	var pt driver.ProcessedTransaction
	require.NotPanics(t, func() {
		pt, err = l.GetTransactionByID(t.Context(), txID)
	})
	require.NoError(t, err)
	require.Equal(t, []byte("rwset-data"), pt.Results())
}

func TestLedger_GetBlockNumberByTxID(t *testing.T) {
	t.Parallel()
	fakeBlockClient := &finalitymock.SidecarServiceClient{}
	fakeQueryService := &cmock.QueryService{}
	l := newLedger(fakeBlockClient, fakeQueryService)

	txID := "test-tx"
	expectedBlock := &cb.Block{
		Header: &cb.BlockHeader{Number: 5},
	}
	fakeBlockClient.GetBlockByTxIDReturns(expectedBlock, nil)

	blockNum, err := l.GetBlockNumberByTxID(t.Context(), txID)
	require.NoError(t, err)
	require.Equal(t, uint64(5), blockNum)

	require.Equal(t, 1, fakeBlockClient.GetBlockByTxIDCallCount())
}

func TestLedger_GetBlockByNumber(t *testing.T) {
	t.Parallel()
	fakeBlockClient := &finalitymock.SidecarServiceClient{}
	fakeQueryService := &cmock.QueryService{}
	l := newLedger(fakeBlockClient, fakeQueryService)

	blockNum := uint64(5)
	expectedBlock := &cb.Block{
		Header: &cb.BlockHeader{Number: blockNum},
	}
	fakeBlockClient.GetBlockByNumberReturns(expectedBlock, nil)

	block, err := l.GetBlockByNumber(t.Context(), blockNum)
	require.NoError(t, err)
	require.NotNil(t, block)

	b, ok := block.(*ledger.Block)
	require.True(t, ok)
	require.Equal(t, blockNum, b.Header.Number)

	require.Equal(t, 1, fakeBlockClient.GetBlockByNumberCallCount())
}

func TestProcessedTransaction_IsValid(t *testing.T) {
	t.Parallel()
	pt := ledger.NewProcessedTransaction("", nil, int32(committerpb.Status_COMMITTED), nil)
	require.True(t, pt.IsValid())

	pt = ledger.NewProcessedTransaction("", nil, int32(committerpb.Status_ABORTED_SIGNATURE_INVALID), nil)
	require.False(t, pt.IsValid())
}

func TestProcessedTransaction_Envelope(t *testing.T) {
	t.Parallel()
	env := []byte("test-payload")
	pt := ledger.NewProcessedTransaction("", nil, int32(committerpb.Status_COMMITTED), env)
	require.Equal(t, env, pt.Envelope())
}

func TestProcessedTransaction_Results(t *testing.T) {
	t.Parallel()
	results := []byte("rwset-data")
	pt := ledger.NewProcessedTransaction("", results, int32(committerpb.Status_COMMITTED), nil)
	require.Equal(t, results, pt.Results())
}

func TestLedger_GetLedgerInfo_Error(t *testing.T) {
	t.Parallel()
	fakeBlockClient := &finalitymock.SidecarServiceClient{}
	fakeQueryService := &cmock.QueryService{}
	l := newLedger(fakeBlockClient, fakeQueryService)

	expectedErr := errors.New("blockchain info error")
	fakeBlockClient.GetBlockchainInfoReturns(nil, expectedErr)

	info, err := l.GetLedgerInfo(t.Context())
	require.Error(t, err)
	require.Nil(t, info)
	require.ErrorContains(t, err, "failed to get blockchain info")
}

// TestLedger_GetTransactionByID_ClassifiesGetTxByIDErrors checks that only a committer
// answering NotFound yields driver.ErrTxNotFound; an outage keeps its gRPC code.
func TestLedger_GetTransactionByID_ClassifiesGetTxByIDErrors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		err      error // returned by GetTxByID on both committers
		noClient bool  // the client factory fails instead
		notFound bool
		code     codes.Code // checked when set
		contains string
	}{
		{name: "not found", err: status.Error(codes.NotFound, "not found in index"), notFound: true, contains: "code = NotFound"},
		{name: "unavailable after failover", err: status.Error(codes.Unavailable, "connection refused"), code: codes.Unavailable},
		{name: "deadline exceeded", err: status.Error(codes.DeadlineExceeded, "deadline"), code: codes.DeadlineExceeded},
		{name: "internal", err: status.Error(codes.Internal, "block store"), code: codes.Internal},
		{name: "plain error", err: errors.New("boom"), contains: "boom"},
		{name: "no committer reachable", noClient: true, contains: "no committer reachable"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := &committers{a: &finalitymock.SidecarServiceClient{}, b: &finalitymock.SidecarServiceClient{}, connA: &grpc.ClientConn{}, connB: &grpc.ClientConn{}}
			c.a.GetTxByIDReturns(nil, tt.err)
			c.b.GetTxByIDReturns(nil, tt.err)
			newClient := c.newClient
			if tt.noClient {
				newClient = func(*grpc.ClientConn) (committerpb.SidecarServiceClient, *grpc.ClientConn, error) {
					return nil, nil, errors.New("no committer reachable")
				}
			}
			l := ledger.NewWithClientFactory(newClient, &cmock.QueryService{})

			pt, err := l.GetTransactionByID(t.Context(), "tx")
			require.Error(t, err)
			require.Nil(t, pt)
			require.ErrorContains(t, err, "failed to get tx for txID [tx]")
			if tt.contains != "" {
				require.ErrorContains(t, err, tt.contains)
			}
			require.Equal(t, tt.notFound, errors.Is(err, driver.ErrTxNotFound))
			if tt.code != codes.OK {
				require.Equal(t, tt.code, status.Code(err))
			}
		})
	}
}

func TestLedger_GetTransactionByID_GetTransactionStatusError(t *testing.T) {
	t.Parallel()
	fakeBlockClient := &finalitymock.SidecarServiceClient{}
	fakeQueryService := &cmock.QueryService{}
	l := newLedger(fakeBlockClient, fakeQueryService)

	txID := "test-tx"

	// Create a valid envelope
	chdr := &cb.ChannelHeader{
		Type: int32(cb.HeaderType_MESSAGE),
		TxId: txID,
	}
	chdrRaw, err := protoutil.Marshal(chdr)
	require.NoError(t, err)

	payload := &cb.Payload{
		Header: &cb.Header{
			ChannelHeader: chdrRaw,
		},
		Data: []byte("rwset-data"),
	}
	payloadRaw, err := protoutil.Marshal(payload)
	require.NoError(t, err)

	expectedEnv := &cb.Envelope{Payload: payloadRaw}
	fakeBlockClient.GetTxByIDReturns(expectedEnv, nil)

	expectedErr := errors.New("status query error")
	fakeQueryService.GetTransactionStatusReturns(0, expectedErr)

	pt, err := l.GetTransactionByID(t.Context(), txID)
	require.Error(t, err)
	require.Nil(t, pt)
	require.ErrorContains(t, err, "failed to get transaction status")
}

func TestLedger_GetTransactionByID_NoStatusReturned(t *testing.T) {
	t.Parallel()
	fakeBlockClient := &finalitymock.SidecarServiceClient{}
	fakeQueryService := &cmock.QueryService{}
	l := newLedger(fakeBlockClient, fakeQueryService)

	txID := "test-tx"

	// Create a valid envelope
	chdr := &cb.ChannelHeader{
		Type: int32(cb.HeaderType_MESSAGE),
		TxId: txID,
	}
	chdrRaw, err := protoutil.Marshal(chdr)
	require.NoError(t, err)

	payload := &cb.Payload{
		Header: &cb.Header{
			ChannelHeader: chdrRaw,
		},
		Data: []byte("rwset-data"),
	}
	payloadRaw, err := protoutil.Marshal(payload)
	require.NoError(t, err)

	expectedEnv := &cb.Envelope{Payload: payloadRaw}
	fakeBlockClient.GetTxByIDReturns(expectedEnv, nil)

	// Return error to simulate no status returned
	fakeQueryService.GetTransactionStatusReturns(0, errors.New("no status returned for txID"))

	pt, err := l.GetTransactionByID(t.Context(), txID)
	require.Error(t, err)
	require.Nil(t, pt)
	require.ErrorContains(t, err, "no status returned for txID")
}

func TestLedger_GetTransactionByID_InvalidPayload(t *testing.T) {
	t.Parallel()
	fakeBlockClient := &finalitymock.SidecarServiceClient{}
	fakeQueryService := &cmock.QueryService{}
	l := newLedger(fakeBlockClient, fakeQueryService)

	txID := "test-tx"

	// Create an envelope with invalid payload
	expectedEnv := &cb.Envelope{Payload: []byte("invalid-payload")}
	fakeBlockClient.GetTxByIDReturns(expectedEnv, nil)

	fakeQueryService.GetTransactionStatusReturns(int32(committerpb.Status_COMMITTED), nil)

	pt, err := l.GetTransactionByID(t.Context(), txID)
	require.Error(t, err)
	require.Nil(t, pt)
	require.ErrorContains(t, err, "failed to unpack results")
}

func TestLedger_GetTransactionByID_InvalidHeaderType(t *testing.T) {
	t.Parallel()
	fakeBlockClient := &finalitymock.SidecarServiceClient{}
	fakeQueryService := &cmock.QueryService{}
	l := newLedger(fakeBlockClient, fakeQueryService)

	txID := "test-tx"

	// Create envelope with wrong header type
	chdr := &cb.ChannelHeader{
		Type: int32(cb.HeaderType_CONFIG),
		TxId: txID,
	}
	chdrRaw, err := protoutil.Marshal(chdr)
	require.NoError(t, err)

	payload := &cb.Payload{
		Header: &cb.Header{
			ChannelHeader: chdrRaw,
		},
		Data: []byte("rwset-data"),
	}
	payloadRaw, err := protoutil.Marshal(payload)
	require.NoError(t, err)

	expectedEnv := &cb.Envelope{Payload: payloadRaw}
	fakeBlockClient.GetTxByIDReturns(expectedEnv, nil)

	fakeQueryService.GetTransactionStatusReturns(int32(committerpb.Status_COMMITTED), nil)

	pt, err := l.GetTransactionByID(t.Context(), txID)
	require.Error(t, err)
	require.Nil(t, pt)
	require.ErrorContains(t, err, "only HeaderType_MESSAGE Transactions are supported")
}

func TestLedger_GetBlockNumberByTxID_Error(t *testing.T) {
	t.Parallel()
	fakeBlockClient := &finalitymock.SidecarServiceClient{}
	fakeQueryService := &cmock.QueryService{}
	l := newLedger(fakeBlockClient, fakeQueryService)

	txID := "test-tx"
	expectedErr := errors.New("block not found")
	fakeBlockClient.GetBlockByTxIDReturns(nil, expectedErr)

	blockNum, err := l.GetBlockNumberByTxID(t.Context(), txID)
	require.Error(t, err)
	require.Equal(t, uint64(0), blockNum)
	require.ErrorContains(t, err, "failed to get block for txID")
}

func TestLedger_GetBlockByNumber_Error(t *testing.T) {
	t.Parallel()
	fakeBlockClient := &finalitymock.SidecarServiceClient{}
	fakeQueryService := &cmock.QueryService{}
	l := newLedger(fakeBlockClient, fakeQueryService)

	blockNum := uint64(5)
	expectedErr := errors.New("block not found")
	fakeBlockClient.GetBlockByNumberReturns(nil, expectedErr)

	block, err := l.GetBlockByNumber(t.Context(), blockNum)
	require.Error(t, err)
	require.Nil(t, block)
	require.ErrorContains(t, err, "failed to get block by number")
}

func TestBlock_DataAt(t *testing.T) {
	t.Parallel()
	data := [][]byte{
		[]byte("tx1"),
		[]byte("tx2"),
		[]byte("tx3"),
	}
	block := &ledger.Block{
		Block: &cb.Block{
			Data: &cb.BlockData{
				Data: data,
			},
		},
	}

	assert.Equal(t, data[0], block.DataAt(0))
	assert.Equal(t, data[1], block.DataAt(1))
	assert.Equal(t, data[2], block.DataAt(2))
}

func TestBlock_ProcessedTransaction(t *testing.T) {
	t.Parallel()
	txID := "test-tx-id"

	// Create a valid transaction envelope
	chdr := &cb.ChannelHeader{
		Type: int32(cb.HeaderType_MESSAGE),
		TxId: txID,
	}
	chdrRaw, err := protoutil.Marshal(chdr)
	require.NoError(t, err)

	payload := &cb.Payload{
		Header: &cb.Header{
			ChannelHeader: chdrRaw,
		},
		Data: []byte("rwset-data"),
	}
	payloadRaw, err := protoutil.Marshal(payload)
	require.NoError(t, err)

	env := &cb.Envelope{Payload: payloadRaw}
	envRaw, err := protoutil.Marshal(env)
	require.NoError(t, err)

	// Create block with transaction
	validationCode := byte(committerpb.Status_COMMITTED)
	block := &ledger.Block{
		Block: &cb.Block{
			Data: &cb.BlockData{
				Data: [][]byte{envRaw},
			},
			Metadata: &cb.BlockMetadata{
				Metadata: [][]byte{
					nil,
					nil,
					{validationCode},
				},
			},
		},
	}

	pt, err := block.ProcessedTransaction(0)
	require.NoError(t, err)
	require.NotNil(t, pt)
	assert.Equal(t, txID, pt.TxID())
	assert.Equal(t, []byte("rwset-data"), pt.Results())
	assert.Equal(t, int32(validationCode), pt.ValidationCode())
	assert.True(t, pt.IsValid())
}

func TestBlock_ProcessedTransaction_UnmarshalError(t *testing.T) {
	t.Parallel()
	block := &ledger.Block{
		Block: &cb.Block{
			Data: &cb.BlockData{
				Data: [][]byte{[]byte("invalid-tx-data")},
			},
		},
	}

	pt, err := block.ProcessedTransaction(0)
	require.Error(t, err)
	require.Nil(t, pt)
	require.ErrorContains(t, err, "failed to unmarshal tx at index")
}

func TestBlock_ProcessedTransaction_InvalidPayload(t *testing.T) {
	t.Parallel()
	// Create an envelope with invalid payload that will fail unpackResults
	env := &cb.Envelope{Payload: []byte("invalid-payload")}
	envRaw, err := protoutil.Marshal(env)
	require.NoError(t, err)

	block := &ledger.Block{
		Block: &cb.Block{
			Data: &cb.BlockData{
				Data: [][]byte{envRaw},
			},
			Metadata: &cb.BlockMetadata{
				Metadata: [][]byte{
					nil,
					nil,
					{byte(committerpb.Status_COMMITTED)},
				},
			},
		},
	}

	pt, err := block.ProcessedTransaction(0)
	require.Error(t, err)
	require.Nil(t, pt)
	require.ErrorContains(t, err, "failed to unmarshal tx at index [0]")
}

func TestProcessedTransaction_TxID(t *testing.T) {
	t.Parallel()
	txID := "test-tx-id"
	pt := ledger.NewProcessedTransaction(txID, nil, 0, nil)
	assert.Equal(t, txID, pt.TxID())
}

func TestProcessedTransaction_ValidationCode(t *testing.T) {
	t.Parallel()
	code := int32(committerpb.Status_COMMITTED)
	pt := ledger.NewProcessedTransaction("", nil, code, nil)
	assert.Equal(t, code, pt.ValidationCode())
}

// committers is a client factory over two committers, a and b, with the connections connA
// and connB, that records each skip it is asked with and picks b only when connA is skipped,
// as config.ClientProvider does. The connections only identify the committers.
type committers struct {
	a, b         *finalitymock.SidecarServiceClient
	connA, connB *grpc.ClientConn
	skips        []*grpc.ClientConn
}

func (c *committers) newClient(skip *grpc.ClientConn) (committerpb.SidecarServiceClient, *grpc.ClientConn, error) {
	c.skips = append(c.skips, skip)
	if skip == c.connA {
		return c.b, c.connB, nil
	}
	return c.a, c.connA, nil
}

func TestLedger_FailsOverWhenCommitterUnavailable(t *testing.T) {
	t.Parallel()
	c := &committers{a: &finalitymock.SidecarServiceClient{}, b: &finalitymock.SidecarServiceClient{}, connA: &grpc.ClientConn{}, connB: &grpc.ClientConn{}}
	c.a.GetBlockByTxIDReturns(nil, status.Error(codes.Unavailable, "connection refused"))
	c.b.GetBlockByTxIDReturns(&cb.Block{Header: &cb.BlockHeader{Number: 7}}, nil)
	l := ledger.NewWithClientFactory(c.newClient, &cmock.QueryService{})

	blockNum, err := l.GetBlockNumberByTxID(t.Context(), "tx")
	require.NoError(t, err)
	require.Equal(t, uint64(7), blockNum, "answered by the second committer")
	require.Equal(t, []*grpc.ClientConn{nil, c.connA}, c.skips, "the retry skips the committer that was unavailable")
	require.Equal(t, 1, c.a.GetBlockByTxIDCallCount())
	require.Equal(t, 1, c.b.GetBlockByTxIDCallCount())
}

func TestLedger_DoesNotRetryOtherErrors(t *testing.T) {
	t.Parallel()
	c := &committers{a: &finalitymock.SidecarServiceClient{}, b: &finalitymock.SidecarServiceClient{}, connA: &grpc.ClientConn{}, connB: &grpc.ClientConn{}}
	c.a.GetBlockByNumberReturns(nil, status.Error(codes.NotFound, "no such block"))
	l := ledger.NewWithClientFactory(c.newClient, &cmock.QueryService{})

	_, err := l.GetBlockByNumber(t.Context(), 3)
	require.Error(t, err)
	require.Equal(t, codes.NotFound, status.Code(errors.Unwrap(err)))
	require.Equal(t, []*grpc.ClientConn{nil}, c.skips, "a committer that answered is not skipped")
	require.Zero(t, c.b.GetBlockByNumberCallCount())
}

func TestLedger_GivesUpWhenEveryCommitterIsUnavailable(t *testing.T) {
	t.Parallel()
	c := &committers{a: &finalitymock.SidecarServiceClient{}, b: &finalitymock.SidecarServiceClient{}, connA: &grpc.ClientConn{}, connB: &grpc.ClientConn{}}
	for _, m := range []*finalitymock.SidecarServiceClient{c.a, c.b} {
		m.GetBlockchainInfoReturns(nil, status.Error(codes.Unavailable, "connection refused"))
	}
	l := ledger.NewWithClientFactory(c.newClient, &cmock.QueryService{})

	_, err := l.GetLedgerInfo(t.Context())
	require.Error(t, err)
	require.Equal(t, []*grpc.ClientConn{nil, c.connA}, c.skips, "one retry, then the error")
}

// TestLedger_CancelledContext checks that every read makes its committer calls
// under the caller's context, so a cancelled context stops the read.
func TestLedger_CancelledContext(t *testing.T) {
	t.Parallel()
	// The fake fails as a gRPC client does when the context of a call has ended:
	// with a status error, not the context's error.
	sc := &finalitymock.SidecarServiceClient{}
	sc.GetBlockchainInfoCalls(func(ctx context.Context, _ *emptypb.Empty, _ ...grpc.CallOption) (*cb.BlockchainInfo, error) {
		return nil, status.FromContextError(ctx.Err()).Err()
	})
	sc.GetTxByIDCalls(func(ctx context.Context, _ *committerpb.TxID, _ ...grpc.CallOption) (*cb.Envelope, error) {
		return nil, status.FromContextError(ctx.Err()).Err()
	})
	sc.GetBlockByTxIDCalls(func(ctx context.Context, _ *committerpb.TxID, _ ...grpc.CallOption) (*cb.Block, error) {
		return nil, status.FromContextError(ctx.Err()).Err()
	})
	sc.GetBlockByNumberCalls(func(ctx context.Context, _ *committerpb.BlockNumber, _ ...grpc.CallOption) (*cb.Block, error) {
		return nil, status.FromContextError(ctx.Err()).Err()
	})
	l := newLedger(sc, &cmock.QueryService{})

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := l.GetLedgerInfo(ctx)
	require.Equal(t, codes.Canceled, status.Code(err))
	_, err = l.GetTransactionByID(ctx, "tx")
	require.Equal(t, codes.Canceled, status.Code(err))
	_, err = l.GetBlockNumberByTxID(ctx, "tx")
	require.Equal(t, codes.Canceled, status.Code(err))
	_, err = l.GetBlockByNumber(ctx, 1)
	require.Equal(t, codes.Canceled, status.Code(err))
}
