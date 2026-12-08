/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package delivery

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	ab "github.com/hyperledger/fabric-protos-go-apiv2/orderer"
	pb "github.com/hyperledger/fabric-protos-go-apiv2/peer"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpc"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/connstate"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/connstate/connstatetest"
)

// mockVault implements Vault for testing
type mockVault struct {
	lastTxID  string
	lastBlock uint64
	txIDErr   error
	blockErr  error
}

func (m *mockVault) GetLastTxID(_ context.Context) (string, error) {
	return m.lastTxID, m.txIDErr
}

func (m *mockVault) GetLastBlock(_ context.Context) (uint64, error) {
	return m.lastBlock, m.blockErr
}

// mockLedger implements driver.Ledger for testing
type mockLedger struct {
	blockNumber uint64
	blockErr    error
}

func (*mockLedger) GetLedgerInfo(context.Context) (*driver.LedgerInfo, error) { return nil, nil }
func (*mockLedger) GetTransactionByID(context.Context, string) (driver.ProcessedTransaction, error) {
	return nil, nil
}

func (m *mockLedger) GetBlockNumberByTxID(context.Context, string) (uint64, error) {
	return m.blockNumber, m.blockErr
}

func (*mockLedger) GetBlockByNumber(context.Context, uint64) (driver.Block, error) { return nil, nil }

// --- Tests for random.go ---

func TestGetRandomBytes(t *testing.T) {
	t.Parallel()
	t.Run("returns correct length", func(t *testing.T) {
		t.Parallel()
		b, err := GetRandomBytes(32)
		require.NoError(t, err)
		require.Len(t, b, 32)
	})

	t.Run("returns different values each call", func(t *testing.T) {
		t.Parallel()
		b1, err := GetRandomBytes(16)
		require.NoError(t, err)
		b2, err := GetRandomBytes(16)
		require.NoError(t, err)
		require.NotEqual(t, b1, b2)
	})

	t.Run("zero length returns empty slice", func(t *testing.T) {
		t.Parallel()
		b, err := GetRandomBytes(0)
		require.NoError(t, err)
		require.Empty(t, b)
	})
}

func TestGetRandomNonce(t *testing.T) {
	t.Parallel()
	nonce, err := GetRandomNonce()
	require.NoError(t, err)
	require.Len(t, nonce, NonceSize)
}

// --- Tests for SeekPosition ---

func TestSeekPosition(t *testing.T) {
	t.Parallel()
	t.Run("returns specified seek position", func(t *testing.T) {
		t.Parallel()
		pos := SeekPosition(42)
		require.NotNil(t, pos)
		specified, ok := pos.Type.(*ab.SeekPosition_Specified)
		require.True(t, ok)
		require.Equal(t, uint64(42), specified.Specified.Number)
	})

	t.Run("block zero returns seek position 0", func(t *testing.T) {
		t.Parallel()
		pos := SeekPosition(0)
		require.NotNil(t, pos)
		specified, ok := pos.Type.(*ab.SeekPosition_Specified)
		require.True(t, ok)
		require.Equal(t, uint64(0), specified.Specified.Number)
	})
}

func TestStartGenesis(t *testing.T) {
	t.Parallel()
	require.NotNil(t, StartGenesis)
	_, ok := StartGenesis.Type.(*ab.SeekPosition_Oldest)
	require.True(t, ok)
}

// --- Tests for New constructor ---

func TestNew_NilChannelConfig(t *testing.T) {
	t.Parallel()
	_, err := New(
		"test-network",
		nil, // nil channelConfig should error
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		1,
		nil,
		nil,
	)
	require.Error(t, err)
}

// --- Tests for GetStartPosition ---

func TestGetStartPosition(t *testing.T) {
	t.Parallel()

	t.Run("returns last block received if set", func(t *testing.T) {
		t.Parallel()
		d := &Delivery{
			lastBlockReceived: 10,
			vault:             &mockVault{},
		}
		pos := d.GetStartPosition(t.Context())
		specified, ok := pos.Type.(*ab.SeekPosition_Specified)
		require.True(t, ok)
		require.Equal(t, uint64(10), specified.Specified.Number)
	})

	t.Run("returns vault last block if lastBlockReceived is 0", func(t *testing.T) {
		t.Parallel()
		d := &Delivery{
			lastBlockReceived: 0,
			vault:             &mockVault{lastBlock: 5},
			Ledger:            &mockLedger{},
		}
		pos := d.GetStartPosition(t.Context())
		specified, ok := pos.Type.(*ab.SeekPosition_Specified)
		require.True(t, ok)
		require.Equal(t, uint64(5), specified.Specified.Number)
	})

	t.Run("returns genesis if vault errors on both block and txID", func(t *testing.T) {
		t.Parallel()
		d := &Delivery{
			lastBlockReceived: 0,
			vault: &mockVault{
				blockErr: errors.New("block error"),
				txIDErr:  errors.New("txID error"),
			},
			Ledger: &mockLedger{},
		}
		pos := d.GetStartPosition(t.Context())
		_, ok := pos.Type.(*ab.SeekPosition_Oldest)
		require.True(t, ok)
	})

	t.Run("returns genesis if txID is empty", func(t *testing.T) {
		t.Parallel()
		d := &Delivery{
			lastBlockReceived: 0,
			vault: &mockVault{
				blockErr: errors.New("block error"),
				lastTxID: "",
			},
			Ledger: &mockLedger{},
		}
		pos := d.GetStartPosition(t.Context())
		_, ok := pos.Type.(*ab.SeekPosition_Oldest)
		require.True(t, ok)
	})

	t.Run("returns block number from ledger for valid txID", func(t *testing.T) {
		t.Parallel()
		d := &Delivery{
			lastBlockReceived: 0,
			vault: &mockVault{
				blockErr: errors.New("block error"),
				lastTxID: "valid-tx-id",
			},
			Ledger: &mockLedger{blockNumber: 7},
		}
		pos := d.GetStartPosition(t.Context())
		specified, ok := pos.Type.(*ab.SeekPosition_Specified)
		require.True(t, ok)
		require.Equal(t, uint64(7), specified.Specified.Number)
	})

	t.Run("returns genesis if ledger fails to get block by txID", func(t *testing.T) {
		t.Parallel()
		d := &Delivery{
			lastBlockReceived: 0,
			vault: &mockVault{
				blockErr: errors.New("block error"),
				lastTxID: "valid-tx-id",
			},
			Ledger: &mockLedger{blockErr: errors.New("ledger error")},
		}
		pos := d.GetStartPosition(t.Context())
		_, ok := pos.Type.(*ab.SeekPosition_Oldest)
		require.True(t, ok)
	})
}

