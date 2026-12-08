/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package server builds the node's gRPC listener from its configuration.
package server

import (
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"google.golang.org/grpc"

	glogging "github.com/hyperledger-labs/fabric-smart-client/internal/view/services/grpc/logging"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/tlsconfig"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	viewgrpc "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpc"
)

const keepAliveKey = "fsc.grpc.keepalive"

// New builds the node's gRPC listener from fsc.grpc. The returned server has already bound
// its listen address.
func New(c driver.ConfigService) (*viewgrpc.GRPCServer, error) {
	addr, err := tlsconfig.ListenAddress(c, "fsc.grpc")
	if err != nil {
		return nil, err
	}
	serverConfig, err := NewServerConfig(c)
	if err != nil {
		return nil, err
	}
	return viewgrpc.NewGRPCServer(addr, serverConfig)
}

// NewServerConfig returns the gRPC server configuration read from fsc.grpc, with TLS
// resolved and every configured certificate loaded and validated. It returns an error
// rather than a partially configured server when fsc.grpc.tls does not resolve.
func NewServerConfig(c driver.ConfigService) (viewgrpc.ServerConfig, error) {
	secOpts, err := tlsconfig.ResolveServer(c, "fsc.tls", "fsc.grpc.tls")
	if err != nil {
		return viewgrpc.ServerConfig{}, errors.WithMessage(err, "failed resolving fsc.grpc.tls")
	}
	serverConfig := viewgrpc.ServerConfig{
		ConnectionTimeout: c.GetDuration("fsc.grpc.connectionTimeout"),
		MaxRecvMsgSize:    c.GetInt("fsc.grpc.maxRecvMsgSize"),
		MaxSendMsgSize:    c.GetInt("fsc.grpc.maxSendMsgSize"),
		SecOpts:           secOpts,
		Logger:            logging.MustGetLogger().With("server", "PeerServer"),
		UnaryInterceptors: []grpc.UnaryServerInterceptor{
			glogging.UnaryServerInterceptor(logging.MustGetLogger()),
		},
		StreamInterceptors: []grpc.StreamServerInterceptor{
			glogging.StreamServerInterceptor(logging.MustGetLogger()),
		},

		ServerStatsHandler: otelgrpc.NewServerHandler(),
		// The view SDK reports NOT_SERVING while the node drains.
		HealthCheckEnabled: true,
	}
	if c.IsSet(keepAliveKey) {
		keepAliveConfig := &viewgrpc.ServerKeepAliveConfig{}
		if err := c.UnmarshalKey(keepAliveKey, keepAliveConfig); err != nil {
			return serverConfig, errors.Wrap(err, "error unmarshalling keep alive config")
		}
		serverConfig.KeepAliveConfig = keepAliveConfig
	}
	return serverConfig, nil
}
