/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package client_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace/noop"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/hyperledger-labs/fabric-smart-client/internal/tlsgen"
	vmock "github.com/hyperledger-labs/fabric-smart-client/internal/view/mock"
	iviewservice "github.com/hyperledger-labs/fabric-smart-client/internal/view/viewservice"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/viewservice/grpc/server"
	iviewservicemock "github.com/hyperledger-labs/fabric-smart-client/internal/view/viewservice/mock"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/viewservice/web"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/disabled"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice/client"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice/viewservicepb"
)

// ecdsaID is a signing identity serialized as its PEM certificate, the form
// a node's client allowlist entries take.
type ecdsaID struct {
	key  *ecdsa.PrivateKey
	cert []byte
}

func newID(t *testing.T, cn string) *ecdsaID {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: cn}, NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	require.NoError(t, err)
	return &ecdsaID{key: key, cert: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})}
}

func (i *ecdsaID) Serialize() ([]byte, error) { return i.cert, nil }

func (i *ecdsaID) Sign(msg []byte) ([]byte, error) {
	h := sha256.Sum256(msg)
	return ecdsa.SignASN1(rand.Reader, i.key, h[:])
}

func (i *ecdsaID) Verify(msg, sig []byte) error {
	h := sha256.Sum256(msg)
	if !ecdsa.VerifyASN1(&i.key.PublicKey, h[:], sig) {
		return errors.New("invalid signature")
	}
	return nil
}

// keys resolves signers and verifiers for the identities the node knows.
type keys map[string]*ecdsaID

func (k keys) GetVerifier(id view.Identity) (view.Verifier, error) {
	if i, ok := k[string(id)]; ok {
		return i, nil
	}
	return nil, errors.New("unknown identity")
}

func (k keys) GetSigner(id view.Identity) (view.Signer, error) {
	if i, ok := k[string(id)]; ok {
		return i, nil
	}
	return nil, errors.New("unknown identity")
}

type ids struct {
	node    *ecdsaID
	clients []*ecdsaID
}

func (i ids) DefaultIdentity() view.Identity { return i.node.cert }
func (i ids) Clients() []view.Identity {
	out := make([]view.Identity, len(i.clients))
	for n, c := range i.clients {
		out[n] = c.cert
	}
	return out
}

// Views the suite calls.
type echoView struct{ in []byte }

func (v echoView) Call(view.Context) (any, error) { return v.in, nil }

type failView struct{}

func (failView) Call(view.Context) (any, error) { return nil, errors.New("view says no") }

// slowView runs until its context ends. It reports that it runs on started, unless that is full.
type slowView struct{ started chan<- struct{} }

func (v slowView) Call(ctx view.Context) (any, error) {
	select {
	case v.started <- struct{}{}:
	default:
	}
	<-ctx.Context().Done()
	return nil, ctx.Context().Err()
}

type chatView struct{}

func (chatView) Call(ctx view.Context) (any, error) {
	s, err := viewservice.GetStream(ctx)
	if err != nil {
		return nil, err
	}
	var in string
	if err := s.Recv(&in); err != nil {
		return nil, err
	}
	if err := s.Send("echo:" + in); err != nil {
		return nil, err
	}
	return []byte("done"), nil
}

type factory func(in []byte) view.View

func (f factory) NewView(in []byte) (view.View, error) { return f(in), nil }

// node is one view service served on both transports.
type node struct {
	grpcAddr, httpAddr string
	allowed            *ecdsaID
	clientTLS          grpcconn.SecureOptions
	// cancellable receives a value when the view "cancellable" starts.
	cancellable <-chan struct{}
}

