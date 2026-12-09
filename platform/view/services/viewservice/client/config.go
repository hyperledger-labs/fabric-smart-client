/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package client

import (
	"encoding/json"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
)

// Config aggregates configuration of the view service client.
type Config struct {
	ID               string
	ConnectionConfig *grpcconn.ConnectionConfig
	// Transport selects how the client reaches the node; empty means TransportGRPC.
	Transport TransportType `json:",omitempty"`
}

// ToJSON returns the JSON representation of the config.
func (config *Config) ToJSON() ([]byte, error) {
	return json.Marshal(config)
}

// ValidateClientConfig validates the given client config. It returns an
// error if config.ConnectionConfig is nil, if the peer address is missing, or
// if TLS is enabled without trust anchors resolved.
func ValidateClientConfig(config Config) error {
	if config.ConnectionConfig == nil {
		return errors.New("missing fsc peer connection config")
	}
	if config.ConnectionConfig.Address == "" {
		return errors.New("missing fsc peer address")
	}
	// A TLS-enabled connection with no trust anchor could never verify the server. The
	// anchors are already loaded by this point, so this checks the resolved pool.
	if config.ConnectionConfig.TLS.UseTLS && len(config.ConnectionConfig.TLS.ServerRootCAs) == 0 {
		return errors.New("missing fsc peer TLS root certificates")
	}

	return nil
}
