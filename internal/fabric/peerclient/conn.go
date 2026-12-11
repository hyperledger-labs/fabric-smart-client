/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package peerclient

import (
	"cmp"
	"context"
	"crypto/tls"

	discoverypb "github.com/hyperledger/fabric-protos-go-apiv2/discovery"
	ab "github.com/hyperledger/fabric-protos-go-apiv2/orderer"
	pb "github.com/hyperledger/fabric-protos-go-apiv2/peer"
	"google.golang.org/grpc"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/discovery"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/lazy"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
)

type StatefulClient struct {
	pb.EndorserClient
	discoverypb.DiscoveryClient
	DC            DiscoveryClient
	onErr         func() error
	DeliverClient pb.DeliverClient
}

func (c *StatefulClient) Deliver(ctx context.Context, opts ...grpc.CallOption) (pb.Deliver_DeliverClient, error) {
	return c.DeliverClient.Deliver(ctx, opts...)
}

func (c *StatefulClient) DeliverFiltered(ctx context.Context, opts ...grpc.CallOption) (pb.Deliver_DeliverFilteredClient, error) {
	return c.DeliverClient.DeliverFiltered(ctx, opts...)
}

func (c *StatefulClient) DeliverWithPrivateData(ctx context.Context, opts ...grpc.CallOption) (pb.Deliver_DeliverWithPrivateDataClient, error) {
	return c.DeliverClient.DeliverWithPrivateData(ctx, opts...)
}

func (c *StatefulClient) ProcessProposal(ctx context.Context, in *pb.SignedProposal, opts ...grpc.CallOption) (*pb.ProposalResponse, error) {
	res, err := c.EndorserClient.ProcessProposal(ctx, in, opts...)
	if err != nil {
		_ = c.onErr()
	}
	return res, err
}

func (c *StatefulClient) Discover(ctx context.Context, in *discoverypb.SignedRequest, opts ...grpc.CallOption) (*discoverypb.Response, error) {
	res, err := c.DiscoveryClient.Discover(ctx, in, opts...)
	if err != nil {
		_ = c.onErr()
	}
	return res, err
}

func (c *StatefulClient) Send(ctx context.Context, req *discovery.Request, auth *discoverypb.AuthInfo) (discovery.Response, error) {
	res, err := c.DC.Send(ctx, req, auth)
	if err != nil {
		_ = c.onErr()
	}
	return res, err
}

type resettableClient interface {
	PeerClient
	OrdererClient
	Reset() error
}

type ClientWrapper struct {
	client resettableClient
}

func NewClientWrapper(pc *GRPCClient) *ClientWrapper {
	return &ClientWrapper{client: NewLazyGRPCClient(pc)}
}

func (c *ClientWrapper) EndorserClient(ctx context.Context) (pb.EndorserClient, error) {
	cl, err := c.client.EndorserClient(ctx)
	if err != nil {
		return nil, err
	}
	return &StatefulClient{EndorserClient: cl, onErr: c.client.Reset}, nil
}

func (c *ClientWrapper) DeliverClient(ctx context.Context) (pb.DeliverClient, error) {
	cl, err := c.client.DeliverClient(ctx)
	if err != nil {
		return nil, err
	}
	return &StatefulClient{DeliverClient: cl, onErr: c.client.Reset}, nil
}

func (c *ClientWrapper) DiscoveryClient() (DiscoveryClient, error) {
	dc, err := c.client.DiscoveryClient()
	if err != nil {
		return nil, err
	}
	return &StatefulClient{DC: dc, onErr: c.client.Reset}, nil
}

func (c *ClientWrapper) OrdererClient(ctx context.Context) (ab.AtomicBroadcastClient, error) {
	return c.client.OrdererClient(ctx)
}

func (c *ClientWrapper) Certificate() tls.Certificate {
	return c.client.Certificate()
}

func (c *ClientWrapper) Address() string {
	return c.client.Address()
}

func (*ClientWrapper) Close() {
	// Don't do anything
}

func NewClientProvider(configService driver.ConfigService, signer view.Signer) *ClientProvider {
	address := func(cc grpcconn.ConnectionConfig) string { return cc.Address }
	return &ClientProvider{
		cachePeer: lazy.NewProviderWithKeyMapper(address, func(cc grpcconn.ConnectionConfig) (PeerClient, error) {
			return buildClient(configService, signer, cc)
		}),
		cacheOrderer: lazy.NewProviderWithKeyMapper(address, func(cc grpcconn.ConnectionConfig) (OrdererClient, error) {
			return buildClient(configService, signer, cc)
		}),
	}
}

// ClientProvider hands out the peer and orderer clients of a connection configuration:
// it builds a client on the first call for an address and returns the same one afterwards.
type ClientProvider struct {
	cachePeer    lazy.Provider[grpcconn.ConnectionConfig, PeerClient]
	cacheOrderer lazy.Provider[grpcconn.ConnectionConfig, OrdererClient]
}

func (p *ClientProvider) PeerClient(cc grpcconn.ConnectionConfig) (PeerClient, error) {
	return p.cachePeer.Get(cc)
}

func (p *ClientProvider) OrdererClient(cc grpcconn.ConnectionConfig) (OrdererClient, error) {
	return p.cacheOrderer.Get(cc)
}

// buildClient returns a new client of cc that signs with signer.
func buildClient(configService driver.ConfigService, signer view.Signer, cc grpcconn.ConnectionConfig) (*ClientWrapper, error) {
	logger.Debugf("Creating new peer GRPCClient for address [%s]", cc.Address)

	// An entry's connectionTimeout overrides the network keepalive value. Zero means
	// the entry set none, so the network timeout applies. A non-positive result
	// still falls back to the package default.
	timeout := cmp.Or(cc.ConnectionTimeout, configService.ClientConnTimeout())
	if timeout <= 0 {
		timeout = grpcconn.DefaultConnectionTimeout
	}
	// cc.TLS is already resolved: inherited per field from the network's tls block, with every
	// configured file read and validated.
	clientConfig := grpcconn.ClientConfig{
		SecOpts:         cc.TLS,
		KeepAliveConfig: configService.ClientKeepAliveConfig(),
		Timeout:         timeout,
		MaxRecvMsgSize:  cc.MaxRecvMsgSize,
		MaxSendMsgSize:  cc.MaxSendMsgSize,
	}

	gClient, err := grpcconn.NewClient(clientConfig)
	if err != nil {
		return nil, errors.WithMessage(err, "failed to create Client from config")
	}
	return NewClientWrapper(NewGRPCClient(gClient, cc.Address, signer.Sign)), nil
}
