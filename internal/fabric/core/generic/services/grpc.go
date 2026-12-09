/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package services

import (
	"context"
	"crypto/tls"
	"sync"

	ab "github.com/hyperledger/fabric-protos-go-apiv2/orderer"
	pb "github.com/hyperledger/fabric-protos-go-apiv2/peer"
	googlegrpc "google.golang.org/grpc"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/discovery"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
)

// GRPCClient represents a grpc-based client for communicating with a peer
type GRPCClient struct {
	Client  *grpcconn.Client
	address string
	signer  discovery.Signer
	connect func(context.Context) (*googlegrpc.ClientConn, error)
}

func NewGRPCClient(client *grpcconn.Client, address string, signer discovery.Signer) *GRPCClient {
	return newClient(client, address, signer, func(ctx context.Context) (*googlegrpc.ClientConn, error) {
		// The server name to verify against travels in the client's SecureOptions.
		return client.NewConnection(ctx, address)
	})
}

func newClient(c *grpcconn.Client, address string, signer discovery.Signer, connect func(context.Context) (*googlegrpc.ClientConn, error)) *GRPCClient {
	return &GRPCClient{
		Client:  c,
		address: address,
		signer:  signer,
		connect: connect,
	}
}

func (c *GRPCClient) EndorserClient(ctx context.Context) (pb.EndorserClient, error) {
	conn, err := c.connect(ctx)
	if err != nil {
		return nil, err
	}
	return pb.NewEndorserClient(conn), nil
}

func (c *GRPCClient) DiscoveryClient() (DiscoveryClient, error) {
	return discovery.NewClient(c.connect, c.signer), nil
}

func (c *GRPCClient) DeliverClient(ctx context.Context) (pb.DeliverClient, error) {
	conn, err := c.connect(ctx)
	if err != nil {
		return nil, err
	}
	return pb.NewDeliverClient(conn), nil
}

func (c *GRPCClient) OrdererClient(ctx context.Context) (ab.AtomicBroadcastClient, error) {
	conn, err := c.connect(ctx)
	if err != nil {
		return nil, err
	}

	return ab.NewAtomicBroadcastClient(conn), nil
}

func (c *GRPCClient) Certificate() tls.Certificate {
	return c.Client.Certificate()
}

func (c *GRPCClient) Address() string {
	return c.address
}

func (c *GRPCClient) Close() {
	c.Client.Close()
}

// lazyGRPCClient reuses the same client connection unless this connection is reset.
// The first caller dials under its context; a caller that arrives meanwhile waits for that
// dial to end.
type lazyGRPCClient struct {
	*GRPCClient
	dial func(context.Context) (*googlegrpc.ClientConn, error)
	mu   sync.Mutex
	conn *googlegrpc.ClientConn
}

func NewLazyGRPCClient(pc *GRPCClient) *lazyGRPCClient {
	c := &lazyGRPCClient{dial: pc.connect}
	c.GRPCClient = newClient(pc.Client, pc.address, pc.signer, c.get)
	return c
}

func (c *lazyGRPCClient) get(ctx context.Context) (*googlegrpc.ClientConn, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn != nil {
		return c.conn, nil
	}
	conn, err := c.dial(ctx)
	if err != nil {
		return nil, err
	}
	c.conn = conn
	return conn, nil
}

func (c *lazyGRPCClient) Reset() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn == nil {
		return nil
	}
	err := c.conn.Close()
	c.conn = nil
	return err
}
