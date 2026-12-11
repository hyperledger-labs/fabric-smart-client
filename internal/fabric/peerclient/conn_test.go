/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package peerclient

import (
	"context"
	"crypto/tls"
	"errors"
	"testing"
	"time"

	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	discoverypb "github.com/hyperledger/fabric-protos-go-apiv2/discovery"
	ab "github.com/hyperledger/fabric-protos-go-apiv2/orderer"
	pb "github.com/hyperledger/fabric-protos-go-apiv2/peer"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/discovery"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
)

type fakeEndorserClient struct {
	res *pb.ProposalResponse
	err error
}

func (f *fakeEndorserClient) ProcessProposal(context.Context, *pb.SignedProposal, ...grpc.CallOption) (*pb.ProposalResponse, error) {
	return f.res, f.err
}

type fakeDiscoveryClient struct {
	res *discoverypb.Response
	err error
}

func (f *fakeDiscoveryClient) Discover(context.Context, *discoverypb.SignedRequest, ...grpc.CallOption) (*discoverypb.Response, error) {
	return f.res, f.err
}

type fakeDC struct {
	res discovery.Response
	err error
}

func (f *fakeDC) Send(context.Context, *discovery.Request, *discoverypb.AuthInfo) (discovery.Response, error) {
	return f.res, f.err
}

type fakeResponse struct {
	discovery.Response
}

type fakeDeliverStream struct {
	grpc.BidiStreamingClient[cb.Envelope, pb.DeliverResponse]
}

// fakeDeliverClient records the arguments of the last call and returns stream and err.
type fakeDeliverClient struct {
	stream pb.Deliver_DeliverClient
	err    error
	ctx    context.Context
	opts   []grpc.CallOption
}

func (f *fakeDeliverClient) record(ctx context.Context, opts []grpc.CallOption) (pb.Deliver_DeliverClient, error) {
	f.ctx, f.opts = ctx, opts
	return f.stream, f.err
}

func (f *fakeDeliverClient) Deliver(ctx context.Context, opts ...grpc.CallOption) (pb.Deliver_DeliverClient, error) {
	return f.record(ctx, opts)
}

func (f *fakeDeliverClient) DeliverFiltered(ctx context.Context, opts ...grpc.CallOption) (pb.Deliver_DeliverFilteredClient, error) {
	return f.record(ctx, opts)
}

func (f *fakeDeliverClient) DeliverWithPrivateData(ctx context.Context, opts ...grpc.CallOption) (pb.Deliver_DeliverWithPrivateDataClient, error) {
	return f.record(ctx, opts)
}

type fakeBroadcastClient struct {
	ab.AtomicBroadcastClient
}

type fakeResettableClient struct {
	endorser  pb.EndorserClient
	deliver   pb.DeliverClient
	discovery DiscoveryClient
	orderer   ab.AtomicBroadcastClient
	err       error
	cert      tls.Certificate
	address   string
	resets    int
	closes    int
}

func (f *fakeResettableClient) EndorserClient(context.Context) (pb.EndorserClient, error) {
	return f.endorser, f.err
}

func (f *fakeResettableClient) DeliverClient(context.Context) (pb.DeliverClient, error) {
	return f.deliver, f.err
}

func (f *fakeResettableClient) DiscoveryClient() (DiscoveryClient, error) {
	return f.discovery, f.err
}

func (f *fakeResettableClient) OrdererClient(context.Context) (ab.AtomicBroadcastClient, error) {
	return f.orderer, f.err
}

func (f *fakeResettableClient) Certificate() tls.Certificate { return f.cert }

func (f *fakeResettableClient) Address() string { return f.address }

func (f *fakeResettableClient) Close() { f.closes++ }

func (f *fakeResettableClient) Reset() error {
	f.resets++
	return nil
}

type fakeConfigService struct {
	driver.ConfigService
	timeout time.Duration
}

func (f *fakeConfigService) ClientConnTimeout() time.Duration { return f.timeout }

func (*fakeConfigService) ClientKeepAliveConfig() *grpcconn.ClientKeepAliveConfig { return nil }

type fakeSigner struct{}

func (fakeSigner) Sign(msg []byte) ([]byte, error) { return msg, nil }

