/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package lookup_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/lookup"
	internalview "github.com/hyperledger-labs/fabric-smart-client/internal/view/services/view"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/mock"
)

type greeter interface{ Greet() string }

type service struct{ name string }

func (s service) Greet() string { return "hello " + s.name }

func TestGet(t *testing.T) {
	t.Parallel()

	t.Run("pointer service", func(t *testing.T) {
		t.Parallel()
		sp := internalview.NewServiceProvider()
		want := &service{name: "a"}
		require.NoError(t, sp.RegisterService(want))

		got, err := lookup.Get[*service](sp)
		require.NoError(t, err)
		require.Same(t, want, got)
	})

	t.Run("struct service through an interface", func(t *testing.T) {
		t.Parallel()
		sp := internalview.NewServiceProvider()
		require.NoError(t, sp.RegisterService(service{name: "b"}))

		got, err := lookup.Get[greeter](sp)
		require.NoError(t, err)
		require.Equal(t, "hello b", got.Greet())
	})

	t.Run("missing service", func(t *testing.T) {
		t.Parallel()
		sp := internalview.NewServiceProvider()

		_, err := lookup.Get[*service](sp)
		require.ErrorIs(t, err, view.ErrServiceNotFound)
		require.ErrorContains(t, err, "*lookup_test.service")
	})

	t.Run("unexpected service type", func(t *testing.T) {
		t.Parallel()
		sp := &mock.ServiceProvider{}
		sp.GetServiceReturns("not a service", nil)

		_, err := lookup.Get[*service](sp)
		require.EqualError(t, err, "unexpected service type [string], want [*lookup_test.service]")
	})

	t.Run("provider error", func(t *testing.T) {
		t.Parallel()
		sp := &mock.ServiceProvider{}
		sp.GetServiceReturns(nil, errors.New("boom"))

		_, err := lookup.Get[greeter](sp)
		require.ErrorContains(t, err, "boom")
		require.ErrorContains(t, err, "lookup_test.greeter")
	})
}
