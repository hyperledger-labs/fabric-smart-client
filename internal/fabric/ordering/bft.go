/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package ordering

import (
	"context"
	"math"
	"time"

	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	"google.golang.org/grpc/status"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/config"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/metrics"
	"github.com/hyperledger-labs/fabric-smart-client/internal/retry"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/lazy"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/connstate"
)

const bftSendRecvTimeout = 10 * time.Second

type bftOrdererState struct {
	pool  chan *Connection
	slots chan struct{}
}

// BFTBroadcaster sends each envelope to every orderer of a byzantine-fault-tolerant
// ordering service and succeeds once enough of them acknowledge it. It keeps a
// pool of broadcast streams per orderer.
//
// Broadcast returns as soon as the threshold is met, or as soon as too many
// orderers failed for it to be met, without waiting for the other orderers.
// Their sends finish in the background: an accepted envelope puts the stream
// back in the pool, a failed or rejected one discards it. Each send is bounded
// by bftSendRecvTimeout and is not cancelled by the caller's context, which
// only bounds the wait for a connection and for the threshold.
//
// An orderer whose send has not started when the attempt ends still gets the
// envelope if it has an idle stream in its pool or a free slot to open one. If
// it has neither, it is skipped: waiting for a slot would compete with the
// next attempt or broadcast and send the envelope late. A stream is opened
// without the cancellation of the attempt or of the caller's context, bounded
// by the orderer client's connection timeout, so an orderer that is still
// dialing when the threshold is met gets the envelope too.
//
// It counts each envelope that reaches the threshold in OrderedTransactions, and
// reports the state of each orderer: connected when a stream is opened and
// after each envelope the orderer accepts, reconnecting when a failed stream is
// discarded. A send that times out counts as failed. A stream discarded after a
// rejection does not change the state: the orderer answered.
type BFTBroadcaster struct {
	ConfigService  config.Network
	OrdererClients Services

	states lazy.Provider[string, *bftOrdererState]

	metrics  *metrics.Metrics
	poolSize int
}

// NewBFTBroadcaster returns a BFTBroadcaster with one pool of connectionPoolSize(configService)
// streams per orderer.
func NewBFTBroadcaster(configService config.Network, ordererClients Services, fabricMetrics *metrics.Metrics) *BFTBroadcaster {
	poolSize := connectionPoolSize(configService)
	b := &BFTBroadcaster{
		ConfigService:  configService,
		OrdererClients: ordererClients,
		metrics:        fabricMetrics,
		poolSize:       poolSize,
	}
	b.states = lazy.NewProvider(b.newOrdererState)
	return b
}

func (b *BFTBroadcaster) ordererState(addr string) *bftOrdererState {
	state, _ := b.states.Get(addr) // newOrdererState never fails
	return state
}

func (b *BFTBroadcaster) newOrdererState(string) (*bftOrdererState, error) {
	slots := make(chan struct{}, b.poolSize)
	for range b.poolSize {
		slots <- struct{}{}
	}
	return &bftOrdererState{
		pool:  make(chan *Connection, b.poolSize),
		slots: slots,
	}, nil
}

func (b *BFTBroadcaster) Broadcast(ctx context.Context, env *cb.Envelope) error {
	logger.DebugfContext(ctx, "Start BFT Broadcast")
	defer logger.DebugfContext(ctx, "End BFT Broadcast")
	// send the envelope for ordering
	retries := b.ConfigService.BroadcastNumRetries()
	retryInterval := b.ConfigService.BroadcastRetryInterval()
	orderers := b.ConfigService.Orderers()
	if len(orderers) < 4 {
		return errors.Errorf("not enough orderers, 4 minimum got [%d]", len(orderers))
	}

	n := len(orderers)
	f := (n - 1) / 3
	threshold := int(math.Ceil((float64(n) + float64(f) + 1) / 2.0))

	// errs holds the orderers' errors of the latest attempt.
	var errs []error
	for i := range retries {
		if i > 0 {
			logger.DebugfContext(ctx, "broadcast, retry [%d]...", i)
			if err := retry.Sleep(ctx, retryInterval); err != nil {
				return errors.Join(errors.Wrapf(err, "broadcast aborted before attempt [%d]", i+1), errors.Join(errs...))
			}
		}

		// Only getConnection uses attemptCtx. Once the attempt ends, a goroutine
		// that would have to wait for a slot gives up; see the type's godoc.
		attemptCtx, cancelAttempt := context.WithCancel(ctx)
		results := make(chan error, n)
		var success, failure int
		errs = nil

		for _, orderer := range orderers {
			go func(orderer *grpcconn.ConnectionConfig) {
				logger.DebugfContext(ctx, "get connection to [%s]", orderer.Address)
				connection, err := b.getConnection(attemptCtx, orderer)
				if err != nil {
					logger.WarnfContext(ctx, "failed to get connection to orderer [%s]: %s", orderer.Address, err)
					results <- errors.Wrapf(err, "failed connecting to [%s]", orderer.Address)
					return
				}

				logger.DebugfContext(ctx, "broadcast to [%s]", orderer.Address)
				// Broadcast may return before this send ends, and the caller may then
				// cancel ctx. SendAndRecv aborts the stream when its context is done, so
				// a send derived from ctx would count a slow but healthy orderer as
				// failed and tear its connection down. The send keeps ctx's values but
				// not its cancellation, and is bounded by bftSendRecvTimeout alone.
				sendRecvCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), bftSendRecvTimeout)
				resp, err := connection.SendAndRecv(sendRecvCtx, env)
				cancel()
				if err != nil {
					logger.ErrorfContext(ctx, "failed to get status after broadcast to [%s]: %s", orderer.Address, err.Error())
					connection.State.Set(connstate.Reconnecting)
					b.discardConnection(connection)
					results <- errors.Wrapf(err, "failed broadcasting to [%s]", orderer.Address)
					return
				}

				switch resp.GetStatus() {
				case cb.Status_SUCCESS:
					connection.State.Set(connstate.Connected)
					b.releaseConnection(connection, orderer)
					results <- nil
				default:
					b.discardConnection(connection)
					logger.ErrorfContext(ctx, "failed to get status after broadcast to [%s]: %s", orderer.Address, cb.Status_name[int32(resp.GetStatus())])
					results <- errors.Errorf("failed to get status after broadcast to [%s]: %s", orderer.Address, cb.Status_name[int32(resp.GetStatus())])
					return
				}
			}(orderer)
		}

		for range n {
			select {
			case err := <-results:
				if err == nil {
					success++
				} else {
					failure++
					errs = append(errs, err)
				}
			case <-ctx.Done():
				cancelAttempt()
				return errors.Wrapf(ctx.Err(), "broadcast aborted with [%d of %d] successes", success, threshold)
			}
			if success >= threshold {
				cancelAttempt()
				b.metrics.OrderedTransactions.With("network", b.ConfigService.NetworkName()).Add(1)
				return nil
			}
			if failure > n-threshold {
				break
			}
		}
		cancelAttempt()

		// fail
		logger.WarnfContext(ctx, "failed to broadcast, got [%d of %d] success and errs [%v], retry after a delay", success, threshold, errs)
	}

	return errors.New("failed to send transaction to the ordering service")
}

