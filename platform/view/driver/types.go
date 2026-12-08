/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package driver defines the types that the view platform shares with the
// platforms built on it: configuration, signers and verifiers, pagination, the
// key, value and transaction types, and the contracts of an SDK and of the
// modules it is built from ([SDK], [Module]).
package driver

type (
	TxID      = string
	BlockNum  = uint64
	TxNum     = uint64
	Namespace = string
	Network   = string
	Channel   = string
)

type PersistenceType string

type NamedDriver[D any] struct {
	Name   PersistenceType
	Driver D
}
