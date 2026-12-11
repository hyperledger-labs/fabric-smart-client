/*
Copyright IBM Corp All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk

import (
	"context"

	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/config"
)

// NewBase returns the SDK at the bottom of a stack of modules. It provides into c the
// registry r, as driver.Registry and view.ServiceProvider, its configuration, the
// driver.ConfigService registered in r, and the *config.Provider registered in r. Its lifecycle methods do nothing.
// It panics if r holds no configuration.
func NewBase(c *dig.Container, r driver.Registry) driver.SDK {
	s, err := r.GetService(new(driver.ConfigService))
	if err != nil {
		panic(errors.WithMessage(err, "no configuration in the registry"))
	}
	cfg, ok := s.(driver.ConfigService)
	if !ok {
		panic(errors.Errorf("unexpected configuration type [%T]", s))
	}
	err = errors.Join(
		c.Provide(func() driver.Registry { return r }),
		c.Provide(func() view.ServiceProvider { return r }),
		c.Provide(func() driver.ConfigService { return cfg }),
		c.Provide(func() (*config.Provider, error) { return config.GetProvider(r) }),
	)
	if err != nil {
		panic(err)
	}
	return &base{c: c, cfg: cfg}
}

type base struct {
	c   *dig.Container
	cfg driver.ConfigService
}

func (*base) Install(context.Context) error         { return nil }
func (*base) Start(context.Context) error           { return nil }
func (*base) PostStart(context.Context) error       { return nil }
func (*base) Stop(context.Context) error            { return nil }
func (s *base) Container() *dig.Container           { return s.c }
func (s *base) ConfigService() driver.ConfigService { return s.cfg }

// Wrap returns an SDK that runs the phases of m around those of parent:
//   - Install: m.Install, parent.Install, then m.Init, so every module of a stack installs
//     before any initializes, and Node.Migrate, which runs only Install, gets a filled registry;
//   - Start: m.Start, then parent.Start, so the module at the bottom starts last;
//   - PostStart: parent.PostStart, then m.PostStart;
//   - Stop: m.Stop, then parent.Stop, joining their errors.
//
// Install and Start stop at the first error. A phase m does not implement is skipped.
func Wrap(parent driver.SDK, m driver.Module) driver.SDK {
	return &wrapped{SDK: parent, m: m}
}

// Compose returns the SDK of mods on a new container, the first module at the bottom:
// Compose(r, a, b) is Wrap(Wrap(NewBase(dig.New(), r), a), b).
func Compose(r driver.Registry, mods ...driver.Module) driver.SDK {
	s := NewBase(dig.New(), r)
	for _, m := range mods {
		s = Wrap(s, m)
	}
	return s
}

type wrapped struct {
	driver.SDK
	m driver.Module
}

func (w *wrapped) Install(ctx context.Context) error {
	if err := w.m.Install(w.Container(), w.ConfigService()); err != nil {
		return err
	}
	if err := w.SDK.Install(ctx); err != nil {
		return err
	}
	if i, ok := w.m.(driver.Initializer); ok {
		return i.Init(ctx, w.Container())
	}
	return nil
}

func (w *wrapped) Start(ctx context.Context) error {
	if s, ok := w.m.(driver.Starter); ok {
		if err := s.Start(ctx, w.Container()); err != nil {
			return err
		}
	}
	return w.SDK.Start(ctx)
}

func (w *wrapped) PostStart(ctx context.Context) error {
	if err := w.SDK.PostStart(ctx); err != nil {
		return err
	}
	if p, ok := w.m.(driver.PostStarter); ok {
		return p.PostStart(ctx, w.Container())
	}
	return nil
}

func (w *wrapped) Stop(ctx context.Context) error {
	var err error
	if s, ok := w.m.(driver.Stopper); ok {
		err = s.Stop(ctx)
	}
	return errors.Join(err, w.SDK.Stop(ctx))
}
