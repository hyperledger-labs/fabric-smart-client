/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"context"
)

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/fabric/mock/finality.go -fake-name Finality . Finality

// Finality reports whether transactions of a channel are final.
//
// Implemented by FSC only; methods may be added in minor releases.
type Finality interface {
	// IsFinal waits until the transaction txID is final and returns nil if it is
	// valid. An invalid transaction returns an error wrapping ErrTransactionInvalid,
	// as that error describes. If ctx is done first, it returns an error wrapping
	// ctx's error. It also gives up when no verdict arrives within the driver's
	// finality timeout, with an error wrapping ErrFinalityTimeout. A driver may also
	// return earlier, before the transaction is final, with an error; its
	// documentation says when.
	IsFinal(ctx context.Context, txID string) error
}
