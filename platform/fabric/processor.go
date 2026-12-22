/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fabric

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

// Processor processes the transactions of a namespace. It is the view-facing
// form of driver.Processor: it receives the [RWSet] wrapper instead of a
// driver.RWSet, and [ProcessorManager] adapts it to the driver contract.
type Processor interface {
	// Process processes rws, the read-write set of tx, in the namespace ns.
	Process(ctx context.Context, req driver.Request, tx driver.ProcessTransaction, rws *RWSet, ns string) error
}

// ProcessorManager holds the processors of the namespaces of a network.
type ProcessorManager struct {
	pm driver.ProcessorManager
}

// SetDefaultProcessor sets p as the processor of the namespaces that have no
// processor of their own.
func (pm *ProcessorManager) SetDefaultProcessor(p Processor) error {
	return pm.pm.SetDefaultProcessor(&processor{p: p})
}

type processor struct {
	p Processor
}

func (p *processor) Process(ctx context.Context, req driver.Request, tx driver.ProcessTransaction, r driver.RWSet, ns string) error {
	return p.p.Process(ctx, req, tx, NewRWSet(r), ns)
}
