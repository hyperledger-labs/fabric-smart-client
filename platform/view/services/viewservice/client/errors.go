/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package client

import (
	"context"
	"io"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice/viewservicepb"
)

// contextError is the error of a call whose context ended. It wraps the context's error and
// carries its gRPC status, so both errors.Is and status.Code recognize it.
type contextError struct {
	err error
}

func (e *contextError) Error() string              { return e.GRPCStatus().Err().Error() }
func (e *contextError) Unwrap() error              { return e.err }
func (e *contextError) GRPCStatus() *status.Status { return status.FromContextError(e.err) }

// contextErr returns a contextError if ctx has ended, nil otherwise. A ctx past its deadline
// counts as ended even if its timer has yet to fire: a socket deadline derived from ctx can
// expire just before it.
func contextErr(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return &contextError{err: err}
	}
	if d, ok := ctx.Deadline(); ok && !time.Now().Before(d) {
		return &contextError{err: context.DeadlineExceeded}
	}
	return nil
}

// orContextErr returns err, or the contextError of ctx if err is not nil and ctx has ended.
func orContextErr(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	if ctxErr := contextErr(ctx); ctxErr != nil {
		return ctxErr
	}
	return err
}

// orContextStatus is orContextErr for an error of gRPC: it replaces err only if its status is
// one that gRPC reports for an ended context, so a status the node answered with is kept.
func orContextStatus(ctx context.Context, err error) error {
	switch status.Code(err) {
	case codes.Canceled, codes.DeadlineExceeded:
		return orContextErr(ctx, err)
	}
	return err
}

// grpcClient is a viewservicepb.ViewServiceClient that reports an ended context as a
// contextError.
type grpcClient struct {
	viewservicepb.ViewServiceClient
}

func (c grpcClient) ProcessCommand(ctx context.Context, sc *viewservicepb.SignedCommand, opts ...grpc.CallOption) (*viewservicepb.SignedCommandResponse, error) {
	scr, err := c.ViewServiceClient.ProcessCommand(ctx, sc, opts...)
	return scr, orContextStatus(ctx, err)
}

func (c grpcClient) StreamCommand(ctx context.Context, opts ...grpc.CallOption) (viewservicepb.ViewService_StreamCommandClient, error) {
	scc, err := c.ViewServiceClient.StreamCommand(ctx, opts...)
	if err != nil {
		return nil, orContextStatus(ctx, err)
	}
	return grpcCommandClient{ViewService_StreamCommandClient: scc, ctx: ctx}, nil
}

// grpcCommandClient is the stream of a grpcClient; ctx is the context it was opened with.
type grpcCommandClient struct {
	viewservicepb.ViewService_StreamCommandClient
	ctx context.Context
}

func (c grpcCommandClient) Send(m *viewservicepb.SignedCommand) error {
	return c.sendErr(c.ViewService_StreamCommandClient.Send(m))
}

func (c grpcCommandClient) SendMsg(m any) error {
	return c.sendErr(c.ViewService_StreamCommandClient.SendMsg(m))
}

func (c grpcCommandClient) Recv() (*viewservicepb.SignedCommandResponse, error) {
	scr, err := c.ViewService_StreamCommandClient.Recv()
	return scr, orContextStatus(c.ctx, err)
}

func (c grpcCommandClient) RecvMsg(m any) error {
	return orContextStatus(c.ctx, c.ViewService_StreamCommandClient.RecvMsg(m))
}

// sendErr maps the error of a send. gRPC fails a send on a stream that has ended, for
// whatever reason, with io.EOF.
func (c grpcCommandClient) sendErr(err error) error {
	if errors.Is(err, io.EOF) {
		return orContextErr(c.ctx, err)
	}
	return orContextStatus(c.ctx, err)
}