func newNode(t *testing.T, serverTLS grpcconn.SecureOptions) *node {
	t.Helper()
	nodeID, allowed := newID(t, "node"), newID(t, "client")
	k := keys{string(nodeID.cert): nodeID, string(allowed.cert): allowed}
	idp := ids{node: nodeID, clients: []*ecdsaID{allowed}}

	ip := &iviewservicemock.IdentityProvider{}
	ip.DefaultIdentityReturns(nodeID.cert)
	registry := viewservice.NewRegistry()
	metrics := iviewservice.NewMetrics(&disabled.Provider{})
	cf := iviewservice.NewContextFactory(&vmock.ServiceProvider{}, &iviewservicemock.SessionFactory{}, &iviewservicemock.EndpointService{}, ip, noop.NewTracerProvider(), metrics, &iviewservicemock.LocalIdentityChecker{})
	manager := iviewservice.NewManager(ip, registry, metrics, cf, iviewservice.NewDefaultRunner())
	require.NoError(t, registry.RegisterFactory("echo", factory(func(in []byte) view.View { return echoView{in: in} })))
	require.NoError(t, registry.RegisterFactory("fail", factory(func([]byte) view.View { return failView{} })))
	require.NoError(t, registry.RegisterFactory("slow", factory(func([]byte) view.View { return slowView{} })))
	cancellable := make(chan struct{}, 1)
	require.NoError(t, registry.RegisterFactory("cancellable", factory(func([]byte) view.View { return slowView{started: cancellable} })))
	require.NoError(t, registry.RegisterFactory("chat", factory(func([]byte) view.View { return chatView{} })))

	marshaller, err := server.NewResponseMarshaler(idp, k)
	require.NoError(t, err)
	svc, err := server.NewServer(marshaller, server.NewAccessControlChecker(idp, k),
		server.NewMetrics(&disabled.Provider{}), noop.NewTracerProvider(), server.BindToVerifiedClientCert, 15*time.Minute)
	require.NoError(t, err)
	server.InstallViewHandler(manager, svc, 200*time.Millisecond)

	gs, err := grpcconn.NewServer("127.0.0.1:0", grpcconn.ServerConfig{SecOpts: serverTLS})
	require.NoError(t, err)
	viewservicepb.RegisterViewServiceServer(gs.Server(), svc)
	go func() { _ = gs.Start() }()
	t.Cleanup(func() { _ = gs.Stop(context.Background()) })

	mux := http.NewServeMux()
	mux.Handle(viewservicepb.ProcessCommandHTTPPath, web.NewProcessCommandHandler(svc, viewservicepb.DefaultHTTPMaxRecvMsgSize, time.Minute))
	mux.Handle(viewservicepb.StreamCommandHTTPPath, web.NewStreamCommandHandler(svc, viewservicepb.DefaultHTTPMaxRecvMsgSize))
	hs := httptest.NewUnstartedServer(mux)
	if serverTLS.UseTLS {
		cfg, err := serverTLS.TLSConfig()
		require.NoError(t, err)
		hs.TLS = cfg
		hs.StartTLS()
	} else {
		hs.Start()
	}
	t.Cleanup(hs.Close)
	httpAddr := strings.TrimPrefix(strings.TrimPrefix(hs.URL, "https://"), "http://")

	return &node{grpcAddr: gs.Address(), httpAddr: httpAddr, allowed: allowed, cancellable: cancellable}
}

func (n *node) client(t *testing.T, transport client.TransportType, id view.SerializableSigner) *client.Client {
	t.Helper()
	addr := n.grpcAddr
	if transport == client.TransportHTTP {
		addr = n.httpAddr
	}
	c, err := client.NewClient(&client.Config{ConnectionConfig: &grpcconn.ConnectionConfig{Address: addr, ConnectionTimeout: 5 * time.Second, TLS: n.clientTLS}, Transport: transport}, id, noop.NewTracerProvider())
	require.NoError(t, err)
	return c
}

type outcome struct {
	result string
	err    string
}

// skew matches the clock skew a stale-command error measures, which differs per call.
var skew = regexp.MustCompile(`timestamp is \[[^]]+\] away`)

func outcomeOf(res any, err error) outcome {
	if err != nil {
		return outcome{err: skew.ReplaceAllString(err.Error(), "timestamp is [skew] away")}
	}
	b, _ := res.([]byte)
	return outcome{result: string(b)}
}

