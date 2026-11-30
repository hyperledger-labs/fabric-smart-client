/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"context"
)

type Finality interface {
	// IsFinal waits until the transaction txID is final, or until ctx is done.
	// It returns nil if the transaction is valid. An invalid transaction
	// returns an error wrapping ErrTransactionInvalid, as that error
	// describes.
	IsFinal(ctx context.Context, txID string) error
}
