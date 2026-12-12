/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package server

import (
	"context"
	"encoding/json"
	"reflect"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice/viewservicepb"
)

// ErrViewTimedOut is the error a view call ends with when the view outlives the view
// service's timeout. Its text is fixed, so a client sees the same message on every transport
// and nothing of the view's own error.
var ErrViewTimedOut = errors.New("view execution timed out")

// ErrAbortedByShutdown is the gRPC Aborted status a view call ends with when the node's
// shutdown cancelled the view. The view may have had effects before it was cancelled, such as
// a submitted transaction that still commits, so the client checks its outcome rather than
// retrying it.
var ErrAbortedByShutdown = status.Error(codes.Aborted, viewservicepb.AbortedByShutdownMessage)

type viewHandler struct {
	viewManager ViewManager
	timeout     time.Duration
}

// tracker is implemented by a view manager that counts running views, so that a draining node
// waits for the views the view service runs in a context of their own.
type tracker interface {
	Track() (done func())
}

// InstallViewHandler registers the CallView command on server: as a unary processor, which
// runs the view and returns its result, and as a streamer, which also lets the view exchange
// messages with the client over the stream (see [Stream]). Both bound the view's context by
// timeout, and a view still running when it expires ends with [ErrViewTimedOut]; a
// non-positive timeout imposes no bound. Views must observe their context for the timeout to
// take effect; a streamed view blocked in [Stream.Recv] waits for the client regardless.
func InstallViewHandler(viewManager ViewManager, server Service, timeout time.Duration) {
	fh := &viewHandler{viewManager: viewManager, timeout: timeout}
	server.RegisterProcessor(reflect.TypeFor[*viewservicepb.Command_CallView](), fh.callView)
	server.RegisterStreamer(reflect.TypeFor[*viewservicepb.Command_CallView](), fh.streamCallView)
}

func (s *viewHandler) callView(ctx context.Context, command *viewservicepb.Command) (any, error) {
	payload, ok := command.Payload.(*viewservicepb.Command_CallView)
	if !ok {
		return nil, errors.Errorf("unexpected command payload type [%T]", command.Payload)
	}
	callView := payload.CallView
	fid := callView.Fid
	input := callView.Input
	logger.DebugfContext(ctx, "Call view [%s] on input [%v]", fid, string(input))

	f, err := s.viewManager.NewView(fid, input)
	if err != nil {
		return nil, errors.Wrapf(viewservice.ErrViewInstantiationFailed, "failed instantiating view [%s]: %v", fid, err)
	}
	logger.DebugfContext(ctx, "Initiate new view")
	ctx, cancel := s.withTimeout(ctx)
	defer cancel()
	result, err := s.viewManager.InitiateView(ctx, f)
	if err != nil {
		return nil, viewErr(ctx, fid, err)
	}
	raw, ok := result.([]byte)
	if !ok {
		raw, err = json.Marshal(result)
		if err != nil {
			return nil, errors.Errorf("failed marshalling result produced by view [%s], err [%s]", fid, err)
		}
	}

	logger.Debugf("Finished call view [%s] on input [%v]", fid, string(input))
	return &viewservicepb.CommandResponse_CallViewResponse{CallViewResponse: &viewservicepb.CallViewResponse{
		Result: raw,
	}}, nil
}

func (s *viewHandler) streamCallView(sc *viewservicepb.SignedCommand, command *viewservicepb.Command, commandServer viewservicepb.ViewService_StreamCommandServer, marshaller Marshaller) error {
	payload, ok := command.Payload.(*viewservicepb.Command_CallView)
	if !ok {
		return errors.Errorf("unexpected command payload type [%T]", command.Payload)
	}
	callView := payload.CallView

	fid := callView.Fid
	input := callView.Input
	logger.Debugf("Stream call view [%s] on input [%v]", fid, string(input))

	f, err := s.viewManager.NewView(fid, input)
	if err != nil {
		return errors.Wrapf(viewservice.ErrViewInstantiationFailed, "failed instantiating view [%s]: %v", fid, err)
	}
	if t, ok := s.viewManager.(tracker); ok {
		defer t.Track()()
	}
	ctx, cancel := s.withTimeout(commandServer.Context())
	defer cancel()
	viewCtx, err := s.viewManager.InitiateContext(ctx, f)
	if err != nil {
		return errors.Wrapf(view.ErrViewExecutionFailed, "failed running view [%s]: %v", fid, err)
	}
	mutable, ok := viewCtx.(view.MutableContext)
	if !ok {
		s.viewManager.DeleteContext(viewCtx.ID())
		return errors.New("expected a mutable context")
	}
	if err := mutable.PutService(&Stream{scs: commandServer}); err != nil {
		s.viewManager.DeleteContext(viewCtx.ID())
		return errors.Wrap(err, "failed registering stream command server")
	}

	result, err := viewCtx.RunView(f)
	if err != nil {
		if errors.Is(context.Cause(viewCtx.Context()), view.ErrCancelledByShutdown) { //nolint:contextcheck // the view's own context carries the shutdown cause
			err = view.ErrCancelledByShutdown
		}
		s.viewManager.DeleteContext(viewCtx.ID())
		return viewErr(ctx, fid, err)
	}
	defer s.viewManager.DeleteContext(viewCtx.ID())
	raw, ok := result.([]byte)
	if !ok {
		raw, err = json.Marshal(result)
		if err != nil {
			return errors.Errorf("failed marshalling result produced by view [%s], err [%s]", fid, err)
		}
	}
	logger.Debugf("Finished stream call view [%s] on input [%v]", fid, string(input))
	logger.Debugf("Preparing response")
	cr, err := marshaller.MarshalCommandResponse(
		sc.Command,
		&viewservicepb.CommandResponse_CallViewResponse{CallViewResponse: &viewservicepb.CallViewResponse{
			Result: raw,
		}},
	)
	if err != nil {
		return errors.Wrapf(err, "failed to marshal command response for [%s]", fid)
	}
	logger.Debugf("Done with err [%s]", err)
	return commandServer.Send(cr)
}

// withTimeout bounds ctx by the view timeout; a non-positive timeout imposes none.
func (s *viewHandler) withTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	if s.timeout <= 0 {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, s.timeout)
}

// viewErr maps a failure of view fid to the error returned to the client. The expiry of
// ctx's deadline (the view timeout, or an earlier deadline the client set) is a timeout; a
// view that fails with a deadline error of its own while ctx is live reports that failure.
//
// A view the node's shutdown cancelled (viewapi.ErrCancelledByShutdown) is ErrAbortedByShutdown,
// which the server returns as a gRPC Aborted status rather than an error response.
func viewErr(ctx context.Context, fid string, err error) error {
	if errors.Is(err, view.ErrCancelledByShutdown) {
		return ErrAbortedByShutdown
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return ErrViewTimedOut
	}
	return errors.Wrapf(view.ErrViewExecutionFailed, "failed running view [%s]: %v", fid, err)
}

type Stream struct {
	scs viewservicepb.ViewService_StreamCommandServer
}

func (c *Stream) Send(m any) error {
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	s := &viewservicepb.CallViewResponse{
		Result: raw,
	}
	return c.SendProtoMsg(s)
}

func (c *Stream) Recv(m any) error {
	s := &viewservicepb.CallViewResponse{}
	if err := c.RecvProtoMsg(s); err != nil {
		return err
	}
	return json.Unmarshal(s.Result, m)
}

func (c *Stream) SendProtoMsg(m any) error {
	return c.scs.SendMsg(m)
}

func (c *Stream) RecvProtoMsg(m any) error {
	return c.scs.RecvMsg(m)
}