var transports = []client.TransportType{client.TransportGRPC, client.TransportHTTP}

// Every scenario gives the same outcome over gRPC and over HTTP.
func TestTransportParity(t *testing.T) {
	t.Parallel()
	n := newNode(t, grpcconn.SecureOptions{})
	stranger := newID(t, "stranger")

	scenarios := map[string]func(c *client.Client) outcome{
		"call succeeds":  func(c *client.Client) outcome { return outcomeOf(c.CallView(t.Context(), "echo", []byte("hi"))) },
		"view fails":     func(c *client.Client) outcome { return outcomeOf(c.CallView(t.Context(), "fail", nil)) },
		"unknown view":   func(c *client.Client) outcome { return outcomeOf(c.CallView(t.Context(), "nope", nil)) },
		"view times out": func(c *client.Client) outcome { return outcomeOf(c.CallView(t.Context(), "slow", nil)) },
		"unknown identity": func(c *client.Client) outcome {
			c.SigningIdentity = stranger
			return outcomeOf(c.CallView(t.Context(), "echo", nil))
		},
		"stale command": func(c *client.Client) outcome {
			c.Time = func() time.Time { return time.Now().Add(-time.Hour) }
			return outcomeOf(c.CallView(t.Context(), "echo", nil))
		},
		"stream": func(c *client.Client) outcome {
			s, err := c.StreamCallView(t.Context(), "chat", nil)
			if err != nil {
				return outcome{err: err.Error()}
			}
			if err := s.Send("ping"); err != nil {
				return outcome{err: err.Error()}
			}
			var got string
			if err := s.Recv(&got); err != nil {
				return outcome{err: err.Error()}
			}
			// Sent after the view's last Recv: the final response must still arrive.
			_ = s.Send("late")
			res, err := s.Result()
			return outcomeOf(append([]byte(got+"|"), res...), err)
		},
		"failing stream": func(c *client.Client) outcome {
			s, err := c.StreamCallView(t.Context(), "fail", nil)
			if err != nil {
				return outcome{err: err.Error()}
			}
			return outcomeOf(s.Result())
		},
		"cancelled call": func(c *client.Client) outcome {
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			return outcomeOf(c.CallView(ctx, "echo", nil))
		},
		"call cancelled while the view runs": func(c *client.Client) outcome {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			go func() {
				select {
				case <-n.cancellable:
					cancel()
				case <-ctx.Done():
				}
			}()
			return outcomeOf(c.CallView(ctx, "cancellable", nil))
		},
		// The view waits for a message that never comes; cancelling ctx ends the stream.
		"cancelled stream": func(c *client.Client) outcome {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			s, err := c.StreamCallView(ctx, "chat", nil)
			if err != nil {
				return outcome{err: err.Error()}
			}
			time.AfterFunc(100*time.Millisecond, cancel)
			var got string
			return outcomeOf(nil, s.Recv(&got))
		},
	}
	expect := map[string]string{
		"call succeeds":                      "result:hi",
		"view fails":                         "view says no",
		"unknown view":                       "no factory found for id [nope]",
		"view times out":                     "view execution timed out",
		"unknown identity":                   "not recognized",
		"stale command":                      "away from local time",
		"stream":                             "result:echo:ping|done",
		"failing stream":                     "view says no",
		"cancelled call":                     "code = Canceled",
		"call cancelled while the view runs": "code = Canceled",
		"cancelled stream":                   "code = Canceled",
	}
	for name, run := range scenarios {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got := map[client.TransportType]outcome{}
			for _, tr := range transports {
				got[tr] = run(n.client(t, tr, n.allowed))
			}
			require.Equal(t, got[client.TransportGRPC], got[client.TransportHTTP])
			// The shared outcome is the expected one, not a failure both transports share.
			if want := expect[name]; strings.HasPrefix(want, "result:") {
				require.Equal(t, strings.TrimPrefix(want, "result:"), got[client.TransportGRPC].result)
			} else {
				require.Contains(t, got[client.TransportGRPC].err, want)
			}
		})
	}
}

