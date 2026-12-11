/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace/noop"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/disabled"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice/viewservicepb"
)

// --- helpers ---

// peerContext builds a gRPC context whose TLS connection carries a client certificate with
// the given raw bytes, verified by the listener when verified is true.
func peerContext(certRaw []byte, verified bool) context.Context {
	leaf := &x509.Certificate{Raw: certRaw}
	state := tls.ConnectionState{PeerCertificates: []*x509.Certificate{leaf}}
	if verified {
		state.VerifiedChains = [][]*x509.Certificate{{leaf}}
	}
	return peer.NewContext(context.Background(), &peer.Peer{AuthInfo: credentials.TLSInfo{State: state}})
}

// certHash returns SHA256 of raw cert bytes, matching the server-side extraction.
func certHash(raw []byte) []byte {
	h := sha256.Sum256(raw)
	return h[:]
}

// buildSignedCommand creates a minimal valid SignedCommand with the given TlsCertHash.
func buildSignedCommand(t *testing.T, tlsCertHash []byte) *viewservicepb.SignedCommand {
	t.Helper()
	return buildSignedCommandAt(t, tlsCertHash, timestamppb.Now())
}

// buildSignedCommandAt creates a minimal SignedCommand with the given TlsCertHash and timestamp.
func buildSignedCommandAt(t *testing.T, tlsCertHash []byte, ts *timestamppb.Timestamp) *viewservicepb.SignedCommand {
	t.Helper()
	cmd := &viewservicepb.Command{
		Header: &viewservicepb.Header{
			Timestamp:   ts,
			Nonce:       []byte("nonce"),
			Creator:     []byte("creator"),
			TlsCertHash: tlsCertHash,
		},
		Payload: &viewservicepb.Command_CallView{
			CallView: &viewservicepb.CallView{Fid: "test"},
		},
	}
	raw, err := proto.Marshal(cmd)
	require.NoError(t, err)
	return &viewservicepb.SignedCommand{Command: raw}
}

// stubMarshaller always returns a non-nil response and never errors. An error payload's
// message is returned as the response bytes.
type stubMarshaller struct{}

func (*stubMarshaller) MarshalCommandResponse(_ []byte, payload any) (*viewservicepb.SignedCommandResponse, error) {
	if e, ok := payload.(*viewservicepb.CommandResponse_Err); ok {
		return &viewservicepb.SignedCommandResponse{Response: []byte(e.Err.GetMessage())}, nil
	}
	return &viewservicepb.SignedCommandResponse{}, nil
}

// fakeStreamServer implements viewservicepb.ViewService_StreamCommandServer for testing.
type fakeStreamServer struct {
	ctx  context.Context
	sent []*viewservicepb.SignedCommandResponse
	sc   *viewservicepb.SignedCommand
}

func (f *fakeStreamServer) Context() context.Context { return f.ctx }

func (f *fakeStreamServer) Send(resp *viewservicepb.SignedCommandResponse) error {
	f.sent = append(f.sent, resp)
	return nil
}

func (f *fakeStreamServer) RecvMsg(m any) error {
	if sc, ok := m.(*viewservicepb.SignedCommand); ok && f.sc != nil {
		sc.Command = f.sc.Command
		sc.Signature = f.sc.Signature
	}
	return nil
}

func (*fakeStreamServer) SendMsg(_ any) error                           { return nil }
func (*fakeStreamServer) SetHeader(metadata.MD) error                   { return nil }
func (*fakeStreamServer) SendHeader(metadata.MD) error                  { return nil }
func (*fakeStreamServer) SetTrailer(metadata.MD)                        {}
func (f *fakeStreamServer) Recv() (*viewservicepb.SignedCommand, error) { return f.sc, nil }

// newTestServer creates a Server wired with a noop tracing provider, YesPolicyChecker and
// BindToVerifiedClientCert.
func newTestServer(t *testing.T) *Server {
	t.Helper()
	srv, err := NewServer(
		&stubMarshaller{},
		YesPolicyChecker{},
		NewMetrics(&disabled.Provider{}),
		noop.NewTracerProvider(),
		BindToVerifiedClientCert,
		time.Minute,
	)
	require.NoError(t, err)
	return srv
}