// --- Tests for processedTransaction ---

func TestProcessedTransaction(t *testing.T) {
	t.Parallel()
	pt := &processedTransaction{
		txID:    "tx-abc",
		results: []byte("results"),
		vc:      0, // TxValidationCode_VALID = 0
		env:     []byte("envelope"),
	}

	t.Run("TxID returns correct ID", func(t *testing.T) {
		t.Parallel()
		require.Equal(t, "tx-abc", pt.TxID())
	})

	t.Run("Results returns correct results", func(t *testing.T) {
		t.Parallel()
		require.Equal(t, []byte("results"), pt.Results())
	})

	t.Run("IsValid returns true for valid tx", func(t *testing.T) {
		t.Parallel()
		require.True(t, pt.IsValid())
	})

	t.Run("IsValid returns false for invalid tx", func(t *testing.T) {
		t.Parallel()
		invalid := &processedTransaction{vc: 1}
		require.False(t, invalid.IsValid())
	})

	t.Run("Envelope returns correct envelope", func(t *testing.T) {
		t.Parallel()
		require.Equal(t, []byte("envelope"), pt.Envelope())
	})

	t.Run("ValidationCode returns correct code", func(t *testing.T) {
		t.Parallel()
		require.Equal(t, int32(0), pt.ValidationCode())
	})
}

// --- Tests for handleBlockResponse ---
//
// Regression coverage for a bug where runReceiver's nil-block guard detected
// a malformed *pb.DeliverResponse_Block (e.g. Block.Header == nil, which a
// misbehaving or malicious peer can send over the Deliver gRPC stream) and
// reset connection state, but fell through unconditionally into
// r.Block.Header.Number afterwards, nil-pointer-panicking. Since runReceiver
// runs in a bare goroutine with no panic recovery anywhere in the call
// chain, this crashed the whole process (DoS). The fix, and what this test
// exercises directly, is that a malformed block must be rejected (returning
// false) without touching any of its nil fields.
func TestHandleBlockResponse(t *testing.T) {
	t.Parallel()

	newSpan := func(t *testing.T) trace.Span {
		t.Helper()
		_, span := noop.NewTracerProvider().Tracer("test").Start(t.Context(), "span") //nolint:spancheck // handleBlockResponse's callers own ending the span (see delivery.go); this is a noop span used only as a test fixture.
		return span                                                                   //nolint:spancheck // same as above
	}

	t.Run("nil block is rejected, not dereferenced", func(t *testing.T) {
		t.Parallel()
		d := &Delivery{client: &mockPeerClient{}}
		ch := make(chan blockResponse, 1)
		ok := d.handleBlockResponse(t.Context(), newSpan(t), &pb.DeliverResponse_Block{Block: nil}, ch)
		require.False(t, ok)
		require.Empty(t, ch)
	})

	t.Run("block with nil header is rejected, not dereferenced", func(t *testing.T) {
		t.Parallel()
		d := &Delivery{client: &mockPeerClient{}}
		ch := make(chan blockResponse, 1)
		malformed := &cb.Block{
			Data:     &cb.BlockData{},
			Header:   nil,
			Metadata: &cb.BlockMetadata{},
		}
		ok := d.handleBlockResponse(t.Context(), newSpan(t), &pb.DeliverResponse_Block{Block: malformed}, ch)
		require.False(t, ok)
		require.Empty(t, ch)
	})

	t.Run("block with nil data is rejected, not dereferenced", func(t *testing.T) {
		t.Parallel()
		d := &Delivery{client: &mockPeerClient{}}
		ch := make(chan blockResponse, 1)
		malformed := &cb.Block{
			Data:     nil,
			Header:   &cb.BlockHeader{Number: 1},
			Metadata: &cb.BlockMetadata{},
		}
		ok := d.handleBlockResponse(t.Context(), newSpan(t), &pb.DeliverResponse_Block{Block: malformed}, ch)
		require.False(t, ok)
		require.Empty(t, ch)
	})

	t.Run("block with nil metadata is rejected, not dereferenced", func(t *testing.T) {
		t.Parallel()
		d := &Delivery{client: &mockPeerClient{}}
		ch := make(chan blockResponse, 1)
		malformed := &cb.Block{
			Data:     &cb.BlockData{},
			Header:   &cb.BlockHeader{Number: 1},
			Metadata: nil,
		}
		ok := d.handleBlockResponse(t.Context(), newSpan(t), &pb.DeliverResponse_Block{Block: malformed}, ch)
		require.False(t, ok)
		require.Empty(t, ch)
	})

	t.Run("well-formed block is pushed to channel", func(t *testing.T) {
		t.Parallel()
		d := &Delivery{client: &mockPeerClient{}}
		ch := make(chan blockResponse, 1)
		good := &cb.Block{
			Data:     &cb.BlockData{},
			Header:   &cb.BlockHeader{Number: 42},
			Metadata: &cb.BlockMetadata{},
		}
		ok := d.handleBlockResponse(t.Context(), newSpan(t), &pb.DeliverResponse_Block{Block: good}, ch)
		require.True(t, ok)
		require.Len(t, ch, 1)
		received := <-ch
		require.Equal(t, uint64(42), received.block.Header.Number)
		require.Equal(t, uint64(42), d.lastBlockReceived)
	})
}

