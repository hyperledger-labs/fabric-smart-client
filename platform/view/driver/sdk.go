/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"context"

	"go.uber.org/dig"
)

// SDK is what a node installs and starts. Build one from modules with sdk.Compose, or with
// sdk.Wrap on top of another SDK. A hand-written SDK that embeds another and forwards each
// method to it is supported too; it reaches the shared container and the configuration through
// Container and ConfigService.
//
// Install provides, decorates and then initializes every module, so that no module invokes
// before every module has installed; Start listens and connects; PostStart runs once every
// Start has returned; Stop releases what Start started. Each phase does its I/O under the ctx
// it is given.
//
// Stop returns once what Start started has stopped, or when ctx is done, whichever comes
// first. With a ctx that is already done, it still releases what it can without waiting,
// such as closing its listeners. What it still waits for when ctx is done goes on in the
// background, and Stop returns an error that says so.
type SDK interface {
	// Install installs the SDK without starting it.
	Install(ctx context.Context) error
	// Start starts what the SDK serves.
	Start(ctx context.Context) error
	// PostStart runs the work that needs every Start to have returned.
	PostStart(ctx context.Context) error
	// Stop releases what Start started, waiting for it until ctx is done.
	Stop(ctx context.Context) error
	// Container returns the dig container the SDK provides its services into. SDKs
	// nested in each other share one container.
	Container() *dig.Container
	// ConfigService returns the node configuration the SDK installs its modules with.
	ConfigService() ConfigService
}
