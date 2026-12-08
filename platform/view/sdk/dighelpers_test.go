/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver/mock"
)

type sampleService struct {
	Name string
}

func TestVisualize(t *testing.T) {
	t.Parallel()

	container := dig.New()
	require.NoError(t, container.Provide(func() string { return "hello" }))

	visualization := visualize(container)
	require.Contains(t, visualization, "digraph")
}

func TestRegister(t *testing.T) {
	t.Parallel()

	registry := &mock.ServiceRegistry{}
	container := dig.New()
	require.NoError(t, container.Provide(func() driver.Registry {
		return registry
	}))
	require.NoError(t, container.Provide(func() sampleService {
		return sampleService{Name: "alpha"}
	}))

	require.NoError(t, Register[sampleService](container))
	require.Equal(t, 1, registry.RegisterServiceCallCount())
	require.Equal(t, sampleService{Name: "alpha"}, registry.RegisterServiceArgsForCall(0))
}

func TestRegisterReturnsHelpfulError(t *testing.T) {
	t.Parallel()

	container := dig.New()
	err := Register[sampleService](container)
	require.Error(t, err)
	require.ErrorContains(t, err, "failed registering type sdk.sampleService")

	// An interface type is named too, although its zero value is nil.
	require.ErrorContains(t, Register[driver.Registry](dig.New()), "failed registering type driver.Registry")
}

func TestIdentity(t *testing.T) {
	t.Parallel()

	fn := Identity[int]()
	require.Equal(t, 42, fn(42))
}
