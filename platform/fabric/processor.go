/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fabric

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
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
	Process(ctx context.Context, req Request, tx ProcessTransaction, rws *RWSet, ns string) error
}

type ProcessorManager struct {
	pm driver.ProcessorManager
}

func (pm *ProcessorManager) AddProcessor(ns string, p Processor) error {
	return pm.pm.AddProcessor(ns, &processor{p: p})
}

func (pm *ProcessorManager) SetDefaultProcessor(p Processor) error {
	return pm.pm.SetDefaultProcessor(&processor{p: p})
}

func (pm *ProcessorManager) AddChannelProcessor(channel, ns string, p Processor) error {
	return pm.pm.AddChannelProcessor(channel, ns, &processor{p: p})
}

type processor struct {
	p Processor
}

func (p *processor) Process(ctx context.Context, req driver.Request, tx driver.ProcessTransaction, r driver.RWSet, ns string) error {
	return p.p.Process(ctx,
		&request{Request: req},
		&transaction{ProcessTransaction: tx},
		NewRWSet(r),
		ns,
	)
}

type request struct {
	driver.Request
}

type transaction struct {
	driver.ProcessTransaction
}
