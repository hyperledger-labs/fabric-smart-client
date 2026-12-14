/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlstore

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/lazy"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
)

// Pools is the DBProvider of the postgres and sqlite packages: it opens one
// connection pool per data source and shares it among all callers.
type Pools[O any] struct {
	p lazy.Provider[poolRequest[O], *sqlstore.RWDB]
}

type poolRequest[O any] struct {
	ctx  context.Context //nolint:containedctx // carries the Get's context into the lazy build
	opts O
}

// NewPools returns Pools keyed by dataSource that open a pool with open.
func NewPools[O any](dataSource func(O) string, open func(context.Context, O) (*sqlstore.RWDB, error)) *Pools[O] {
	return &Pools[O]{p: lazy.NewProviderWithKeyMapper(
		func(r poolRequest[O]) string { return dataSource(r.opts) },
		func(r poolRequest[O]) (*sqlstore.RWDB, error) { return open(r.ctx, r.opts) },
	)}
}

// Get returns the pool of opts' data source. The first Get of a data source
// opens it under ctx; a failed open is not kept, so the next Get tries again.
// A Get that finds the pool being opened waits for that open.
func (p *Pools[O]) Get(ctx context.Context, opts O) (*sqlstore.RWDB, error) {
	return p.p.Get(poolRequest[O]{ctx: ctx, opts: opts})
}
