/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fabric

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

type Ordering struct {
	network driver.FabricNetworkService
}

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
