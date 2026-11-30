/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package evm is the root of a go-ethereum-free EVM client, copied for the FSC
// IOU-on-EVM demo.
//
// It has three subpackages: client (the JSON-RPC client and EIP-1559
// transaction signing), crypto (Keccak256) and eip712 (the EIP-712 domain,
// digest and secp256k1 signer used to authorize contract calls). Nothing
// here depends on go-ethereum, whose license is a hard blocker for this
// project; the Ethereum primitives are reimplemented locally.
//
// The code is copied from Panurus x/token/services/network/evm at
// f144b2b7f044dd0e6aa745b08cbc6569975bbb02, with the statedelta-specific parts
// and the client methods this demo does not call removed: this demo signs its
// own typed structs rather than a Token SDK StateDelta.
package evm