// A call whose context has ended does not dial: against a listener that never completes a
// gRPC handshake, the dial would wait out the connection timeout instead.
func TestCancelledCallDoesNotDial(t *testing.T) {
	t.Parallel()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = l.Close() })
	c, err := client.NewClient(&client.Config{ConnectionConfig: &grpcconn.ConnectionConfig{Address: l.Addr().String(), ConnectionTimeout: time.Minute}}, newID(t, "client"), noop.NewTracerProvider())
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = c.CallView(ctx, "echo", nil)
	require.Equal(t, codes.Canceled, status.Code(err))
}

// stubService is a view service that answers every command with process.
type stubService struct {
	viewservicepb.UnimplementedViewServiceServer
	process func(ctx context.Context) (*viewservicepb.SignedCommandResponse, error)
}

func (s stubService) ProcessCommand(ctx context.Context, _ *viewservicepb.SignedCommand) (*viewservicepb.SignedCommandResponse, error) {
	return s.process(ctx)
}

func (s stubService) StreamCommand(stream viewservicepb.ViewService_StreamCommandServer) error {
	if err := stream.RecvMsg(&viewservicepb.SignedCommand{}); err != nil {
		return err
	}
	scr, err := s.process(stream.Context())
	if err != nil {
		return err
	}
	return stream.Send(scr)
}

// stubMsgSize is the largest message that the servers and clients of newStubNode receive.
const stubMsgSize = 2048

// newStubNode serves svc on both transports and returns a client factory for it.
func newStubNode(t *testing.T, svc stubService) func(client.TransportType) *client.Client {
	t.Helper()
	gs, err := grpcconn.NewServer("127.0.0.1:0", grpcconn.ServerConfig{MaxRecvMsgSize: stubMsgSize})
	require.NoError(t, err)
	viewservicepb.RegisterViewServiceServer(gs.Server(), svc)
	go func() { _ = gs.Start() }()
	t.Cleanup(func() { _ = gs.Stop(context.Background()) })

	mux := http.NewServeMux()
	mux.Handle(viewservicepb.ProcessCommandHTTPPath, web.NewProcessCommandHandler(svc, stubMsgSize, time.Minute))
	mux.Handle(viewservicepb.StreamCommandHTTPPath, web.NewStreamCommandHandler(svc, stubMsgSize))
	hs := httptest.NewServer(mux)
	t.Cleanup(hs.Close)

	return stubClients(t, map[client.TransportType]string{
		client.TransportGRPC: gs.Address(),
		client.TransportHTTP: strings.TrimPrefix(hs.URL, "http://"),
	})
}

// stubClients returns a factory of clients for the address of each transport.
func stubClients(t *testing.T, addrs map[client.TransportType]string) func(client.TransportType) *client.Client {
	t.Helper()
	id := newID(t, "client")
	return func(tr client.TransportType) *client.Client {
		c, err := client.NewClient(&client.Config{ConnectionConfig: &grpcconn.ConnectionConfig{
			Address: addrs[tr], ConnectionTimeout: time.Minute, MaxRecvMsgSize: stubMsgSize,
		}, Transport: tr}, id, noop.NewTracerProvider())
		require.NoError(t, err)
		return c
	}
}

