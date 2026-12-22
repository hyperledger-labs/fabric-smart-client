/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"context"
)

// ProcessTransaction is the transaction a Processor processes.
//
// Implemented by FSC only; methods may be added in minor releases.
type ProcessTransaction interface {
	// Network returns the name of the transaction's network.
	Network() string
	// Channel returns the name of the transaction's channel.
	Channel() string
	// ID returns the transaction ID.
	ID() string
	// FunctionAndParameters returns the chaincode function and its arguments as strings.
	// For a transaction read from a committed block both can be empty: Fabric's committer
	// does not require the invocation spec to name a function. On Chaguar such a
	// transaction carries no function: it reports "init" if the transaction reads a
	// key containing "initialized", and an empty function otherwise, never with
	// parameters.
	FunctionAndParameters() (string, []string)
}

// Request identifies what a Processor is asked to process.
//
// Implemented by FSC only; methods may be added in minor releases.
type Request interface {
	// ID returns the ID of the transaction to process.
	ID() string
}

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/fabric/mock/processor.go -fake-name Processor . Processor

// Processor processes the read-write set of a transaction in one namespace.
type Processor interface {
	// Process processes rws, the read-write set of tx, in the namespace ns.
	Process(ctx context.Context, req Request, tx ProcessTransaction, rws RWSet, ns string) error
}

// ProcessorManager runs the Processors registered for a namespace on the
// transactions of a channel.
//
// Implemented by FSC only; methods may be added in minor releases.
type ProcessorManager interface {
	// AddProcessor registers processor for the namespace ns, replacing any
	// processor registered for it before.
	AddProcessor(ns string, processor Processor) error
	// SetDefaultProcessor sets the processor of the namespaces that have no
	// processor of their own.
	SetDefaultProcessor(processor Processor) error
}