// countingServer returns a server whose CallView processor and streamer count their
// invocations.
func countingServer(t *testing.T) (*Server, *atomic.Int32) {
	t.Helper()
	srv := newTestServer(t)
	calls := &atomic.Int32{}
	typ := reflect.TypeFor[*viewservicepb.Command_CallView]()
	srv.RegisterProcessor(typ, func(context.Context, *viewservicepb.Command) (any, error) {
		calls.Add(1)
		return nil, nil
	})
	srv.RegisterStreamer(typ, func(*viewservicepb.SignedCommand, *viewservicepb.Command, viewservicepb.ViewService_StreamCommandServer, Marshaller) error {
		calls.Add(1)
		return nil
	})
	return srv, calls
}

func TestNewServer_RejectsNonPositiveTimeWindow(t *testing.T) {
	t.Parallel()
	_, err := NewServer(&stubMarshaller{}, YesPolicyChecker{}, NewMetrics(&disabled.Provider{}), noop.NewTracerProvider(), nil, 0)
	require.EqualError(t, err, "command time window must be positive, got [0s]")
}

func TestProcessCommand_RejectsTimestampOutsideWindow(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		ts      *timestamppb.Timestamp
		wantErr string
	}{
		{name: "missing", ts: nil, wantErr: "valid timestamp is required in header"},
		{name: "too old", ts: timestamppb.New(time.Now().Add(-2 * time.Minute)), wantErr: "away from local time, more than the allowed [1m0s]"},
		{name: "too new", ts: timestamppb.New(time.Now().Add(2 * time.Minute)), wantErr: "away from local time, more than the allowed [1m0s]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv, calls := countingServer(t)
			resp, err := srv.ProcessCommand(context.Background(), buildSignedCommandAt(t, nil, tc.ts))
			require.NoError(t, err)
			require.Contains(t, string(resp.Response), tc.wantErr)
			require.Zero(t, calls.Load())
		})
	}
}

func TestProcessCommand_AcceptsTimestampWithinWindow(t *testing.T) {
	t.Parallel()
	srv, calls := countingServer(t)
	resp, err := srv.ProcessCommand(context.Background(), buildSignedCommandAt(t, nil, timestamppb.New(time.Now().Add(-50*time.Second))))
	require.NoError(t, err)
	require.Empty(t, resp.Response)
	require.Equal(t, int32(1), calls.Load())
}

func TestProcessCommand_RejectsReplay(t *testing.T) {
	t.Parallel()
	srv, calls := countingServer(t)
	sc := buildSignedCommand(t, nil)

	resp, err := srv.ProcessCommand(context.Background(), sc)
	require.NoError(t, err)
	require.Empty(t, resp.Response)

	// The same command with a different signature is still a replay.
	for _, replay := range []*viewservicepb.SignedCommand{sc, {Command: sc.Command, Signature: []byte("other")}} {
		resp, err = srv.ProcessCommand(context.Background(), replay)
		require.NoError(t, err)
		require.Contains(t, string(resp.Response), "command already processed")
	}
	require.Equal(t, int32(1), calls.Load())

	// A new command from the same caller is accepted.
	resp, err = srv.ProcessCommand(context.Background(), buildSignedCommand(t, nil))
	require.NoError(t, err)
	require.Empty(t, resp.Response)
	require.Equal(t, int32(2), calls.Load())
}

func TestProcessCommand_RejectsConcurrentReplays(t *testing.T) {
	t.Parallel()
	srv, calls := countingServer(t)
	sc := buildSignedCommand(t, nil)

	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() {
			_, err := srv.ProcessCommand(context.Background(), sc)
			assert.NoError(t, err)
		})
	}
	wg.Wait()
	require.Equal(t, int32(1), calls.Load())
}

func TestStreamCommand_RejectsReplay(t *testing.T) {
	t.Parallel()
	srv, calls := countingServer(t)
	sc := buildSignedCommand(t, nil)

	require.NoError(t, srv.StreamCommand(&fakeStreamServer{ctx: context.Background(), sc: sc}))

	stream := &fakeStreamServer{ctx: context.Background(), sc: sc}
	require.ErrorContains(t, srv.StreamCommand(stream), "command already processed")
	require.Len(t, stream.sent, 1)
	require.Contains(t, string(stream.sent[0].Response), "command already processed")
	require.Equal(t, int32(1), calls.Load())
}

