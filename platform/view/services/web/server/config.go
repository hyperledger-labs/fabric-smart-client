/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package server

import (
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/tlsconfig"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
)

// NewFromConfig builds the node's web listener from fsc.web. It returns an error when
// fsc.web.address is empty or not host:port, or when fsc.web.tls does not resolve: a listener
// is never returned with weaker TLS than the configuration describes.
func NewFromConfig(c driver.ConfigService) (*Server, error) {
	addr, err := grpcconn.ListenAddress(c, "fsc.web")
	if err != nil {
		return nil, err
	}
	tlsOpts, err := tlsconfig.ResolveServer(c, "fsc.tls", "fsc.web.tls")
	if err != nil {
		return nil, errors.WithMessage(err, "failed resolving fsc.web.tls")
	}
	logger.Infof("web listener TLS: enabled=%v clientAuth=%v clientRootCAs=%d",
		tlsOpts.UseTLS, tlsOpts.RequireClientCert, len(tlsOpts.ClientRootCAs))
	return NewServer(Options{ListenAddress: addr, TLS: tlsOpts}), nil
}
