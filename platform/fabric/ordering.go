/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fabric

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

// Ordering sends transactions to the ordering service of a network.
type Ordering struct {
	network driver.FabricNetworkService
}

// Broadcast sends blob to the ordering service, as [driver.Ordering.Broadcast]
// describes. An [*Envelope] or a [*Transaction] is sent as the driver value it
// wraps; any other blob is passed to the driver as is.
func (o *Ordering) Broadcast(ctx context.Context, blob any) error {
	switch b := blob.(type) {
	case *Envelope:
		return o.network.OrderingService().Broadcast(ctx, b.Envelope)
	case *Transaction:
		return o.network.OrderingService().Broadcast(ctx, b.tx)
	default:
		return o.network.OrderingService().Broadcast(ctx, blob)
	}
}
