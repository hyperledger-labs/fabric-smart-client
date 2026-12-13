/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fake

import (
	"context"
	"crypto/tls"

	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	pb "github.com/hyperledger/fabric-protos-go-apiv2/peer"
	"github.com/stretchr/testify/mock"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/peerclient"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
)

type ConfigService struct {
	mock.Mock
	driver.ConfigService
}

func (c *ConfigService) PickPeer(role driver.PeerFunctionType) *grpcconn.ConnectionConfig {
	args := c.Called(role)
	if args.Get(0) == nil {
		return nil
	}
	return args.Get(0).(*grpcconn.ConnectionConfig)
}

type PeerClient struct {
	mock.Mock
}

func (p *PeerClient) DeliverClient(context.Context) (pb.DeliverClient, error) {
	args := p.Called()
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(pb.DeliverClient), args.Error(1)
}

func (*PeerClient) EndorserClient(context.Context) (pb.EndorserClient, error) {
	return nil, nil
}

func (*PeerClient) DiscoveryClient() (peerclient.DiscoveryClient, error) {
	return nil, nil
}

func (p *PeerClient) Certificate() tls.Certificate { return p.Called().Get(0).(tls.Certificate) }
func (p *PeerClient) Address() string              { return p.Called().String(0) }
func (p *PeerClient) Close()                       { p.Called() }

type DeliverClient struct {
	mock.Mock
	pb.DeliverClient
}

func (d *DeliverClient) Deliver(ctx context.Context, opts ...grpc.CallOption) (pb.Deliver_DeliverClient, error) {
	args := d.Called(ctx, opts)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(pb.Deliver_DeliverClient), args.Error(1)
}

func (d *DeliverClient) DeliverFiltered(ctx context.Context, opts ...grpc.CallOption) (pb.Deliver_DeliverFilteredClient, error) {
	args := d.Called(ctx, opts)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(pb.Deliver_DeliverFilteredClient), args.Error(1)
}

type DeliverFilteredStream struct {
	mock.Mock
	pb.Deliver_DeliverFilteredClient
}

func (d *DeliverFilteredStream) Send(e *cb.Envelope) error { return d.Called(e).Error(0) }
func (d *DeliverFilteredStream) Recv() (*pb.DeliverResponse, error) {
	args := d.Called()
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*pb.DeliverResponse), args.Error(1)
}
func (d *DeliverFilteredStream) CloseSend() error           { return d.Called().Error(0) }
func (*DeliverFilteredStream) Header() (metadata.MD, error) { return nil, nil }
func (*DeliverFilteredStream) Trailer() metadata.MD         { return nil }
func (*DeliverFilteredStream) CloseRead() error             { return nil }
func (*DeliverFilteredStream) Context() context.Context     { return context.Background() }
func (*DeliverFilteredStream) SendMsg(_ any) error          { return nil }
func (*DeliverFilteredStream) RecvMsg(_ any) error          { return nil }

type SerializableSigner struct {
	mock.Mock
	view.SerializableSigner
}

func (s *SerializableSigner) Serialize() ([]byte, error) {
	args := s.Called()
	return args.Get(0).([]byte), args.Error(1)
}

func (s *SerializableSigner) Sign(msg []byte) ([]byte, error) {
	args := s.Called(msg)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).([]byte), args.Error(1)
}

type PeerClientProvider struct {
	mock.Mock
}

func (s *PeerClientProvider) PeerClient(cc grpcconn.ConnectionConfig) (peerclient.PeerClient, error) {
	args := s.Called(cc)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(peerclient.PeerClient), args.Error(1)
}