func TestDeliveryLifecycle(t *testing.T) {
	t.Parallel()

	tracerProvider := noop.NewTracerProvider()

	t.Run("Start, Stop, and Run", func(t *testing.T) {
		t.Parallel()

		d := &Delivery{
			bufferSize:    1,
			stop:          make(chan struct{}),
			tracer:        tracerProvider.Tracer("test"),
			channelConfig: &mockChannelConfig{},
			ConfigService: &mockConfigService{peerConf: &grpc.ConnectionConfig{Address: "peer1"}},
			Services:      &mockServices{err: errors.New("err")},
		}

		ctx, cancel := context.WithCancel(t.Context())
		d.Start(ctx)
		// Cancelling the context is the only stop signal; runReceiver observes
		// it on its next loop iteration regardless of how far it got, so no
		// sleep is needed to make this deterministic.
		cancel()

		err := d.untilStop()
		require.ErrorContains(t, err, "context done")
		// Every reader of stop observes the same error, not just the first.
		require.ErrorContains(t, d.untilStop(), "context done")
	})

	t.Run("Stop is idempotent and keeps the first error", func(t *testing.T) {
		t.Parallel()

		d := &Delivery{stop: make(chan struct{})}

		// Concurrent Stop calls must neither panic on a double close nor block.
		var wg sync.WaitGroup
		for i := range 8 {
			wg.Go(func() {
				if i == 0 {
					d.Stop(errors.New("first"))
					return
				}
				d.Stop(errors.Errorf("later %d", i))
			})
		}
		wg.Wait()

		<-d.stop // closed
		// Whichever call won, the error it reported is the one published, and a
		// Stop after shutdown must still not block.
		first := d.stopError()
		require.Error(t, first)
		d.Stop(errors.New("after shutdown"))
		require.Equal(t, first, d.stopError())
	})

	t.Run("Stop with nil error reports a clean shutdown", func(t *testing.T) {
		t.Parallel()

		d := &Delivery{stop: make(chan struct{})}
		d.Stop(nil)

		<-d.stop
		require.NoError(t, d.stopError())
		require.NoError(t, d.untilStop())
	})

	t.Run("readBlocks stops on callback error", func(t *testing.T) {
		t.Parallel()
		d := &Delivery{
			bufferSize: 1,
			stop:       make(chan struct{}),
			callback: func(_ context.Context, _ *cb.Block) (bool, error) {
				return false, errors.New("callback error")
			},
		}
		ch := make(chan blockResponse, 1)
		ch <- blockResponse{ctx: t.Context(), block: &cb.Block{Header: &cb.BlockHeader{}}}

		d.readBlocks(ch)
		<-d.stop // readBlocks must have stopped the service
		require.ErrorContains(t, d.stopError(), "callback error")
	})

	t.Run("readBlocks stops on stop true", func(t *testing.T) {
		t.Parallel()
		d := &Delivery{
			bufferSize: 1,
			stop:       make(chan struct{}),
			callback: func(_ context.Context, _ *cb.Block) (bool, error) {
				return true, nil
			},
		}
		ch := make(chan blockResponse, 1)
		ch <- blockResponse{ctx: t.Context(), block: &cb.Block{Header: &cb.BlockHeader{}}}

		d.readBlocks(ch)
		<-d.stop // readBlocks must have stopped the service
		require.NoError(t, d.stopError())
	})
}

// TestDeliveryRunNilCtx covers Run substituting context.Background for a nil
// context instead of panicking.
func TestDeliveryRunNilCtx(t *testing.T) {
	t.Parallel()
	d := &Delivery{
		stop:          make(chan struct{}),
		bufferSize:    1,
		NetworkName:   "testNet",
		channel:       "testChannel",
		client:        &mockPeerClient{},
		tracer:        noop.NewTracerProvider().Tracer("test"),
		channelConfig: &mockChannelConfig{},
		ConfigService: &mockConfigService{peerConf: &grpc.ConnectionConfig{Address: "peer1"}},
		Services:      &mockServices{err: errors.New("err")},
	}

	// Stop may land before or after Run starts; either way Run must observe the
	// published error rather than a nil one, so no synchronisation is needed.
	go d.Stop(errors.New("done"))

	// A literal nil would trip staticcheck's nil-context check, but a nil
	// context value is exactly what this test exercises.
	var nilCtx context.Context
	err := d.Run(nilCtx)
	require.ErrorContains(t, err, "done")
}