func TestReplayGuard_ForgetsAfterRetention(t *testing.T) {
	t.Parallel()
	key := func(b byte) [sha256.Size]byte { return [sha256.Size]byte{b} }
	g := &replayGuard{retention: 50 * time.Millisecond, seen: map[[sha256.Size]byte]struct{}{}}
	t0 := time.Now()

	require.True(t, g.accept(key(1), t0))
	require.True(t, g.accept(key(2), t0.Add(20*time.Millisecond)))
	require.False(t, g.accept(key(1), t0.Add(50*time.Millisecond)), "replay at the end of retention")

	// Key 1 is past retention, key 2 is not.
	require.True(t, g.accept(key(3), t0.Add(60*time.Millisecond)))
	require.Len(t, g.seen, 2, "expired prefix not dropped")
	require.Len(t, g.queue, 2, "expired prefix not dropped")
	require.False(t, g.accept(key(2), t0.Add(60*time.Millisecond)), "replay inside retention")
	require.True(t, g.accept(key(1), t0.Add(60*time.Millisecond)), "key accepted again after retention")
}

func TestRejectedRequestsAreCounted(t *testing.T) {
	t.Parallel()
	srv, _ := countingServer(t)
	rejected := &mock.Counter{}
	rejected.WithReturns(rejected)
	srv.metrics = &Metrics{RequestsReceived: srv.metrics.RequestsReceived, RequestsCompleted: srv.metrics.RequestsCompleted, RequestsRejected: rejected}

	_, err := srv.ProcessCommand(context.Background(), buildSignedCommandAt(t, nil, timestamppb.New(time.Now().Add(-2*time.Minute))))
	require.NoError(t, err)
	sc := buildSignedCommand(t, nil)
	for range 2 {
		_, err = srv.ProcessCommand(context.Background(), sc)
		require.NoError(t, err)
	}

	require.Equal(t, 2, rejected.WithCallCount())
	require.Equal(t, []string{"reason", "stale"}, rejected.WithArgsForCall(0))
	require.Equal(t, []string{"reason", "replay"}, rejected.WithArgsForCall(1))
	require.Equal(t, 2, rejected.AddCallCount())
}

// --- TLS binding ---

// A command must name the client TLS certificate of its connection exactly when the listener
// verified that certificate; an unverified or absent certificate binds nothing. The rule is
// the same for unary and streamed commands, and a rejected command never reaches the view.
func TestTLSBinding(t *testing.T) {
	t.Parallel()
	cert := []byte{1, 2, 3}
	const bindErr = "command does not name the client TLS certificate of the connection"
	for _, tc := range []struct {
		name    string
		ctx     context.Context
		hash    []byte
		wantErr bool
	}{
		{name: "verified, named", ctx: peerContext(cert, true), hash: certHash(cert)},
		{name: "verified, unnamed", ctx: peerContext(cert, true), wantErr: true},
		{name: "verified, other certificate named", ctx: peerContext(cert, true), hash: certHash([]byte{9}), wantErr: true},
		{name: "unverified, unnamed", ctx: peerContext(cert, false)},
		{name: "unverified, other certificate named", ctx: peerContext(cert, false), hash: certHash([]byte{9})},
		{name: "no TLS, unnamed", ctx: context.Background()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			srv, calls := countingServer(t)
			resp, err := srv.ProcessCommand(tc.ctx, buildSignedCommand(t, tc.hash))
			require.NoError(t, err)
			stream := &fakeStreamServer{ctx: tc.ctx, sc: buildSignedCommand(t, tc.hash)}
			streamErr := srv.StreamCommand(stream)

			if tc.wantErr {
				require.EqualError(t, streamErr, bindErr)
				require.Equal(t, bindErr, string(resp.Response))
				require.Len(t, stream.sent, 1)
				require.Equal(t, bindErr, string(stream.sent[0].Response))
				require.Zero(t, calls.Load())
				return
			}
			require.NoError(t, streamErr)
			require.Empty(t, resp.Response)
			require.Empty(t, stream.sent)
			require.Equal(t, int32(2), calls.Load())
		})
	}
}

