/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

type ProcessTransaction interface {
	Network() string
	Channel() string
	ID() string
	// FunctionAndParameters returns the chaincode function and its arguments as strings.
	// For a transaction read from a committed block both can be empty: Fabric's committer
	// does not require the invocation spec to name a function.
	FunctionAndParameters() (string, []string)
}

type Request interface {
	ID() string
}

type Processor interface {
	Process(ctx context.Context, req Request, tx ProcessTransaction, rws RWSet, ns string) error
}

type ProcessorManager interface {
	AddProcessor(ns string, processor Processor) error
	SetDefaultProcessor(processor Processor) error
	AddChannelProcessor(channel, ns string, processor Processor) error
	ProcessByID(ctx context.Context, channel string, txid driver.TxID) error
}