func TestDeliveryConnect(t *testing.T) {
	t.Parallel()

	t.Run("NewPeerClient fails", func(t *testing.T) {
		t.Parallel()
		d := &Delivery{
			ConfigService: &mockConfigService{peerConf: &grpc.ConnectionConfig{Address: "peer1"}},
			Services:      &mockServices{err: errors.New("peer client error")},
			NetworkName:   "testNet",
			channel:       "testChannel",
		}

		stream, cancel, err := d.connect(t.Context())
		require.ErrorContains(t, err, "failed creating peer client")
		require.Nil(t, stream)
		require.Nil(t, cancel)
	})

	t.Run("NewDeliverClient succeeds but NewDeliver fails", func(t *testing.T) {
		t.Parallel()
		d := &Delivery{
			ConfigService: &mockConfigService{peerConf: &grpc.ConnectionConfig{Address: "peer1"}},
			Services: &mockServices{
				peerClient: &mockPeerClient{
					deliverErr: errors.New("deliver err"),
				},
			},
			NetworkName: "testNet",
			channel:     "testChannel",
		}

		stream, cancel, err := d.connect(t.Context())
		require.ErrorContains(t, err, "failed to get delivery stream")
		require.Nil(t, stream)
		if cancel != nil {
			cancel() // though usually cancel is called inside connect when error happens
		}
	})

	t.Run("DeliverSend fails", func(t *testing.T) {
		t.Parallel()
		d := &Delivery{
			ConfigService: &mockConfigService{peerConf: &grpc.ConnectionConfig{Address: "peer1"}},
			Services: &mockServices{
				peerClient: &mockPeerClient{
					deliverCli: &mockDeliverClientRPC{
						stream: &mockDeliverStream{sendErr: errors.New("send error")},
					},
				},
			},
			LocalMembership: &mockLocalMembership{
				id: &mockSigningIdentity{},
			},
			vault:       &mockVault{},
			NetworkName: "testNet",
			channel:     "testChannel",
		}

		d.Ledger = &mockLedger{blockNumber: 10}

		stream, cancel, err := d.connect(t.Context())
		require.ErrorContains(t, err, "failed sending seek envelope")
		require.Nil(t, stream)
		if cancel != nil {
			cancel()
		}
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		d := &Delivery{
			ConfigService: &mockConfigService{peerConf: &grpc.ConnectionConfig{Address: "peer1"}},
			Services: &mockServices{
				peerClient: &mockPeerClient{
					deliverCli: &mockDeliverClientRPC{
						stream: &mockDeliverStream{},
					},
				},
			},
			LocalMembership: &mockLocalMembership{
				id: &mockSigningIdentity{},
			},
			vault:       &mockVault{},
			NetworkName: "testNet",
			channel:     "testChannel",
		}
		d.Ledger = &mockLedger{blockNumber: 10}

		stream, cancel, err := d.connect(t.Context())
		require.NoError(t, err)
		require.NotNil(t, stream)
		if cancel != nil {
			cancel()
		}
	})
}

func TestRunReceiver(t *testing.T) {
	t.Parallel()
	tracerProvider := noop.NewTracerProvider()

	t.Run("context already done", func(t *testing.T) {
		t.Parallel()
		d := &Delivery{
			tracer:        tracerProvider.Tracer("test"),
			stop:          make(chan struct{}),
			ConfigService: &mockConfigService{peerConf: &grpc.ConnectionConfig{Address: "peer1"}},
			Services:      &mockServices{err: errors.New("err")},
			channelConfig: &mockChannelConfig{},
		}

		ctx, cancel := context.WithCancel(t.Context())
		cancel() // already done
		ch := make(chan blockResponse, 1)

		d.runReceiver(ctx, ch)

		// runReceiver must have stopped the service before returning, and the
		// reason must survive for every other reader of stop.
		<-d.stop
		require.ErrorContains(t, d.stopError(), "context done")
	})

	t.Run("nil ctx", func(t *testing.T) {
		t.Parallel()
		d := &Delivery{
			NetworkName: "testNet",
			channel:     "testChannel",
			client:      &mockPeerClient{},
		}
		require.NotPanics(t, func() {
			d.runReceiver(context.TODO(), nil)
		})
	})
}

func TestRunReceiverResponses(t *testing.T) {
	t.Parallel()
	recvChan := make(chan *pb.DeliverResponse, 5)
	recvErrChan := make(chan error, 5)
	readChan := make(chan struct{}, 5)

	d := &Delivery{
		ConfigService: &mockConfigService{peerConf: &grpc.ConnectionConfig{Address: "peer1"}},
		Services: &mockServices{
			peerClient: &mockPeerClient{
				deliverCli: &mockDeliverClientRPC{
					stream: &mockDeliverStream{
						recvChan:    recvChan,
						recvErrChan: recvErrChan,
						readChan:    readChan,
					},
				},
			},
		},
		LocalMembership: &mockLocalMembership{
			id: &mockSigningIdentity{},
		},
		vault:         &mockVault{},
		NetworkName:   "testNet",
		channel:       "testChannel",
		callback:      func(_ context.Context, _ *cb.Block) (bool, error) { return false, nil },
		channelConfig: &mockChannelConfig{},
		tracer:        noop.NewTracerProvider().Tracer("test"),
		client:        &mockPeerClient{},
		stop:          make(chan struct{}),
	}
	d.Ledger = &mockLedger{blockNumber: 10}

	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)

	ch := make(chan blockResponse, 5)

	recvChan <- &pb.DeliverResponse{Type: &pb.DeliverResponse_Status{Status: cb.Status_SUCCESS}}
	recvChan <- &pb.DeliverResponse{Type: &pb.DeliverResponse_Status{Status: cb.Status_NOT_FOUND}}
	recvChan <- &pb.DeliverResponse{Type: &pb.DeliverResponse_Block{Block: &cb.Block{
		Header:   &cb.BlockHeader{Number: 10},
		Data:     &cb.BlockData{},
		Metadata: &cb.BlockMetadata{Metadata: [][]byte{nil, nil, nil}},
	}}}

	done := make(chan struct{})
	go func() {
		defer close(done)
		d.runReceiver(ctx, ch)
	}()

	// wait for 3 messages to be read
	for range 3 {
		select {
		case <-readChan:
		case <-time.After(5 * time.Second):
			t.Fatal("timeout")
		}
	}

	// Wait for the block to be processed and sent to ch (only Block gets sent to ch)
	select {
	case resp := <-ch:
		require.Equal(t, uint64(10), resp.block.Header.Number)
	case <-time.After(5 * time.Second):
		t.Fatal("timeout")
	}

	close(recvChan)
	cancel()
	<-done
}

