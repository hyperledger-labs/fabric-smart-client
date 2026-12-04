/*
Copyright IBM Corp All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package sdk defines SDK, the interface every platform SDK implements, and
// BaseSDK, the dig container and configuration that the view SDK builds on.
package sdk

import (
	"context"

	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
)

type SDK interface {
	// Install installs the SDK without starting it.
	Install() error
	// Start starts what the SDK serves.
	Start(ctx context.Context) error
	PostStart(ctx context.Context) error
	Stop() error
	// Container returns the dig container the SDK provides its services into. SDKs
	// nested in each other share one container.
	Container() *dig.Container
	ConfigService() driver.ConfigService
}

// NewBaseSDK returns the SDK at the bottom of a stack of SDKs: it holds c and cfg and
// its lifecycle methods do nothing.
func NewBaseSDK(c *dig.Container, cfg driver.ConfigService) *BaseSDK {
	return &BaseSDK{c: c, cfg: cfg}
}

type BaseSDK struct {
	c   *dig.Container
	cfg driver.ConfigService
}

func (*BaseSDK) Install() error { return nil }

func (*BaseSDK) Start(context.Context) error { return nil }

func (s *BaseSDK) ConfigService() driver.ConfigService { return s.cfg }

func (s *BaseSDK) Container() *dig.Container { return s.c }

func (*BaseSDK) PostStart(context.Context) error { return nil }

func (*BaseSDK) Stop() error { return nil }
