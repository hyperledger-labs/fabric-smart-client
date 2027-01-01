/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package client calls views on a node through its view service, over gRPC, HTTP or, inside
// the node itself, directly.
package client

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"io"
	"time"

	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/tracing"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice/viewservicepb"
)

var logger = logging.MustGetLogger()

// Client calls views on a node through its view service. It signs every command with
// SigningIdentity and accepts a response only if it answers the command sent.
type Client struct {
	// Transport reaches the node's view service.
	Transport Transport
	// RandomnessReader is the source of the nonce of every command; NewClient sets
	// crypto/rand.Reader.
	RandomnessReader io.Reader
	// Time returns the timestamp of every command; NewClient sets time.Now.
	Time func() time.Time
	// SigningIdentity signs the commands of CallView and StreamCallView, which name it as
	// their creator.
	SigningIdentity view.SerializableSigner
	tracer          trace.Tracer
}

// NewClient returns a view client for the node described by config. config.Transport
// selects how the client reaches the node (see [TransportType]; empty means TransportGRPC).
// It returns an error if config or config.ConnectionConfig is nil, if the transport is
// unknown, or if the transport cannot be configured.
func NewClient(config *Config, signer view.SerializableSigner, tracerProvider tracing.Provider) (*Client, error) {
	if config == nil {
		return nil, errors.New("missing client config")
	}
	if config.ConnectionConfig == nil {
		return nil, errors.New("missing fsc peer connection config")
	}
	var transport Transport
	switch config.Transport {
	case "", TransportGRPC:
		grpcClient, err := grpcconn.NewClient(config.ConnectionConfig.ClientConfig())
		if err != nil {
			return nil, err
		}
		transport = &grpcTransport{address: config.ConnectionConfig.Address, client: grpcClient}
	case TransportHTTP:
		t, err := newHTTPTransport(config.ConnectionConfig)
		if err != nil {
			return nil, err
		}
		transport = t
	default:
		return nil, errors.Errorf("unknown view client transport [%s]", config.Transport)
	}
	return &Client{
		Transport:        transport,
		RandomnessReader: rand.Reader,
		Time:             time.Now,
		SigningIdentity:  signer,
		tracer:           tracerProvider.Tracer("client", tracing.WithMetricsOpts(tracing.MetricsOpts{})),
	}, nil
}

// CallView calls view fid with input and returns its result. ctx bounds the call, dialing
// included; once it ends, CallView returns an error that wraps the error of ctx and carries its
// gRPC status, whatever the transport (see [Transport]).
//
// The client sends the call once and never retries it, because views are not
// idempotent. If the client cannot connect to the node, the call fails before
// the request is sent and the view does not run. If the call fails after the
// request is sent, for example when the connection drops or ctx ends,
// the view may have run fully or partially, and the caller decides whether
// running it again is safe.
func (s *Client) CallView(ctx context.Context, fid string, input []byte) (any, error) {
	logger.Debugf("Calling view [%s] on input [%s]", fid, string(input))
	sc, err := s.callViewCommand(fid, input)
	if err != nil {
		return nil, err
	}

	ctx, span := s.tracer.Start(ctx, "ViewInvocation", tracing.WithAttributes(tracing.String("fid", fid)), trace.WithSpanKind(trace.SpanKindInternal))
	defer span.End()
	commandResp, err := s.processCommand(ctx, sc)
	if err != nil {
		return nil, errors.Wrapf(err, "failed process command for [%s,%s]", fid, string(input))
	}

	if commandResp.GetCallViewResponse() == nil {
		return nil, errors.New("expected call view response, got nothing")
	}
	return commandResp.GetCallViewResponse().GetResult(), nil
}

// StreamCallView calls view fid with input and returns a stream to communicate with it.
// ctx bounds the whole stream, not only its opening: once ctx ends, every Send, Recv and
// Result of the stream fails as CallView does, so keep ctx alive until Result returns.
//
// The client sends the call once and never retries it, as CallView does.
func (s *Client) StreamCallView(ctx context.Context, fid string, input []byte) (*Stream, error) {
	logger.Debugf("Streaming view call [%s] on input [%s]", fid, string(input))
	sc, err := s.callViewCommand(fid, input)
	if err != nil {
		return nil, err
	}

	closer, scc, err := s.streamCommand(ctx, sc)
	if err != nil {
		return nil, errors.Wrapf(err, "failed stream command for [%s,%s]", fid, string(input))
	}

	return &Stream{scc: scc, closer: closer, sc: sc}, nil
}

// callViewCommand returns the signed command that calls view fid with input.
func (s *Client) callViewCommand(fid string, input []byte) (*viewservicepb.SignedCommand, error) {
	payload := &viewservicepb.Command_CallView{CallView: &viewservicepb.CallView{Fid: fid, Input: input}}
	sc, err := s.CreateSignedCommand(payload, s.SigningIdentity)
	if err != nil {
		return nil, errors.Wrapf(err, "failed creating signed command for [%s,%s]", fid, string(input))
	}
	return sc, nil
}