// TestRunReceiverReconnects covers the recovery paths runReceiver takes without
// ever leaving the loop: a failed connection attempt, a malformed block that
// forces the stream to be torn down and re-established, and a response type it
// does not handle. Each step is driven to completion and observed, so nothing
// here depends on timing.
func TestRunReceiverReconnects(t *testing.T) {
	t.Parallel()

	recvChan := make(chan *pb.DeliverResponse, 2)
	readChan := make(chan struct{}, 4)
	attempts := make(chan struct{}, 8)

	svcs := &mockFlakyServices{
		peerClient: &mockPeerClient{
			deliverCli: &mockDeliverClientRPC{
				stream: &mockDeliverStream{recvChan: recvChan, readChan: readChan},
			},
		},
		attempts: attempts,
	}
	svcs.failures.Store(1) // refuse the first attempt, then serve

	d := &Delivery{
		NetworkName:     "testNet",
		channel:         "testChannel",
		stop:            make(chan struct{}),
		bufferSize:      1,
		tracer:          noop.NewTracerProvider().Tracer("test"),
		channelConfig:   &mockChannelConfig{},
		ConfigService:   &mockConfigService{peerConf: &grpc.ConnectionConfig{Address: "peer1"}},
		Services:        svcs,
		LocalMembership: &mockLocalMembership{id: &mockSigningIdentity{}},
		vault:           &mockVault{},
		Ledger:          &mockLedger{blockNumber: 10},
		client:          &mockPeerClient{},
	}

	// A block missing its header is malformed: handleBlockResponse rejects it and
	// runReceiver drops the stream and reconnects rather than forwarding it.
	recvChan <- &pb.DeliverResponse{Type: &pb.DeliverResponse_Block{Block: &cb.Block{
		Data:     &cb.BlockData{},
		Metadata: &cb.BlockMetadata{},
	}}}
	// A filtered block is not something this receiver asked for, so it falls to
	// the unhandled-response branch.
	recvChan <- &pb.DeliverResponse{Type: &pb.DeliverResponse_FilteredBlock{
		FilteredBlock: &pb.FilteredBlock{Number: 11},
	}}

	ch := make(chan blockResponse, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		d.runReceiver(t.Context(), ch)
	}()

	// Both responses must be consumed, which means the first attempt was
	// refused, the second connected, and the malformed block forced a third.
	for range 2 {
		select {
		case <-readChan:
		case <-time.After(10 * time.Second):
			t.Fatal("timed out waiting for the receiver to consume a response")
		}
	}

	close(recvChan)
	d.Stop(nil)
	<-done

	require.NoError(t, d.stopError())
	require.GreaterOrEqual(t, len(attempts), 3, "expected a refused attempt plus a reconnect after the malformed block")
	require.Empty(t, ch, "neither a malformed block nor a filtered block may be forwarded")
}

// mockPeerSequence hands out the configured peers in order and then keeps
// returning the last one, so a test can make a reconnect land on another peer.
type mockPeerSequence struct {
	driver.ConfigService
	mu    sync.Mutex
	peers []string
}

func (m *mockPeerSequence) PickPeer(driver.PeerFunctionType) *grpc.ConnectionConfig {
	m.mu.Lock()
	defer m.mu.Unlock()
	addr := m.peers[0]
	if len(m.peers) > 1 {
		m.peers = m.peers[1:]
	}
	return &grpc.ConnectionConfig{Address: addr}
}

func (*mockPeerSequence) ReportFailure(string) {}

// newConnStateDelivery returns a Delivery that reports connection state into a
// recorder and reads from stream through services.
func newConnStateDelivery(t *testing.T, configService driver.ConfigService, svcs Services) (*Delivery, *connstatetest.Recorder) {
	t.Helper()
	m, rec := connstatetest.NewMetrics()
	return &Delivery{
		NetworkName:     "testNet",
		channel:         "testChannel",
		stop:            make(chan struct{}),
		bufferSize:      1,
		tracer:          noop.NewTracerProvider().Tracer("test"),
		channelConfig:   &mockChannelConfig{},
		ConfigService:   configService,
		Services:        svcs,
		LocalMembership: &mockLocalMembership{id: &mockSigningIdentity{}},
		vault:           &mockVault{},
		Ledger:          &mockLedger{},
		client:          &mockPeerClient{},
		connMetrics:     m,
	}, rec
}

// runReceiverAsync starts runReceiver and returns a channel closed once it returns.
func runReceiverAsync(ctx context.Context, d *Delivery, ch chan blockResponse) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		d.runReceiver(ctx, ch)
	}()
	return done
}

func TestRunReceiver_ReportsReconnectThenConnected(t *testing.T) {
	t.Parallel()
	recvChan := make(chan *pb.DeliverResponse)
	svcs := &mockFlakyServices{peerClient: &mockPeerClient{deliverCli: &mockDeliverClientRPC{
		stream: &mockDeliverStream{recvChan: recvChan},
	}}}
	svcs.failures.Store(1)
	d, rec := newConnStateDelivery(t, &mockConfigService{peerConf: &grpc.ConnectionConfig{Address: "peerA"}}, svcs)

	done := runReceiverAsync(t.Context(), d, make(chan blockResponse, 1))
	require.Eventually(t, func() bool {
		s, _ := rec.Last("peerA")
		return s == connstate.Connected
	}, 5*time.Second, time.Millisecond)

	d.Stop(nil)
	close(recvChan)
	<-done
	require.Equal(t, []connstate.State{connstate.Connecting, connstate.Reconnecting, connstate.Connected, connstate.Disconnected}, rec.States("peerA"))
}