// framesStreamServer delivers sc and then frames, one per RecvMsg.
type framesStreamServer struct {
	fakeStreamServer
	frames []*viewservicepb.CallViewResponse
}

func (f *framesStreamServer) RecvMsg(m any) error {
	if sc, ok := m.(*viewservicepb.SignedCommand); ok {
		sc.Command, sc.Signature = f.sc.Command, f.sc.Signature
		return nil
	}
	m.(*viewservicepb.CallViewResponse).Result = f.frames[0].Result
	f.frames = f.frames[1:]
	return nil
}

func TestMaxMessageSize(t *testing.T) {
	t.Parallel()
	const limit = 128
	const tooLarge = "command exceeds fsc.view.remote.maxMessageSize"
	newServer := func(t *testing.T) (*Server, *atomic.Int32) {
		t.Helper()
		srv, err := NewServer(&stubMarshaller{}, YesPolicyChecker{}, NewMetrics(&disabled.Provider{}),
			noop.NewTracerProvider(), BindToVerifiedClientCert, time.Minute, WithMaxMessageSize(limit))
		require.NoError(t, err)
		calls := &atomic.Int32{}
		typ := reflect.TypeFor[*viewservicepb.Command_CallView]()
		srv.RegisterProcessor(typ, func(context.Context, *viewservicepb.Command) (any, error) {
			calls.Add(1)
			return nil, nil
		})
		srv.RegisterStreamer(typ, func(_ *viewservicepb.SignedCommand, _ *viewservicepb.Command, s viewservicepb.ViewService_StreamCommandServer, _ Marshaller) error {
			calls.Add(1)
			return s.RecvMsg(&viewservicepb.CallViewResponse{})
		})
		return srv, calls
	}
	small := buildSignedCommand(t, nil)
	large := buildSignedCommand(t, bytes.Repeat([]byte{1}, limit))

	t.Run("unary", func(t *testing.T) {
		t.Parallel()
		srv, calls := newServer(t)
		resp, err := srv.ProcessCommand(context.Background(), large)
		require.NoError(t, err)
		require.Equal(t, tooLarge, string(resp.Response))
		resp, err = srv.ProcessCommand(context.Background(), small)
		require.NoError(t, err)
		require.Empty(t, resp.Response)
		require.Equal(t, int32(1), calls.Load())
	})

	t.Run("stream command", func(t *testing.T) {
		t.Parallel()
		srv, calls := newServer(t)
		stream := &framesStreamServer{ctx: context.Background(), sc: large}
		require.EqualError(t, srv.StreamCommand(stream), tooLarge)
		require.Zero(t, calls.Load())
	})

	t.Run("later stream frame", func(t *testing.T) {
		t.Parallel()
		srv, _ := newServer(t)
		stream := &framesStreamServer{
			ctx: context.Background(), sc: small,
			frames: []*viewservicepb.CallViewResponse{{Result: bytes.Repeat([]byte{1}, limit)}},
		}
		require.ErrorContains(t, srv.StreamCommand(stream), tooLarge)
	})
}

// limitedServer returns a server that runs at most limit commands at once. Its CallView
// processor and streamer signal on started and then block until release yields; rejected
// counts every rejection.
func limitedServer(t *testing.T, limit int) (srv *Server, started, release chan struct{}, rejected *mock.Counter) {
	t.Helper()
	srv, err := NewServer(&stubMarshaller{}, YesPolicyChecker{}, NewMetrics(&disabled.Provider{}),
		noop.NewTracerProvider(), BindToVerifiedClientCert, time.Minute, WithMaxConcurrentRequests(limit))
	require.NoError(t, err)
	rejected = &mock.Counter{}
	rejected.WithReturns(rejected)
	srv.metrics.RequestsRejected = rejected
	started, release = make(chan struct{}), make(chan struct{})
	block := func() {
		started <- struct{}{}
		<-release
	}
	typ := reflect.TypeFor[*viewservicepb.Command_CallView]()
	srv.RegisterProcessor(typ, func(context.Context, *viewservicepb.Command) (any, error) {
		block()
		return nil, nil
	})
	srv.RegisterStreamer(typ, func(*viewservicepb.SignedCommand, *viewservicepb.Command, viewservicepb.ViewService_StreamCommandServer, Marshaller) error {
		block()
		return nil
	})
	return srv, started, release, rejected
}

