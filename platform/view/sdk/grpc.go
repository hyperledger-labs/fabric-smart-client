/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk

import (
	"context"
	"strings"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/tlsconfig"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
)

// grpcLogger logs the gRPC server and, at Debug, every call it serves.
var grpcLogger = logging.MustGetLogger("grpc")

const grpcKeepAliveKey = "fsc.grpc.keepalive"

// newGRPCServer is the default grpcServerConstructor: it builds the node's gRPC listener from
// fsc.grpc. The returned server has already bound its listen address.
func newGRPCServer(c driver.ConfigService) (GRPCServer, error) {
	addr, err := grpcconn.ListenAddress(c, "fsc.grpc")
	if err != nil {
		return nil, err
	}
	serverConfig, err := grpcServerConfig(c)
	if err != nil {
		return nil, err
	}
	s, err := grpcconn.NewServer(addr, serverConfig)
	if err != nil {
		return nil, err // an untyped nil, not a nil *grpcconn.Server in the interface
	}
	return s, nil
}

// grpcServerConfig returns the gRPC server configuration read from fsc.grpc, with TLS
// resolved and every configured certificate loaded and validated. It returns an error
// rather than a partially configured server when fsc.grpc.tls does not resolve.
func grpcServerConfig(c driver.ConfigService) (grpcconn.ServerConfig, error) {
	secOpts, err := tlsconfig.ResolveServer(c, "fsc.tls", "fsc.grpc.tls")
	if err != nil {
		return grpcconn.ServerConfig{}, errors.WithMessage(err, "failed resolving fsc.grpc.tls")
	}
	serverConfig := grpcconn.ServerConfig{
		ConnectionTimeout: c.GetDuration("fsc.grpc.connectionTimeout"),
		MaxRecvMsgSize:    c.GetInt("fsc.grpc.maxRecvMsgSize"),
		MaxSendMsgSize:    c.GetInt("fsc.grpc.maxSendMsgSize"),
		SecOpts:           secOpts,
		Logger:            grpcLogger.With("server", "PeerServer"),
		UnaryInterceptors: []grpc.UnaryServerInterceptor{
			unaryLoggingInterceptor(grpcLogger),
		},
		StreamInterceptors: []grpc.StreamServerInterceptor{
			streamLoggingInterceptor(grpcLogger),
		},

		ServerStatsHandler: otelgrpc.NewServerHandler(),
		// The view SDK reports NOT_SERVING while the node drains.
		HealthCheckEnabled: true,
	}
	if c.IsSet(grpcKeepAliveKey) {
		keepAliveConfig := &grpcconn.ServerKeepAliveConfig{}
		if err := c.UnmarshalKey(grpcKeepAliveKey, keepAliveConfig); err != nil {
			return serverConfig, errors.Wrap(err, "error unmarshalling keep alive config")
		}
		serverConfig.KeepAliveConfig = keepAliveConfig
	}
	return serverConfig, nil
}

// unaryLoggingInterceptor logs one line at Debug when a unary call completes, with the
// fields of the call (see streamLoggingInterceptor).
func unaryLoggingInterceptor(logger logging.Logger) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		if !logger.IsEnabledFor(logging.DebugLevel) {
			return handler(ctx, req)
		}
		start := time.Now()
		resp, err := handler(ctx, req)
		logger.Debugw("unary call completed", callFields(ctx, info.FullMethod, start, err)...)
		return resp, err
	}
}

// streamLoggingInterceptor logs one line at Debug when a streaming call completes. The
// line has the fields grpc.service, grpc.method, grpc.code and grpc.call_duration; if
// known, grpc.request_deadline, grpc.peer_address and the TLS client certificate's
// grpc.peer_subject; and, if the call failed, error.
func streamLoggingInterceptor(logger logging.Logger) grpc.StreamServerInterceptor {
	return func(service any, stream grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		if !logger.IsEnabledFor(logging.DebugLevel) {
			return handler(service, stream)
		}
		start := time.Now()
		err := handler(service, stream)
		logger.Debugw("streaming call completed", callFields(stream.Context(), info.FullMethod, start, err)...)
		return err
	}
}

// callFields returns the key/value pairs of a completed call.
func callFields(ctx context.Context, fullMethod string, start time.Time, err error) []any {
	fields := make([]any, 0, 16)
	if parts := strings.Split(fullMethod, "/"); len(parts) == 3 {
		fields = append(fields, "grpc.service", parts[1], "grpc.method", parts[2])
	}
	if deadline, ok := ctx.Deadline(); ok {
		fields = append(fields, "grpc.request_deadline", deadline)
	}
	if p, ok := peer.FromContext(ctx); ok {
		fields = append(fields, "grpc.peer_address", p.Addr.String())
		if ti, ok := p.AuthInfo.(credentials.TLSInfo); ok && len(ti.State.PeerCertificates) > 0 {
			fields = append(fields, "grpc.peer_subject", ti.State.PeerCertificates[0].Subject.String())
		}
	}
	fields = append(fields,
		"grpc.code", status.Code(err).String(),
		"grpc.call_duration", time.Since(start),
	)
	if err != nil {
		// err.Error(), not err: zap would add a stack trace for an error that
		// implements fmt.Formatter.
		fields = append(fields, "error", err.Error())
	}
	return fields
}