func TestStatefulClientDeliver(t *testing.T) {
	t.Parallel()

	type ctxKey struct{}
	ctx := context.WithValue(context.Background(), ctxKey{}, "value")
	opt := grpc.WaitForReady(true)
	errDeliver := errors.New("deliver failed")

	for name, call := range map[string]func(*StatefulClient) (pb.Deliver_DeliverClient, error){
		"Deliver":                func(c *StatefulClient) (pb.Deliver_DeliverClient, error) { return c.Deliver(ctx, opt) },
		"DeliverFiltered":        func(c *StatefulClient) (pb.Deliver_DeliverClient, error) { return c.DeliverFiltered(ctx, opt) },
		"DeliverWithPrivateData": func(c *StatefulClient) (pb.Deliver_DeliverClient, error) { return c.DeliverWithPrivateData(ctx, opt) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for caseName, callErr := range map[string]error{"success": nil, "failure": errDeliver} {
				t.Run(caseName, func(t *testing.T) {
					t.Parallel()
					fake := &fakeDeliverClient{stream: &fakeDeliverStream{}, err: callErr}
					resets := 0
					c := &StatefulClient{DeliverClient: fake, onErr: func() error { resets++; return nil }}

					stream, err := call(c)
					require.Equal(t, callErr, err)
					require.Same(t, fake.stream, stream)
					require.Equal(t, ctx, fake.ctx)
					require.Equal(t, []grpc.CallOption{opt}, fake.opts)
					require.Zero(t, resets, "deliver calls do not reset the connection")
				})
			}
		})
	}
}

func TestStatefulClientResetsOnError(t *testing.T) {
	t.Parallel()

	endorserRes := &pb.ProposalResponse{}
	discoverRes := &discoverypb.Response{}
	var sendRes discovery.Response = &fakeResponse{}
	errRPC := errors.New("rpc failed")

	for name, call := range map[string]func(*StatefulClient) (any, any, error){
		"ProcessProposal": func(c *StatefulClient) (any, any, error) {
			res, err := c.ProcessProposal(context.Background(), &pb.SignedProposal{})
			return endorserRes, res, err
		},
		"Discover": func(c *StatefulClient) (any, any, error) {
			res, err := c.Discover(context.Background(), &discoverypb.SignedRequest{})
			return discoverRes, res, err
		},
		"Send": func(c *StatefulClient) (any, any, error) {
			res, err := c.Send(context.Background(), &discovery.Request{}, &discoverypb.AuthInfo{})
			return sendRes, res, err
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for _, tc := range []struct {
				name   string
				err    error
				resets int
			}{
				{name: "success", err: nil, resets: 0},
				{name: "failure", err: errRPC, resets: 1},
			} {
				t.Run(tc.name, func(t *testing.T) {
					t.Parallel()
					resets := 0
					c := &StatefulClient{
						EndorserClient:  &fakeEndorserClient{res: endorserRes, err: tc.err},
						DiscoveryClient: &fakeDiscoveryClient{res: discoverRes, err: tc.err},
						DC:              &fakeDC{res: sendRes, err: tc.err},
						// A failing reset must not replace the error of the call.
						onErr: func() error { resets++; return errors.New("reset failed") },
					}

					want, got, err := call(c)
					require.Equal(t, tc.err, err)
					require.Same(t, want, got)
					require.Equal(t, tc.resets, resets)
				})
			}
		})
	}
}

func TestClientWrapper(t *testing.T) {
	t.Parallel()

	errRPC := errors.New("rpc failed")

	t.Run("clients are wrapped in a StatefulClient bound to Reset", func(t *testing.T) {
		t.Parallel()
		fake := &fakeResettableClient{
			endorser:  &fakeEndorserClient{err: errRPC},
			deliver:   &fakeDeliverClient{},
			discovery: &fakeDC{err: errRPC},
		}
		w := &ClientWrapper{client: fake}

		ec, err := w.EndorserClient(t.Context())
		require.NoError(t, err)
		require.IsType(t, &StatefulClient{}, ec)
		_, err = ec.ProcessProposal(context.Background(), &pb.SignedProposal{})
		require.ErrorIs(t, err, errRPC)
		require.Equal(t, 1, fake.resets)

		dc, err := w.DiscoveryClient()
		require.NoError(t, err)
		require.IsType(t, &StatefulClient{}, dc)
		_, err = dc.Send(context.Background(), &discovery.Request{}, &discoverypb.AuthInfo{})
		require.ErrorIs(t, err, errRPC)
		require.Equal(t, 2, fake.resets)

		del, err := w.DeliverClient(t.Context())
		require.NoError(t, err)
		require.IsType(t, &StatefulClient{}, del)
		require.Same(t, fake.deliver, del.(*StatefulClient).DeliverClient)
	})

	t.Run("errors propagate", func(t *testing.T) {
		t.Parallel()
		w := &ClientWrapper{client: &fakeResettableClient{err: errRPC}}

		ec, err := w.EndorserClient(t.Context())
		require.ErrorIs(t, err, errRPC)
		require.Nil(t, ec)
		dc, err := w.DeliverClient(t.Context())
		require.ErrorIs(t, err, errRPC)
		require.Nil(t, dc)
		disc, err := w.DiscoveryClient()
		require.ErrorIs(t, err, errRPC)
		require.Nil(t, disc)
		oc, err := w.OrdererClient(t.Context())
		require.ErrorIs(t, err, errRPC)
		require.Nil(t, oc)
	})

	t.Run("delegates", func(t *testing.T) {
		t.Parallel()
		fake := &fakeResettableClient{
			orderer: &fakeBroadcastClient{},
			cert:    tls.Certificate{Certificate: [][]byte{[]byte("cert")}},
			address: "peer0:7051",
		}
		w := &ClientWrapper{client: fake}

		oc, err := w.OrdererClient(t.Context())
		require.NoError(t, err)
		require.Same(t, fake.orderer, oc)
		require.Equal(t, fake.cert, w.Certificate())
		require.Equal(t, "peer0:7051", w.Address())
	})

	t.Run("Close does not touch the underlying client", func(t *testing.T) {
		t.Parallel()
		fake := &fakeResettableClient{}
		w := &ClientWrapper{client: fake}

		w.Close()
		require.Zero(t, fake.closes)
		require.Zero(t, fake.resets)
	})
}

