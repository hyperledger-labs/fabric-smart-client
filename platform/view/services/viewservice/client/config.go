/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package client

import (
	"encoding/json"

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
