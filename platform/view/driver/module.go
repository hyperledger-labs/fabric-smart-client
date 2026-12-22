/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"context"

	"go.uber.org/dig"
)

// Module is one platform of a node, such as the view, Fabric or Chaguar platform. sdk.Wrap and
// sdk.Compose turn modules into an SDK that runs their phases in a fixed order; a module
// implements Install and any of Initializer, Starter, PostStarter and Stopper.
type Module interface {
	// Install provides and decorates the module's constructors in c, choosing them by cfg. It
	// never invokes: every module installs before any module initializes.
	Install(c *dig.Container, cfg ConfigService) error
}

// Initializer is a Module that builds its services once every module has installed: it invokes,
// opens stores, loads identities and registers services in the registry. Init does not listen
// or serve; the stores it opens may keep connections and goroutines until the node stops.
// Modules initialize bottom-up, the module the others build on first. Init does its I/O under
// ctx.
type Initializer interface {
	// Init builds the module's services from c.
	Init(ctx context.Context, c *dig.Container) error
}

// Starter is a Module that listens, connects or starts goroutines. Modules start top-down, so
// the view module, which every other module builds on, opens its listeners last.
type Starter interface {
	// Start starts the module's listeners, connections and goroutines.
	Start(ctx context.Context, c *dig.Container) error
}

// PostStarter is a Module with work that needs every module started. Modules post-start
// bottom-up.
type PostStarter interface {
	// PostStart runs the module's work that needs every module started.
	PostStart(ctx context.Context, c *dig.Container) error
}

// Stopper is a Module that stops its own components. Modules stop top-down. Stop does nothing
// for a module that has not started. It waits for its components until ctx is done, as
// SDK.Stop does; the modules of an SDK share one ctx, so a module that runs out of time
// leaves the modules below it a done ctx.
type Stopper interface {
	// Stop stops the module's components, waiting for them until ctx is done.
	Stop(ctx context.Context) error
}

// StoreOpener opens every store an SDK uses, so that opening them prepares their schema. The
// view module registers one in the node's registry that calls every entry of the dig value
// group "fsc-store-openers"; a module provides an entry with a dig.Out struct whose field has
// the tag `group:"fsc-store-openers"`. OpenStores opens every store and joins the errors of
// those that fail.
type StoreOpener interface {
	// OpenStores opens every store and joins the errors of those that fail.
	OpenStores(ctx context.Context) error
}

// Drainer is a service, registered in the node's registry, that lets running work finish
// before the node stops; the view module registers the view manager. Node.Stop calls Drain on
// the first Drainer the registry returns before it cancels the node context. Drain makes the
// node refuse new work and returns once running work has finished. When ctx is done first, it
// returns promptly, even if some work ignores cancellation.
type Drainer interface {
	// Drain refuses new work and returns once running work has finished or ctx is done.
	Drain(ctx context.Context) error
}

// NamedDriver is a driver D with the name N that a node's configuration selects it by. The
// platforms collect their drivers as NamedDriver values in dig groups; two drivers of one name
// in a group fail the node at startup.
type NamedDriver[N ~string, D any] struct {
	// Name is the name the configuration selects Driver by.
	Name N
	// Driver is the driver itself.
	Driver D
}