func TestClientProviderCachesPerAddress(t *testing.T) {
	t.Parallel()

	f := NewClientProvider(&fakeConfigService{}, fakeSigner{})

	p1, err := f.PeerClient(grpcconn.ConnectionConfig{Address: "peer0:7051"})
	require.NoError(t, err)
	p2, err := f.PeerClient(grpcconn.ConnectionConfig{Address: "peer0:7051", ConnectionTimeout: time.Minute})
	require.NoError(t, err)
	p3, err := f.PeerClient(grpcconn.ConnectionConfig{Address: "peer1:7051"})
	require.NoError(t, err)
	require.Same(t, p1, p2, "configs with the same address share a client")
	require.NotSame(t, p1, p3)
	require.Equal(t, "peer1:7051", p3.Address())

	o1, err := f.OrdererClient(grpcconn.ConnectionConfig{Address: "peer0:7051"})
	require.NoError(t, err)
	o2, err := f.OrdererClient(grpcconn.ConnectionConfig{Address: "peer0:7051"})
	require.NoError(t, err)
	o3, err := f.OrdererClient(grpcconn.ConnectionConfig{Address: "orderer:7050"})
	require.NoError(t, err)
	require.Same(t, o1, o2)
	require.NotSame(t, o1, o3)
	require.NotSame(t, p1, o1, "peer and orderer clients are cached separately")
}

func TestClientProvider(t *testing.T) {
	t.Parallel()

	f := NewClientProvider(&fakeConfigService{timeout: time.Second}, fakeSigner{})

	pc, err := f.PeerClient(grpcconn.ConnectionConfig{Address: "peer0:7051"})
	require.NoError(t, err)
	require.Equal(t, "peer0:7051", pc.Address())
	oc, err := f.OrdererClient(grpcconn.ConnectionConfig{Address: "orderer:7050"})
	require.NoError(t, err)
	require.Equal(t, "orderer:7050", oc.Address())

	// Mutual TLS without a keypair cannot build a gRPC client.
	badTLS := grpcconn.ConnectionConfig{Address: "peer1:7051", TLS: grpcconn.SecureOptions{UseTLS: true, RequireClientCert: true}}
	_, err = f.PeerClient(badTLS)
	require.ErrorContains(t, err, "failed to create Client from config")
	_, err = f.OrdererClient(badTLS)
	require.ErrorContains(t, err, "failed to create Client from config")
}

func TestPerEntryConnectionTimeout(t *testing.T) {
	t.Parallel()

	cs := &fakeConfigService{timeout: 10 * time.Second}

	peer, err := buildClient(cs, fakeSigner{}, grpcconn.ConnectionConfig{
		Address:           "peer0:7051",
		ConnectionTimeout: time.Minute,
	})
	require.NoError(t, err)
	require.Equal(t, time.Minute, clientTimeout(t, peer))

	orderer, err := buildClient(cs, fakeSigner{}, grpcconn.ConnectionConfig{Address: "orderer:7050"})
	require.NoError(t, err)
	require.Equal(t, 10*time.Second, clientTimeout(t, orderer))

	unset, err := buildClient(&fakeConfigService{}, fakeSigner{}, grpcconn.ConnectionConfig{Address: "peer1:7051"})
	require.NoError(t, err)
	require.Equal(t, grpcconn.DefaultConnectionTimeout, clientTimeout(t, unset))
}

func clientTimeout(t *testing.T, c any) time.Duration {
	t.Helper()
	wrapper, ok := c.(*ClientWrapper)
	require.True(t, ok)
	lazy, ok := wrapper.client.(*lazyGRPCClient)
	require.True(t, ok)
	return lazy.Client.Timeout()
}