// commandN returns the i-th of a series of distinct commands. Two commands built from the
// same fields are identical, and the second is refused as a replay.
func commandN(t *testing.T, i int) *viewservicepb.SignedCommand {
	t.Helper()
	return buildSignedCommandAt(t, nil, timestamppb.New(time.Now().Add(time.Duration(i)*time.Millisecond)))
}

// process runs ProcessCommand in a goroutine and returns a channel that yields its error.
func process(srv *Server, sc *viewservicepb.SignedCommand) <-chan error {
	done := make(chan error, 1)
	go func() {
		_, err := srv.ProcessCommand(context.Background(), sc)
		done <- err
	}()
	return done
}

// awaitStart waits for a blocked command to start, failing fast instead of at the package timeout.
func awaitStart(t *testing.T, started <-chan struct{}) {
	t.Helper()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("command did not start")
	}
}

func TestMaxConcurrentRequests(t *testing.T) {
	t.Parallel()

	t.Run("over the limit is busy, and runs unchanged once a slot frees", func(t *testing.T) {
		t.Parallel()
		srv, started, release, rejected := limitedServer(t, 2)
		first, second := process(srv, commandN(t, 0)), process(srv, commandN(t, 1))
		<-started
		<-started

		third := commandN(t, 2)
		_, err := srv.ProcessCommand(context.Background(), third)
		require.ErrorIs(t, err, errBusy)
		require.Equal(t, 1, rejected.WithCallCount())
		require.Equal(t, []string{"reason", "busy"}, rejected.WithArgsForCall(0))

		// Release one of the two, whichever takes it, and wait until it has returned.
		release <- struct{}{}
		select {
		case err = <-first:
			first = second
		case err = <-second:
		}
		require.NoError(t, err)
		// A command refused as busy is not recorded as seen, so resending it is no replay.
		retried := process(srv, third)
		awaitStart(t, started)
		close(release)
		require.NoError(t, <-first)
		require.NoError(t, <-retried)
		require.Equal(t, 1, rejected.WithCallCount())
	})

	t.Run("a stream holds its slot until it returns", func(t *testing.T) {
		t.Parallel()
		srv, started, release, _ := limitedServer(t, 1)
		streamDone := make(chan error, 1)
		open := &fakeStreamServer{ctx: context.Background(), sc: commandN(t, 0)}
		go func() { streamDone <- srv.StreamCommand(open) }()
		<-started

		_, err := srv.ProcessCommand(context.Background(), commandN(t, 1))
		require.ErrorIs(t, err, errBusy)
		refused := &fakeStreamServer{ctx: context.Background(), sc: commandN(t, 2)}
		require.ErrorIs(t, srv.StreamCommand(refused), errBusy)
		require.Empty(t, refused.sent, "busy ends the stream with a status, not an error frame")

		release <- struct{}{}
		require.NoError(t, <-streamDone)
		next := process(srv, commandN(t, 3))
		<-started
		close(release)
		require.NoError(t, <-next)
	})

	t.Run("a command the policy refuses takes no slot", func(t *testing.T) {
		t.Parallel()
		srv, started, release, rejected := limitedServer(t, 1)
		running := process(srv, commandN(t, 0))
		<-started

		srv.PolicyChecker = &stubChecker{err: denied()}
		resp, err := srv.ProcessCommand(context.Background(), commandN(t, 1))
		require.NoError(t, err)
		require.Contains(t, string(resp.Response), "not allowed")
		require.Equal(t, 1, rejected.WithCallCount())
		require.Equal(t, []string{"reason", "denied"}, rejected.WithArgsForCall(0))
		close(release)
		require.NoError(t, <-running)
	})

	t.Run("zero is no limit", func(t *testing.T) {
		t.Parallel()
		srv, started, release, rejected := limitedServer(t, 0)
		const n = 8
		done := make([]<-chan error, n)
		for i := range n {
			done[i] = process(srv, commandN(t, i))
		}
		for range n {
			<-started
		}
		close(release)
		for _, d := range done {
			require.NoError(t, <-d)
		}
		require.Zero(t, rejected.WithCallCount())
	})
}
