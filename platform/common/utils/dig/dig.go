/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package utils provides helpers for registering constructors and visualizing
// dependency graphs in dig containers. It also registers services resolved by dig
// with the FSC service registry.
package utils

import (
	"bytes"
	"fmt"
	"reflect"

	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services"
)

type invoker interface {
	Invoke(function any, opts ...dig.InvokeOption) error
}

func Visualize(c *dig.Container) string {
	var w bytes.Buffer
	if err := dig.Visualize(c, &w); err != nil {
		return fmt.Sprintf("could not visualize: [%v]", err)
	}
	return (&w).String()
}

// Register resolves T from c, building it and what it depends on if dig has not yet, and
// adds it to the services.Registry that c provides, where views find it with GetService.
// It fails, naming T, if c cannot build T or provides no registry.
func Register[T any](c invoker) error {
	err := c.Invoke(func(registry services.Registry, service T) error {
		return registry.RegisterService(service)
	})
	if err != nil {
		return errors.Wrapf(err, "failed registering type %s", reflect.TypeFor[T]())
	}
	return nil
}

func ProvideAll(c *dig.Container, constructors ...any) error {
	errs := make([]error, len(constructors))
	for i, constructor := range constructors {
		errs[i] = c.Provide(constructor)
	}
	return errors.Join(errs...)
}

// Identity returns a constructor that returns its argument. Provided with dig.As, it makes a
// T that the container already provides available as the interfaces T implements:
//
//	c.Provide(Identity[*Service](), dig.As(new(Interface)))
func Identity[T any]() func(T) T {
	return func(t T) T {
		return t
	}
}

type HandlerProvider[K comparable, C any] struct {
	Type K
	New  C
}