// getConnection returns an idle stream of to, or opens one on a free slot,
// waiting for either until ctx ends. A stream is opened without ctx's
// cancellation; see the type's godoc.
func (b *BFTBroadcaster) getConnection(ctx context.Context, to *grpcconn.ConnectionConfig) (*Connection, error) {
	state := b.ordererState(to.Address)

	select {
	case connection := <-state.pool:
		return connection, nil
	default:
	}

	select {
	case <-state.slots:
		return b.createConnectionWithSlot(context.WithoutCancel(ctx), to, state)
	default:
	}

	select {
	case connection := <-state.pool:
		return connection, nil
	case <-state.slots:
		return b.createConnectionWithSlot(context.WithoutCancel(ctx), to, state)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (b *BFTBroadcaster) createConnectionWithSlot(ctx context.Context, to *grpcconn.ConnectionConfig, state *bftOrdererState) (*Connection, error) {
	connection, err := b.createConnection(ctx, to)
	if err != nil {
		b.releaseSlot(state)
		return nil, err
	}
	return connection, nil
}

// createConnection dials to under ctx. The connection outlives ctx.
func (b *BFTBroadcaster) createConnection(ctx context.Context, to *grpcconn.ConnectionConfig) (*Connection, error) {
	client, err := b.OrdererClients.OrdererClient(*to)
	if err != nil {
		return nil, errors.Wrapf(err, "failed creating orderer client for %s", to.Address)
	}

	oClient, err := client.OrdererClient(ctx)
	if err != nil {
		client.Close()
		rpcStatus, _ := status.FromError(err)
		return nil, errors.Wrapf(err, "failed to new a broadcast, rpcStatus=%+v", rpcStatus)
	}

	// The broadcast stream is shared by pooled sends, so it uses a connection-scoped
	// context instead of the current request context. SendAndRecv cancels this
	// context when a request times out so a blocked Recv cannot wedge the process.
	streamCtx, cancel := context.WithCancel(context.Background()) //nolint:forbidigo // the pooled stream outlives the request; the broadcaster has no lifetime context
	stream, err := oClient.Broadcast(streamCtx)                   //nolint:contextcheck // documented above: the stream is shared by pooled sends
	if err != nil {
		cancel()
		client.Close()
		return nil, errors.Wrapf(err, "failed creating orderer stream for %s", to.Address)
	}

	state := connState(b.metrics).Tracker(connstate.Labels{Network: b.ConfigService.NetworkName(), Component: ComponentOrderer, Endpoint: to.Address})
	state.Set(connstate.Connected)
	return &Connection{
		Address: to.Address,
		Stream:  stream,
		Client:  client,
		Cancel:  cancel,
		State:   state,
	}, nil
}

func (b *BFTBroadcaster) discardConnection(connection *Connection) {
	if connection != nil {
		if connection.Stream != nil {
			if err := connection.Stream.CloseSend(); err != nil {
				logger.Warnf("failed to close connection to ordering [%s]", err)
			}
		}
		if connection.Cancel != nil {
			connection.Cancel()
		}
		if connection.Client != nil {
			connection.Client.Close()
		}
		if connection.Address != "" {
			b.releaseSlot(b.ordererState(connection.Address))
		}
	}
}

func (b *BFTBroadcaster) releaseConnection(connection *Connection, to *grpcconn.ConnectionConfig) {
	state := b.ordererState(to.Address)
	select {
	case state.pool <- connection:
		return
	default:
		// if there is not enough space in the channel, then discard the connection
		b.discardConnection(connection)
	}
}

func (*BFTBroadcaster) releaseSlot(state *bftOrdererState) {
	select {
	case state.slots <- struct{}{}:
	default:
		logger.Warnf("failed to release BFT orderer connection slot: slot channel is full")
	}
}