// reportingConfigService forwards ReportFailure addresses to reports, dropping any that
// do not fit so the receiver never blocks on a test that has stopped reading.
type reportingConfigService struct {
	mockConfigService
	reports chan string
}

func (r *reportingConfigService) ReportFailure(address string) {
	select {
	case r.reports <- address:
	default:
	}
}

func TestRunReceiver_ReportsBrokenStream(t *testing.T) {
	t.Parallel()
	recvErrChan := make(chan error, 1)
	recvErrChan <- errors.New("peer went away")
	recvChan := make(chan *pb.DeliverResponse)
	svcs := &mockServices{peerClient: &mockPeerClient{addr: "peerA", deliverCli: &mockDeliverClientRPC{
		stream: &mockDeliverStream{recvChan: recvChan, recvErrChan: recvErrChan},
	}}}
	cs := &reportingConfigService{
		peerConf: &grpc.ConnectionConfig{Address: "peerA"},
		reports:  make(chan string, 1),
	}
	d, _ := newConnStateDelivery(t, cs, svcs)

	done := runReceiverAsync(t.Context(), d, make(chan blockResponse, 1))
	select {
	case addr := <-cs.reports:
		require.Equal(t, "peerA", addr)
	case <-time.After(5 * time.Second):
		t.Fatal("a stream that breaks must be reported")
	}

	d.Stop(nil)
	close(recvChan)
	<-done
}

func TestRunReceiver_CallbackErrorReportsStopped(t *testing.T) {
	t.Parallel()
	recvChan := make(chan *pb.DeliverResponse, 1)
	svcs := &mockServices{peerClient: &mockPeerClient{deliverCli: &mockDeliverClientRPC{
		stream: &mockDeliverStream{recvChan: recvChan},
	}}}
	d, rec := newConnStateDelivery(t, &mockConfigService{peerConf: &grpc.ConnectionConfig{Address: "peerA"}}, svcs)
	d.callback = func(context.Context, *cb.Block) (bool, error) { return false, errors.New("committer degraded") }

	recvChan <- &pb.DeliverResponse{Type: &pb.DeliverResponse_Block{Block: &cb.Block{
		Header:   &cb.BlockHeader{Number: 1},
		Data:     &cb.BlockData{},
		Metadata: &cb.BlockMetadata{},
	}}}
	ch := make(chan blockResponse, 1)
	done := runReceiverAsync(t.Context(), d, ch)
	d.readBlocks(ch)

	close(recvChan)
	<-done
	require.ErrorContains(t, d.stopError(), "committer degraded")
	last, _ := rec.Last("peerA")
	require.Equal(t, connstate.Stopped, last)

	// A receiver that was already past its stop check, reconnecting while Stop
	// ran, must not overwrite the terminal state.
	d.connAttempt("peerA")
	d.connEstablished()
	last, _ = rec.Last("peerA")
	require.Equal(t, connstate.Stopped, last)
}

func TestRunReceiver_ContextCancelReportsDisconnected(t *testing.T) {
	t.Parallel()
	recvChan := make(chan *pb.DeliverResponse)
	svcs := &mockServices{peerClient: &mockPeerClient{deliverCli: &mockDeliverClientRPC{
		stream: &mockDeliverStream{recvChan: recvChan},
	}}}
	d, rec := newConnStateDelivery(t, &mockConfigService{peerConf: &grpc.ConnectionConfig{Address: "peerA"}}, svcs)

	ctx, cancel := context.WithCancel(t.Context())
	done := runReceiverAsync(ctx, d, make(chan blockResponse, 1))
	require.Eventually(t, func() bool {
		s, _ := rec.Last("peerA")
		return s == connstate.Connected
	}, 5*time.Second, time.Millisecond)

	// A real gRPC stream fails Recv once its context is cancelled; the mock
	// needs recvChan closed to do the same.
	cancel()
	close(recvChan)
	<-done
	require.ErrorContains(t, d.stopError(), "context done")
	// A graceful shutdown is neither a reconnect nor a stop.
	require.Equal(t, []connstate.State{connstate.Connecting, connstate.Connected, connstate.Disconnected}, rec.States("peerA"))
}

func TestRunReceiver_EndpointSwitchClearsOldSeries(t *testing.T) {
	t.Parallel()
	recvChan := make(chan *pb.DeliverResponse)
	recvErrChan := make(chan error, 1)
	recvErrChan <- errors.New("peerA went away")
	svcs := &mockServices{peerClient: &mockPeerClient{deliverCli: &mockDeliverClientRPC{
		stream: &mockDeliverStream{recvChan: recvChan, recvErrChan: recvErrChan},
	}}}
	d, rec := newConnStateDelivery(t, &mockPeerSequence{peers: []string{"peerA", "peerB"}}, svcs)

	done := runReceiverAsync(t.Context(), d, make(chan blockResponse, 1))
	require.Eventually(t, func() bool {
		s, _ := rec.Last("peerB")
		return s == connstate.Connected
	}, 5*time.Second, time.Millisecond)

	d.Stop(nil)
	close(recvChan)
	<-done
	// peerA reads reconnecting while the receiver waits; the attempt then lands
	// on peerB, which reports its own reconnect.
	require.Equal(t, []connstate.State{connstate.Connecting, connstate.Connected, connstate.Reconnecting, connstate.Disconnected}, rec.States("peerA"))
	require.Equal(t, []connstate.State{connstate.Reconnecting, connstate.Connected, connstate.Disconnected}, rec.States("peerB"))
}