// A call whose context ends fails, over gRPC and over HTTP and wherever it then is, with an
// error that matches the context's error and has its gRPC status.
func TestContextErrorParity(t *testing.T) {
	t.Parallel()
	running := newStubNode(t, stubService{process: func(ctx context.Context) (*viewservicepb.SignedCommandResponse, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}})
	// A listener nobody serves: the gRPC dial, the HTTP response and the WebSocket handshake
	// wait forever.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = l.Close() })
	stalled := stubClients(t, map[client.TransportType]string{
		client.TransportGRPC: l.Addr().String(),
		client.TransportHTTP: l.Addr().String(),
	})

	call := func(ctx context.Context, c *client.Client) error {
		_, err := c.CallView(ctx, "v", nil)
		return err
	}
	open := func(ctx context.Context, c *client.Client) error {
		_, err := c.StreamCallView(ctx, "v", nil)
		return err
	}
	// onStream opens a stream and returns the error of use, which outlasts ctx.
	onStream := func(use func(context.Context, *client.Stream) error) func(context.Context, *client.Client) error {
		return func(ctx context.Context, c *client.Client) error {
			s, err := c.StreamCallView(ctx, "v", nil)
			if err != nil {
				return err
			}
			return use(ctx, s)
		}
	}
	calls := map[string]struct {
		clients func(client.TransportType) *client.Client
		call    func(context.Context, *client.Client) error
	}{
		"call while connecting":   {stalled, call},
		"stream while connecting": {stalled, open},
		"call while running":      {running, call},
		"stream receive": {running, onStream(func(_ context.Context, s *client.Stream) error {
			var got string
			return s.Recv(&got)
		})},
		"stream result": {running, onStream(func(_ context.Context, s *client.Stream) error {
			_, err := s.Result()
			return err
		})},
		"stream send": {running, onStream(func(ctx context.Context, s *client.Stream) error {
			<-ctx.Done()
			// The transport closes the stream shortly after ctx ends; until then a send succeeds.
			for {
				if err := s.Send("late"); err != nil {
					return err
				}
				time.Sleep(time.Millisecond)
			}
		})},
	}
	const wait = 200 * time.Millisecond
	ends := map[string]struct {
		ctx  func(context.Context) (context.Context, context.CancelFunc)
		err  error
		code codes.Code
	}{
		"already cancelled": {func(ctx context.Context) (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(ctx)
			cancel()
			return ctx, cancel
		}, context.Canceled, codes.Canceled},
		"cancelled": {func(ctx context.Context) (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(ctx)
			time.AfterFunc(wait, cancel)
			return ctx, cancel
		}, context.Canceled, codes.Canceled},
		"deadline": {func(ctx context.Context) (context.Context, context.CancelFunc) {
			return context.WithTimeout(ctx, wait)
		}, context.DeadlineExceeded, codes.DeadlineExceeded},
	}
	for callName, tc := range calls {
		for endName, end := range ends {
			for _, tr := range transports {
				t.Run(callName+"/"+endName+"/"+string(tr), func(t *testing.T) {
					t.Parallel()
					ctx, cancel := end.ctx(t.Context())
					defer cancel()
					start := time.Now()
					err := tc.call(ctx, tc.clients(tr))
					require.Less(t, time.Since(start), 10*time.Second, "the call outlasts its context")
					require.ErrorIs(t, err, end.err)
					require.Equal(t, end.code, status.Code(err), "%v", err)
				})
			}
		}
	}
}

// A view service that fails without a response, and a message too large for its receiver, give
// the same gRPC status over gRPC and over HTTP.
func TestFailureStatusParity(t *testing.T) {
	t.Parallel()
	answer := func(scr *viewservicepb.SignedCommandResponse, err error) stubService {
		return stubService{process: func(context.Context) (*viewservicepb.SignedCommandResponse, error) { return scr, err }}
	}
	large := make([]byte, 2*stubMsgSize)
	// A node stops reading a command this large before the client has sent all of it.
	huge := make([]byte, 1<<20)
	for name, tc := range map[string]struct {
		svc   stubService
		input []byte
		want  codes.Code
	}{
		"service fails":         {answer(nil, errors.New("boom")), nil, codes.Unknown},
		"command too large":     {answer(&viewservicepb.SignedCommandResponse{}, nil), large, codes.ResourceExhausted},
		"command far too large": {answer(&viewservicepb.SignedCommandResponse{}, nil), huge, codes.ResourceExhausted},
		"response too large":    {answer(&viewservicepb.SignedCommandResponse{Response: large}, nil), nil, codes.ResourceExhausted},
	} {
		clients := newStubNode(t, tc.svc)
		for _, tr := range transports {
			t.Run(name+"/"+string(tr), func(t *testing.T) {
				t.Parallel()
				check := func(err error) {
					t.Helper()
					st, ok := status.FromError(err)
					require.True(t, ok, "no gRPC status: %v", err)
					require.Equal(t, tc.want, st.Code(), "%v", err)
				}
				_, err := clients(tr).CallView(t.Context(), "v", tc.input)
				check(err)
				// A node may refuse the command while the client still sends it, so opening the
				// stream may fail already.
				s, err := clients(tr).StreamCallView(t.Context(), "v", tc.input)
				if err == nil {
					_, err = s.Result()
				}
				check(err)
			})
		}
	}
}

