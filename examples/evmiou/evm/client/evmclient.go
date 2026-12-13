/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Copied from Panurus x/token/services/network/evm/client/evmclient.go at f144b2b7f044dd0e6aa745b08cbc6569975bbb02, modified.

package client

import (
	"context"
	"math/big"
)

//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/evmclient.go -fake-name EVMClient . EVMClient

// Block tags for state-reading calls. They live here, in the package every other one depends on, so
// there is a single source of truth: every caller must read at the same tag, or they would validate
// against different views of the chain.
const (
	// BlockTagFinalized is the PoS finalized tag, the default everywhere: reading at it removes reorg
	// handling from v1.
	BlockTagFinalized = "finalized"
	// BlockTagSafe is the weaker "safe head" tag, available for deployments that accept reorg risk in
	// exchange for lower latency.
	BlockTagSafe = "safe"
	// BlockTagLatest is the chain head; it offers no reorg protection and is intended for local
	// development against an instant-mining node.
	BlockTagLatest = "latest"
)

// Receipt is the subset of an Ethereum transaction receipt the driver needs.
type Receipt struct {
	TxHash      Hash
	BlockNumber *uint64 // nil until the transaction is mined
	Status      uint64  // 1 = success, 0 = reverted
	// ContractAddress is set when the transaction deployed a contract, nil otherwise.
	ContractAddress *Address
}

// GasFees carries the EIP-1559 fee parameters suggested by the node.
type GasFees struct {
	MaxFeePerGas         *big.Int
	MaxPriorityFeePerGas *big.Int
}

// CallMsg describes a read-only call or a gas estimation request.
type CallMsg struct {
	From  *Address
	To    *Address
	Data  []byte
	Value *big.Int
}

// EVMClient abstracts the JSON-RPC surface the network driver depends on. It is intentionally
// minimal and backend-agnostic so the driver works against any EVM node, including the
// Chaguar EVM gateway (https://github.com/Chaguar/evm).
// State-reading calls take an explicit block tag (for example "finalized") so callers control the
// consistency/finality of the data they read.
type EVMClient interface {
	// ChainID returns the chain ID reported by the node.
	ChainID(ctx context.Context) (*big.Int, error)
	// Ping checks that the node is reachable.
	Ping(ctx context.Context) error

	// Call performs a read-only contract call at the given block tag and returns the raw result.
	Call(ctx context.Context, to Address, data []byte, blockTag string) ([]byte, error)

	// PendingNonceAt returns the next nonce for account including pending transactions.
	PendingNonceAt(ctx context.Context, account Address) (uint64, error)
	// EstimateGas estimates the gas needed to execute msg.
	EstimateGas(ctx context.Context, msg CallMsg) (uint64, error)
	// SuggestGasFees returns the node's suggested EIP-1559 fees.
	SuggestGasFees(ctx context.Context) (GasFees, error)

	// SendRawTransaction submits a signed, RLP-encoded transaction and returns its hash.
	SendRawTransaction(ctx context.Context, rawTx []byte) (Hash, error)
	// GetTransactionReceipt returns the receipt for txHash, or (nil, nil) if not yet mined.
	GetTransactionReceipt(ctx context.Context, txHash Hash) (*Receipt, error)
}
