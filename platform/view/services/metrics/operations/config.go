/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package operations

import (
	"fmt"
	"strconv"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/tlsconfig"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	viewgrpc "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpc"
)

var logger = logging.MustGetLogger()

// ResolveListener returns fsc.metrics.address and the resolved fsc.metrics.tls, or an empty
// address when the operations endpoints share the fsc.web listener. A fsc.metrics.tls block
// without an address is an error rather than a warning: the shared listener cannot honour it,
// and the configuration would be claiming transport security it does not have.
func ResolveListener(c driver.ConfigService) (string, viewgrpc.SecureOptions, error) {
	addr := c.GetString("fsc.metrics.address")
	if addr == "" {
		if _, ok := c.RawSubtree("fsc.metrics.tls"); ok {
			return "", viewgrpc.SecureOptions{}, errors.New(
				"fsc.metrics.tls has no effect without fsc.metrics.address: the operations " +
					"endpoints share the fsc.web listener and its TLS. Set fsc.metrics.address " +
					"to give them a listener of their own, or remove fsc.metrics.tls")
		}
		return "", viewgrpc.SecureOptions{}, nil
	}
	tlsOpts, err := tlsconfig.ResolveServer(c, "fsc.tls", "fsc.metrics.tls")
	if err != nil {
		return "", viewgrpc.SecureOptions{}, errors.WithMessage(err, "failed resolving fsc.metrics.tls")
	}
	return addr, tlsOpts, nil
}

// NewOptionsFromConfig returns the options of the operations system read from fsc.metrics,
// and logs the warning [ClientAuth] returns, if any.
//
// fsc.metrics.clientAuthRequired is deliberately separate from any listener's TLS: it demands
// a verified client certificate on /metrics and /logspec specifically, which is stricter than
// the listener may be. NWO relies on exactly that — its web listener verifies a client
// certificate only if one is offered, while scraping metrics requires one. The key defaults
// to true, because /logspec changes the process-wide log spec; only an explicit false
// serves the endpoints without a certificate.
func NewOptionsFromConfig(c driver.ConfigService) (*Options, error) {
	requireClientCert, warning, err := ClientAuth(c)
	if err != nil {
		return nil, err
	}
	if warning != "" {
		logger.Warn(warning)
	}
	return &Options{
		Metrics:           MetricsOptions{Provider: c.GetString("fsc.metrics.provider")},
		Version:           "1.0.0",
		Logger:            logging.MustGetLogger().With("server", "MetricsServer"),
		RequireClientCert: requireClientCert,
	}, nil
}

// ClientAuth resolves fsc.metrics.clientAuthRequired, true when absent, and returns the
// warning [NewOptionsFromConfig] logs, empty when there is none. A value strconv.ParseBool
// rejects, including null, is an error, so a typo cannot disable the check. When the listener
// serving the operations endpoints never requests a client certificate, they reject every
// request: an explicit true is then an error, and a defaulted one is returned with a warning
// so the node still starts with the endpoints closed.
func ClientAuth(c driver.ConfigService) (required bool, warning string, err error) {
	const clientAuthKey = "fsc.metrics.clientAuthRequired"
	explicit := c.IsSet(clientAuthKey)
	if explicit {
		require, err := strconv.ParseBool(c.GetString(clientAuthKey))
		if err != nil {
			return false, "", errors.Wrapf(err, "invalid %s", clientAuthKey)
		}
		if !require {
			return false, "", nil
		}
	}
	key, asks, err := listenerAsksForCert(c)
	if err != nil || asks {
		return true, "", err
	}
	endpoints := "/logspec"
	if c.GetString("fsc.metrics.provider") == "prometheus" {
		endpoints = "/metrics and /logspec"
	}
	const remedy = "Enable TLS with clientRootCAs on it, or set " + clientAuthKey + " to false"
	if explicit {
		return false, "", errors.Errorf("%s is true, but the %s listener never requests a client "+
			"certificate, so %s would reject every request. %s", clientAuthKey, key, endpoints, remedy)
	}
	return true, fmt.Sprintf("%s defaults to true, but the %s listener never requests a client "+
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
	key := "fsc.metrics.tls"
	if addr == "" {
		if !c.GetBool("fsc.web.enabled") {
			return "", true, nil
		}
		key = "fsc.web.tls"
		if tlsOpts, err = tlsconfig.ResolveServer(c, "fsc.tls", key); err != nil {
			return "", false, errors.WithMessagef(err, "failed resolving %s", key)
		}
	}
	// Client root CAs are what make the listener request a certificate; clientAuthRequired
	// without them is already rejected when the TLS block is resolved.
	return key, tlsOpts.UseTLS && len(tlsOpts.ClientRootCAs) > 0, nil
}
