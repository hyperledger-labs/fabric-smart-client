/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package ordering

import (
	"context"
	"time"

	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	ab "github.com/hyperledger/fabric-protos-go-apiv2/orderer"
	"golang.org/x/sync/semaphore"
	"google.golang.org/grpc/status"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/config"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/metrics"
	"github.com/hyperledger-labs/fabric-smart-client/internal/retry"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/connstate"
)

// CFTBroadcaster sends envelopes to a crash-fault-tolerant ordering service,
// one orderer per envelope, over a shared pool of broadcast streams to orderers
// picked at random.
//
// It reports the state of each orderer it connects to: connected when a stream
// is opened and after each envelope the orderer accepts, reconnecting when a
// broken stream is discarded. A rejected envelope does not change the state. An
// orderer that broke and is never picked again keeps reporting reconnecting.
type CFTBroadcaster struct {
	NetworkID      string
	ConfigService  config.Network
	OrdererClients Services

	connSem     *semaphore.Weighted
	connections chan *Connection
	metrics     *metrics.Metrics
}

func NewCFTBroadcaster(configService config.Network, ordererClients Services, fabricMetrics *metrics.Metrics) *CFTBroadcaster {
	poolSize := connectionPoolSize(configService)
	return &CFTBroadcaster{
		NetworkID:      configService.NetworkName(),
		ConfigService:  configService,
		OrdererClients: ordererClients,
		connections:    make(chan *Connection, poolSize),
		connSem:        semaphore.NewWeighted(int64(poolSize)),
		metrics:        fabricMetrics,
	}
}

func (c *CFTBroadcaster) Broadcast(ctx context.Context, env *cb.Envelope) error {
	logger.DebugfContext(ctx, "Start CFT Broadcast")
	defer logger.DebugfContext(ctx, "End CFT Broadcast")

	retries := c.ConfigService.BroadcastNumRetries()
	retryInterval := c.ConfigService.BroadcastRetryInterval()
	// Every failure path assigns lastErr; the initial value only survives when
	// retries is zero, in which case no attempt is made at all and Broadcast
	// must still report a failure.
	lastErr := errors.Errorf("no attempt made to send transaction to orderer (retries=%d)", retries)
	for i := range retries {
		if i > 0 {
			logger.DebugfContext(ctx, "broadcast, retry [%d]...", i)
			if err := retry.Sleep(ctx, retryInterval); err != nil {
				return errors.Join(errors.Wrapf(err, "broadcast aborted before attempt [%d]", i+1), lastErr)
			}
		}

		connection, err := c.getConnection(ctx)
		if err != nil {
			logger.WarnfContext(ctx, "failed to get connection to orderer [%s]", err)
			lastErr = err
			continue
		}

		resp, err := sendAndRecv(connection, env)
		if err != nil {
			// the connection is broken, throw it away and retry with a fresh one
			c.ConfigService.ReportFailure(connection.Address)
			logger.DebugfContext(ctx, "Discard connection")
			connection.State.Set(connstate.Reconnecting)
			c.discardConnection(connection)
			lastErr = err
			continue
		}
		logger.DebugfContext(ctx, "Release connection")
		c.releaseConnection(connection)
		if resp.GetStatus() != cb.Status_SUCCESS {
			// the orderer rejected the envelope, retrying will not help
			return errors.Errorf("failed broadcasting, status %s", cb.Status_name[int32(resp.GetStatus())])
		}
		connection.State.Set(connstate.Connected)
		c.metrics.OrderedTransactions.With("network", c.NetworkID).Add(1)

		return nil
	}
	return errors.Wrap(lastErr, "failed to send transaction to orderer")
}

// sendAndRecv sends env on connection and waits for the orderer's acknowledgement.
func sendAndRecv(connection *Connection, env *cb.Envelope) (*ab.BroadcastResponse, error) {
	if err := connection.Send(env); err != nil {
		return nil, err
	}
	return connection.Recv()
}

func (c *CFTBroadcaster) getConnection(ctx context.Context) (*Connection, error) {
	defer logger.DebugfContext(ctx, "End get connection")
	for {
		logger.DebugfContext(ctx, "Try acquire connection")
		select {
		case connection := <-c.connections:
			logger.DebugfContext(ctx, "Acquired connection")
			// if there is a connection available, return it
			return connection, nil
		default:
			logger.DebugfContext(ctx, "Wait for semaphore")
			// Try to acquire the right to create a new connection.
			// If this fails, retry with an existing connection
			semContext, cancel := context.WithTimeout(ctx, 1*time.Second)
			if err := c.connSem.Acquire(semContext, 1); err != nil {
				logger.DebugfContext(ctx, "error while waiting: %w", err)
				cancel()
				if ctxErr := ctx.Err(); ctxErr != nil {
					return nil, errors.Wrap(ctxErr, "stopped waiting for an orderer connection")
				}
				break
			}
			cancel()
			logger.DebugfContext(ctx, "Got a semaphore")

			// create connection. The semaphore slot acquired above is only meant to be held
			// for the lifetime of a Connection, so every failure path from here on must
			// release it back before returning, or the pool permanently loses a slot.
			to := c.ConfigService.PickOrderer()
			if to == nil {
				c.connSem.Release(1)
				return nil, errors.New("no orderer configured")
			}

			client, err := c.OrdererClients.OrdererClient(*to)
			if err != nil {
				c.ConfigService.ReportFailure(to.Address)
				c.connSem.Release(1)
				return nil, errors.Wrapf(err, "failed creating orderer client for %s", to.Address)
			}

			oClient, err := client.OrdererClient(ctx)
			if err != nil {
				c.ConfigService.ReportFailure(to.Address)
				c.connSem.Release(1)
				client.Close()
				rpcStatus, _ := status.FromError(err)
				return nil, errors.Wrapf(err, "failed to new a broadcast for %s, rpcStatus=%+v", to.Address, rpcStatus)
			}

			// Get the broadcast stream to receive a reply of Acknowledgement for each common.Envelope in order, indicating success or type of failure.
			// Notice that this stream is shared, therefore its context must be something different from the context of the current broadcast request
			stream, err := oClient.Broadcast(context.Background()) //nolint:contextcheck,forbidigo // documented above: the pooled stream outlives the request; the broadcaster has no lifetime context
			if err != nil {
				c.ConfigService.ReportFailure(to.Address)
				c.connSem.Release(1)
				client.Close()
				return nil, errors.Wrapf(err, "failed creating orderer stream for %s", to.Address)
			}

			state := connState(c.metrics).Tracker(connstate.Labels{Network: c.NetworkID, Component: ComponentOrderer, Endpoint: to.Address})
			state.Set(connstate.Connected)
			return &Connection{
				Address: to.Address,
				Stream:  stream,
				Client:  client,
				State:   state,
			}, nil
		}
	}
}

func (c *CFTBroadcaster) discardConnection(connection *Connection) {
	if connection != nil {
		c.connSem.Release(1)
		if connection.Stream != nil {
			if err := connection.Stream.CloseSend(); err != nil {
				logger.Warnf("failed to close connection to ordering [%s]", err)
			}
		}
		if connection.Client != nil {
			connection.Client.Close()
		}
	}
}

func (c *CFTBroadcaster) releaseConnection(connection *Connection) {
	select {
	case c.connections <- connection:
		return
	default:
		// if there is not enough space in the channel, then discard the connection
		c.discardConnection(connection)
	}
}