func TestBlockScan_ReportsNoConnectionState(t *testing.T) {
	t.Parallel()
	recvChan := make(chan *pb.DeliverResponse)
	close(recvChan)
	m, rec := connstatetest.NewMetrics()
	svc, err := NewService("testChannel", &mockChannelConfig{}, "testNet", &mockLocalMembership{id: &mockSigningIdentity{}},
		&mockConfigService{peerConf: &grpc.ConnectionConfig{Address: "peerA"}},
		&mockServices{peerClient: &mockPeerClient{deliverCli: &mockDeliverClientRPC{stream: &mockDeliverStream{recvChan: recvChan}}}},
		&mockLedger{}, &mockVault{}, &mockTransactionManager{}, nil, noop.NewTracerProvider(), m, nil)
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	_ = svc.ScanBlock(ctx, func(context.Context, *cb.Block) (bool, error) { return true, nil })
	// A scan shares the endpoint labels of the channel's stream, so it must not
	// report: its end would mark the long-running stream disconnected.
	require.Empty(t, rec.States("peerA"))
}

// slowChannelConfig configures the 10s reconnect delay a node uses by default.
type slowChannelConfig struct{ mockChannelConfig }

func (*slowChannelConfig) DeliverySleepAfterFailure() time.Duration { return 10 * time.Second }

func TestRunReceiver_StopDuringBackoffReturnsPromptly(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		stop func(d *Delivery, cancel context.CancelFunc)
	}{
		{"Stop", func(d *Delivery, _ context.CancelFunc) { d.Stop(nil) }},
		{"ctx cancel", func(_ *Delivery, cancel context.CancelFunc) { cancel() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				attempts := make(chan struct{}, 8)
				svcs := &mockFlakyServices{attempts: attempts}
				svcs.failures.Store(1000) // never connects
				d, _ := newConnStateDelivery(t, &mockConfigService{peerConf: &grpc.ConnectionConfig{Address: "peerA"}}, svcs)
				d.channelConfig = &slowChannelConfig{}

				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				done := runReceiverAsync(ctx, d, make(chan blockResponse, 1))
				<-attempts
				synctest.Wait() // the receiver is in the reconnect wait

				tc.stop(d, cancel)
				select {
				case <-done:
				case <-time.After(200 * time.Millisecond):
					t.Fatal("runReceiver kept waiting for the reconnect delay after shutdown")
				}
			})
		})
	}
}

// redeliverStream serves block 1 and then fails, over and over, like a peer
// that re-delivers the block a stream is seeked to and then breaks.
type redeliverStream struct {
	mockDeliverStream
	calls atomic.Int32
}

func (s *redeliverStream) Recv() (*pb.DeliverResponse, error) {
	if s.calls.Add(1)%2 == 0 {
		return nil, errors.New("stream broken")
	}
	return &pb.DeliverResponse{Type: &pb.DeliverResponse_Block{Block: &cb.Block{
		Header:   &cb.BlockHeader{Number: 1},
		Data:     &cb.BlockData{},
		Metadata: &cb.BlockMetadata{},
	}}}, nil
}

// TestRunReceiver_BackoffRestartsAfterBlock checks which reconnects wait and on
// which backoff: refused connects share one backoff, a stream that handed off a
// new block is reopened without waiting, and the next wait starts a new
// backoff. A stream that only re-delivers a block it already handed off made no
// progress, so its failure waits instead of reconnecting in a hot loop.
func TestRunReceiver_BackoffRestartsAfterBlock(t *testing.T) {
	t.Parallel()

	attempts := make(chan struct{}, 8)
	svcs := &mockFlakyServices{attempts: attempts, peerClient: &mockPeerClient{deliverCli: &mockDeliverClientRPC{
		stream: &redeliverStream{},
	}}}
	svcs.failures.Store(2)
	d, _ := newConnStateDelivery(t, &mockConfigService{peerConf: &grpc.ConnectionConfig{Address: "peerA"}}, svcs)
	// A threshold no stream here reaches, so only blocks decide progress.
	d.channelConfig = &slowChannelConfig{}

	// calls[i] counts the delays drawn from the i-th backoff. The first backoff
	// waits not at all, the second parks the receiver for good.
	var mu sync.Mutex
	var calls []int
	parked := make(chan struct{})
	d.newBackoff = func() func() time.Duration {
		mu.Lock()
		defer mu.Unlock()
		i := len(calls)
		calls = append(calls, 0)
		return func() time.Duration {
			mu.Lock()
			defer mu.Unlock()
			calls[i]++
			if i == 0 {
				return 0
			}
			close(parked)
			return time.Hour
		}
	}

	ch := make(chan blockResponse, 2)
	done := runReceiverAsync(t.Context(), d, ch)
	select {
	case <-parked:
	case <-time.After(5 * time.Second):
		t.Fatal("receiver never waited on a second backoff")
	}
	d.Stop(nil)
	<-done

	require.Len(t, ch, 2)
	// Two refused connects, then one that handed off block 1, then one reopened
	// at once that only re-delivered block 1 before failing, so the receiver
	// parked on a new backoff.
	require.Len(t, attempts, 4)
	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, []int{2, 1}, calls)
}

// idleStream serves block 1, then holds the stream open for hold before
// failing, like a healthy stream on a quiet channel that a load balancer
// eventually drops. Every stream it serves behaves the same way.
type idleStream struct {
	mockDeliverStream
	hold  time.Duration
	calls atomic.Int32
}

func (s *idleStream) Recv() (*pb.DeliverResponse, error) {
	if s.calls.Add(1)%2 == 0 {
		time.Sleep(s.hold)
		return nil, errors.New("idle timeout")
	}
	return &pb.DeliverResponse{Type: &pb.DeliverResponse_Block{Block: &cb.Block{
		Header:   &cb.BlockHeader{Number: 1},
		Data:     &cb.BlockData{},
		Metadata: &cb.BlockMetadata{},
	}}}, nil
}

