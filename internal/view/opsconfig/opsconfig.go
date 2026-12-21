/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package opsconfig resolves the listener and the client-certificate requirement of the
// operations endpoints (fsc.metrics) from a node's configuration.
package opsconfig

import (
	"fmt"
	"strconv"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/tlsconfig"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
	web "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/web/server"
)

// ResolveListener returns fsc.metrics.address and the resolved fsc.metrics.tls, or an empty
// address when the operations endpoints share the fsc.web listener. An fsc.metrics.tls block
// without an address is an error rather than a warning: the shared listener cannot honour it,
// and the configuration would be claiming transport security it does not have.
func ResolveListener(c driver.ConfigService) (string, grpcconn.SecureOptions, error) {
	addr := c.GetString("fsc.metrics.address")
	if addr == "" {
		if _, ok := c.RawSubtree(tlsconfig.MetricsKey); ok {
			return "", grpcconn.SecureOptions{}, errors.New(
				"fsc.metrics.tls has no effect without fsc.metrics.address: the operations " +
					"endpoints share the fsc.web listener and its TLS. Set fsc.metrics.address " +
					"to give them a listener of their own, or remove fsc.metrics.tls")
		}
		return "", grpcconn.SecureOptions{}, nil
	}
	tlsOpts, err := tlsconfig.ResolveServer(c, tlsconfig.MetricsKey)
	if err != nil {
		return "", grpcconn.SecureOptions{}, errors.WithMessage(err, "failed resolving fsc.metrics.tls")
	}
	return addr, tlsOpts, nil
}

// ResolveClientAuth resolves fsc.metrics.clientAuthRequired, required when absent, and returns the
// warning the node logs, empty when there is none. A value strconv.ParseBool rejects, including
// null, is an error, so a typo cannot disable the check. When the listener serving the operations
// endpoints never requests a client certificate, they reject every request: an explicit true is
// then an error, and a defaulted one is returned with a warning so the node still starts with the
// endpoints closed.
func ResolveClientAuth(c driver.ConfigService) (auth web.ClientAuth, warning string, err error) {
	const clientAuthKey = "fsc.metrics.clientAuthRequired"
	explicit := c.IsSet(clientAuthKey)
	if explicit {
		require, err := strconv.ParseBool(c.GetString(clientAuthKey))
		if err != nil {
			return web.NoClientAuth, "", errors.Wrapf(err, "invalid %s", clientAuthKey)
		}
		if !require {
			return web.NoClientAuth, "", nil
		}
	}
	key, asks, err := listenerAsksForCert(c)
	if err != nil || asks {
		return web.RequireClientCert, "", err
	}
	endpoints := "/logspec"
	if c.GetString("fsc.metrics.provider") == "prometheus" {
		endpoints = "/metrics and /logspec"
	}
	const remedy = "Enable TLS with clientRootCAs on it, or set " + clientAuthKey + " to false"
	if explicit {
		return web.NoClientAuth, "", errors.Errorf("%s is true, but the %s listener never requests a client "+
			"certificate, so %s would reject every request. %s", clientAuthKey, key, endpoints, remedy)
	}
	return web.RequireClientCert, fmt.Sprintf("%s defaults to true, but the %s listener never requests a client "+
		"certificate, so %s will reject every request. %s", clientAuthKey, key, endpoints, remedy), nil
}

// listenerAsksForCert reports whether the listener serving the operations endpoints requests
// a client certificate, and names its TLS key. That listener is the one of
// fsc.metrics.address when set, the fsc.web listener otherwise; with neither, no listener
// serves the endpoints and there is nothing to report.
func listenerAsksForCert(c driver.ConfigService) (string, bool, error) {
	addr, tlsOpts, err := ResolveListener(c)
	if err != nil {
		return "", false, err
	}
	key := tlsconfig.MetricsKey
	if addr == "" {
		if !c.GetBool("fsc.web.enabled") {
			return "", true, nil
		}
		key = tlsconfig.WebKey
		if tlsOpts, err = tlsconfig.ResolveServer(c, key); err != nil {
			return "", false, errors.WithMessagef(err, "failed resolving %s", key)
		}
	}
	// Client root CAs are what make the listener request a certificate; clientAuthRequired
	// without them is already rejected when the TLS block is resolved.
	return key, tlsOpts.UseTLS && len(tlsOpts.ClientRootCAs) > 0, nil
}
