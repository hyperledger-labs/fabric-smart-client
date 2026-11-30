/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package deadline keeps the error of an ended context in the error of a
// database call that ran under it.
package deadline

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
)

// Join returns err joined with ctx.Err() when err is not nil, ctx has ended and
// err does not already wrap ctx.Err(), and err otherwise.
//
// A driver can report a statement that ctx ended as a failure of its
// connection: pgx ends an expired statement by closing the connection, and a
// statement sent around that moment can fail with driver.ErrBadConn instead of
// the context's error. Join the error before the backend's error mapper sees
// it, so that the mapper and the callers see the expiry.
func Join(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	ctxErr := ctx.Err()
	if ctxErr == nil || errors.Is(err, ctxErr) {
		return err
	}
	return errors.Join(err, ctxErr)
}
