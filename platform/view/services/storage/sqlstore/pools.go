/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlstore

import (
	"context"
)

// DBProvider returns the connection pools for a set of options O, such as
// postgres.Opts or sqlite.Opts. Implementations open one RWDB per data source
// and share it among all callers that pass the same data source.
type DBProvider[O any] interface {
	// Get returns the pools of the data source of opts, opening them under ctx
	// on the first Get of that data source.
	Get(ctx context.Context, opts O) (*RWDB, error)
}
