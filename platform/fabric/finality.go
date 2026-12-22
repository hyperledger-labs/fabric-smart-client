/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fabric

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

// Finality tells whether the transactions of a channel are final. Get it from
// [Channel.Finality].
type Finality struct {
	finality driver.Finality
}

// IsFinal waits until the transaction txID is final and returns nil if it is
// valid, as [driver.Finality.IsFinal] describes.
func (f *Finality) IsFinal(ctx context.Context, txID string) error {
	return f.finality.IsFinal(ctx, txID)
}