// A command accepted on one transport is a replay on the other.
func TestReplayAcrossTransports(t *testing.T) {
	t.Parallel()
	n := newNode(t, grpcconn.SecureOptions{})
	c := n.client(t, client.TransportHTTP, n.allowed)
	sc, err := c.CreateSignedCommand(&viewservicepb.Command_CallView{CallView: &viewservicepb.CallView{Fid: "echo"}}, n.allowed)
	require.NoError(t, err)

	for i, tr := range transports {
		svc, closer, err := n.client(t, tr, n.allowed).Transport.Open(t.Context())
		require.NoError(t, err)
		scr, err := svc.ProcessCommand(t.Context(), sc)
		require.NoError(t, err)
		_ = closer.Close()
		cr := &viewservicepb.CommandResponse{}
		require.NoError(t, proto.Unmarshal(scr.Response, cr))
		if i == 0 {
			require.Nil(t, cr.GetErr(), "first delivery is accepted")
		} else {
			require.Contains(t, cr.GetErr().GetMessage(), "command already processed")
		}
	}
}

// wrongCert presents one certificate on the connection but names another in commands.
type wrongCert struct {
	client.Transport
	other *tls.Certificate
}

func (w wrongCert) Certificate() *tls.Certificate { return w.other }

func TestBindingParity(t *testing.T) {
	t.Parallel()
	ca, err := tlsgen.NewCA()
	require.NoError(t, err)
	srvKP, err := ca.NewServerCertKeyPair("127.0.0.1")
	require.NoError(t, err)
	cliKP, err := ca.NewClientCertKeyPair()
	require.NoError(t, err)
	otherKP, err := ca.NewClientCertKeyPair()
	require.NoError(t, err)
	other, err := tls.X509KeyPair(otherKP.Cert, otherKP.Key)
	require.NoError(t, err)

	n := newNode(t, grpcconn.SecureOptions{
		UseTLS: true, Certificate: srvKP.Cert, Key: srvKP.Key,
		RequireClientCert: true, ClientRootCAs: [][]byte{ca.CertBytes()},
	})
	n.clientTLS = grpcconn.SecureOptions{
		UseTLS: true, ServerRootCAs: [][]byte{ca.CertBytes()},
		RequireClientCert: true, Certificate: cliKP.Cert, Key: cliKP.Key,
	}

	ok, bad := map[client.TransportType]outcome{}, map[client.TransportType]outcome{}
	for _, tr := range transports {
		c := n.client(t, tr, n.allowed)
		ok[tr] = outcomeOf(c.CallView(t.Context(), "echo", []byte("hi")))
		c.Transport = wrongCert{Transport: c.Transport, other: &other}
		bad[tr] = outcomeOf(c.CallView(t.Context(), "echo", nil))
	}
	require.Equal(t, outcome{result: "hi"}, ok[client.TransportGRPC])
	require.Equal(t, ok[client.TransportGRPC], ok[client.TransportHTTP])
	require.Contains(t, bad[client.TransportGRPC].err, "does not name the client TLS certificate")
	require.Equal(t, bad[client.TransportGRPC], bad[client.TransportHTTP])
}