// processCommand sends sc and returns the decoded response, which must answer sc.
func (s *Client) processCommand(ctx context.Context, sc *viewservicepb.SignedCommand) (*viewservicepb.CommandResponse, error) {
	svc, closer, err := s.Transport.Open(ctx)
	if err != nil {
		return nil, errors.Wrap(err, "failed creating view client")
	}
	defer func() { _ = closer.Close() }()

	logger.Debugf("process command [%s]", logging.SHA256Base64(sc.Command))
	scr, err := svc.ProcessCommand(ctx, sc)
	if err != nil {
		return nil, errors.Wrap(err, "failed view client process command")
	}
	return decodeResponse(sc, scr)
}

// decodeResponse decodes scr, checks that it answers sc, and turns an err response into an
// error wrapping view.ErrViewExecutionFailed. The response signature is not verified: TLS
// authenticates the node.
func decodeResponse(sc *viewservicepb.SignedCommand, scr *viewservicepb.SignedCommandResponse) (*viewservicepb.CommandResponse, error) {
	commandResp := &viewservicepb.CommandResponse{}
	if err := proto.Unmarshal(scr.Response, commandResp); err != nil {
		return nil, errors.Wrap(err, "failed to unmarshal command response")
	}
	// ResponseMarshaler.computeHash in internal/view/viewservice/grpc/server
	// computes CommandHash with the same SHA-256.
	want := sha256.Sum256(sc.Command)
	if !bytes.Equal(commandResp.GetHeader().GetCommandHash(), want[:]) {
		return nil, errors.New("response does not answer the command sent")
	}
	if commandResp.GetErr() != nil {
		return nil, errors.Wrapf(view.ErrViewExecutionFailed, "error from view during process command: %s", commandResp.GetErr().GetMessage())
	}
	return commandResp, nil
}

// streamCommand opens a stream and sends sc on it. The returned closer releases the
// transport once the stream is done.
func (s *Client) streamCommand(ctx context.Context, sc *viewservicepb.SignedCommand) (io.Closer, viewservicepb.ViewService_StreamCommandClient, error) {
	svc, closer, err := s.Transport.Open(ctx)
	if err != nil {
		return nil, nil, errors.Wrap(err, "failed creating view client")
	}
	scc, err := svc.StreamCommand(ctx)
	if err != nil {
		_ = closer.Close()
		return nil, nil, errors.Wrap(err, "failed view client stream command")
	}
	if err := scc.Send(sc); err != nil {
		err = sendFailure(scc, err)
		_ = scc.CloseSend()
		_ = closer.Close()
		return nil, nil, errors.Wrap(err, "failed to send signed command")
	}
	return closer, scc, nil
}

// sendFailure returns why sending the command on scc failed with err. A node that ends the
// stream while the command is sent fails the send without saying why; its reason is the
// status that the next receive returns.
func sendFailure(scc viewservicepb.ViewService_StreamCommandClient, err error) error {
	if _, ok := status.FromError(err); ok {
		return err
	}
	if _, recvErr := scc.Recv(); recvErr != nil {
		if _, ok := status.FromError(recvErr); ok {
			return recvErr
		}
	}
	return err
}

// CreateSignedCommand wraps payload, a *viewservicepb.Command_CallView, in a command whose
// header carries a random nonce, the client's time, the serialized signingIdentity and, if
// the client has a TLS certificate, its hash, and signs the command with signingIdentity. Any
// other payload type returns an error wrapping [viewservice.ErrCommandNotRecognized].
func (s *Client) CreateSignedCommand(payload any, signingIdentity view.SerializableSigner) (*viewservicepb.SignedCommand, error) {
	command, err := commandFromPayload(payload)
	if err != nil {
		return nil, err
	}

	nonce := make([]byte, 32)
	_, err = io.ReadFull(s.RandomnessReader, nonce)
	if err != nil {
		return nil, err
	}

	ts := timestamppb.New(s.Time())
	if err := ts.CheckValid(); err != nil {
		return nil, err
	}

	creator, err := signingIdentity.Serialize()
	if err != nil {
		return nil, err
	}

	// check for client certificate and compute SHA2-256 on certificate if present
	tlsCertHash, err := grpcconn.GetTLSCertHash(s.Transport.Certificate())
	if err != nil {
		return nil, err
	}
	command.Header = &viewservicepb.Header{
		Timestamp:   ts,
		Nonce:       nonce,
		Creator:     creator,
		TlsCertHash: tlsCertHash,
	}

	raw, err := proto.Marshal(command)
	if err != nil {
		return nil, err
	}

	signature, err := signingIdentity.Sign(raw)
	if err != nil {
		return nil, err
	}

	sc := &viewservicepb.SignedCommand{
		Command:   raw,
		Signature: signature,
	}
	return sc, nil
}

func commandFromPayload(payload any) (*viewservicepb.Command, error) {
	switch t := payload.(type) {
	case *viewservicepb.Command_CallView:
		return &viewservicepb.Command{Payload: t}, nil
	default:
		return nil, errors.Wrapf(viewservice.ErrCommandNotRecognized, "command type not recognized: %T", t)
	}
}