// TestRunReceiver_LongLivedStreamReconnectsAtOnce checks that a stream that
// stayed open for at least DeliverySleepAfterFailure counts as healthy even
// without a new block: its drop is reconnected without drawing a delay.
func TestRunReceiver_LongLivedStreamReconnectsAtOnce(t *testing.T) {
	t.Parallel()
	attempts := make(chan struct{}, 16)
	svcs := &mockFlakyServices{attempts: attempts, peerClient: &mockPeerClient{deliverCli: &mockDeliverClientRPC{
		stream: &idleStream{hold: 20 * time.Millisecond}, // past mockChannelConfig's 10ms
	}}}
	d, _ := newConnStateDelivery(t, &mockConfigService{peerConf: &grpc.ConnectionConfig{Address: "peerA"}}, svcs)
	var draws atomic.Int32
	d.newBackoff = func() func() time.Duration {
		return func() time.Duration { draws.Add(1); return time.Hour }
	}

	done := runReceiverAsync(t.Context(), d, make(chan blockResponse, 4))
	for range 3 {
		select {
		case <-attempts:
		case <-time.After(5 * time.Second):
			t.Fatal("a long-lived stream that dropped was not reconnected at once")
		}
	}
	d.Stop(nil)
	<-done
	require.Zero(t, draws.Load())
}

// TestRunReceiver_WaitReportsReconnecting checks that the connection state
// reads reconnecting while the receiver waits, not connected, and that the
// attempt ending the wait does not count the reconnect twice.
func TestRunReceiver_WaitReportsReconnecting(t *testing.T) {
	t.Parallel()
	recvErrChan := make(chan error, 2)
	recvErrChan <- errors.New("stream broken")
	recvErrChan <- errors.New("stream broken")
	recvChan := make(chan *pb.DeliverResponse)
	svcs := &mockServices{peerClient: &mockPeerClient{deliverCli: &mockDeliverClientRPC{
		stream: &mockDeliverStream{recvChan: recvChan, recvErrChan: recvErrChan},
	}}}
	d, rec := newConnStateDelivery(t, &mockConfigService{peerConf: &grpc.ConnectionConfig{Address: "peerA"}}, svcs)
	// A threshold no stream here reaches, so every break waits.
	d.channelConfig = &slowChannelConfig{}
	// The first wait ends at once, the second parks the receiver.
	waited := make(chan struct{})
	d.newBackoff = func() func() time.Duration {
		var n atomic.Int32
		return func() time.Duration {
			if n.Add(1) == 1 {
				return 0
			}
			close(waited)
			return time.Hour
		}
	}

	done := runReceiverAsync(t.Context(), d, make(chan blockResponse, 1))
	select {
	case <-waited:
	case <-time.After(5 * time.Second):
		t.Fatal("receiver never waited")
	}
	last, _ := rec.Last("peerA")
	require.Equal(t, connstate.Reconnecting, last)

	d.Stop(nil)
	close(recvChan)
	<-done
	require.Equal(t, []connstate.State{
		connstate.Connecting, connstate.Connected,
		connstate.Reconnecting, connstate.Connected, // first wait, one reconnect
		connstate.Reconnecting, connstate.Disconnected, // parked, then stopped
	}, rec.States("peerA"))
}

// TestRun_CallbackContextEndsWithDelivery checks that the context handed to the
// callback ends when the delivery stops, so a callback retrying a block until its
// context ends, as the committer does while the database is unreachable, cannot
// hold up Stop or node shutdown.
func TestRun_CallbackContextEndsWithDelivery(t *testing.T) {
	t.Parallel()

	for name, end := range map[string]func(d *Delivery, cancel context.CancelFunc){
		"on Stop":          func(d *Delivery, _ context.CancelFunc) { d.Stop(nil) },
		"on ctx cancelled": func(_ *Delivery, cancel context.CancelFunc) { cancel() },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			recvChan := make(chan *pb.DeliverResponse, 1)
			svcs := &mockServices{peerClient: &mockPeerClient{deliverCli: &mockDeliverClientRPC{
				stream: &mockDeliverStream{recvChan: recvChan},
			}}}
			d, rec := newConnStateDelivery(t, &mockConfigService{peerConf: &grpc.ConnectionConfig{Address: "peerA"}}, svcs)

			blocked, returned := make(chan struct{}), make(chan struct{})
			d.callback = func(ctx context.Context, _ *cb.Block) (bool, error) {
				defer close(returned)
				close(blocked)
				<-ctx.Done()
				return false, ctx.Err()
			}
			recvChan <- &pb.DeliverResponse{Type: &pb.DeliverResponse_Block{Block: &cb.Block{
				Header:   &cb.BlockHeader{Number: 1},
				Data:     &cb.BlockData{},
				Metadata: &cb.BlockMetadata{},
			}}}

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan struct{})
			go func() {
				defer close(done)
				_ = d.Run(ctx)
			}()

			<-blocked
			end(d, cancel)
			select {
			case <-returned:
			case <-time.After(5 * time.Second):
				t.Fatal("the callback's context did not end")
			}
			// The callback's error stops the delivery, so Run returns as well.
			<-done
			// A shutdown is not a rejected block, so it must not leave the
			// channel stopped and fail readiness.
			last, _ := rec.Last("peerA")
			require.Equal(t, connstate.Disconnected, last)
			// The receiver is left in Recv on the mock stream; a real gRPC stream
			// fails Recv once its context ends, the mock needs recvChan closed.
			close(recvChan)
		})
	}
}
