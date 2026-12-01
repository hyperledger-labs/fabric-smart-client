/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package examples

import "github.com/hyperledger-labs/fabric-smart-client/integration"

// The port ranges of the demos, one integration.PortsPerSuite apart from
// integration.ExamplesBasePort. A new demo appends its range.
const (
	// AuctionPort is the port range of the auction demo.
	AuctionPort = integration.ExamplesBasePort + integration.PortsPerSuite*iota
	// TicketsPort is the port range of the ticket booking demo.
	TicketsPort
	// TlogPort is the port range of the transparency log demo.
	TlogPort
	// EVMIOUPort is the port range of the IOU example on EVM networks.
	EVMIOUPort
	// TradingPort is the port range of the trading demo.
	TradingPort
	// ChatPort is the port range of the chat demo.
	ChatPort
	// AssetTransferPort is the port range of the asset transfer example.
	AssetTransferPort
	// SignedPingPongPort is the port range of the signed ping pong demo.
	SignedPingPongPort
)
