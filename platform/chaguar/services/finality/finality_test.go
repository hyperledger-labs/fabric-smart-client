/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package finality_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/services/finality"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

type fakeManager struct{}

func (fakeManager) AddFinalityListener(context.Context, driver.TxID, fabric.FinalityListener) error {
	return nil
}

func (fakeManager) RemoveFinalityListener(context.Context, driver.TxID, fabric.FinalityListener) error {
	return nil
}

type fakeProvider struct {
	network, channel string
	err              error
}

func (p *fakeProvider) NewManager(network, channel string) (finality.ListenerManager, error) {
	p.network, p.channel = network, channel
	if p.err != nil {
		return nil, p.err
	}
	return fakeManager{}, nil
}

func TestGetListenerManager(t *testing.T) {
	t.Parallel()

	t.Run("returns the manager of the registered provider", func(t *testing.T) {
		t.Parallel()
		provider := &fakeProvider{}
		sp := &mock.ServiceProvider{}
		sp.GetServiceReturns(provider, nil)

		manager, err := finality.GetListenerManager(sp, "network1", "channel1")

		require.NoError(t, err)
		require.Equal(t, fakeManager{}, manager)
		require.Equal(t, "network1", provider.network)
		require.Equal(t, "channel1", provider.channel)
		require.Equal(t, 1, sp.GetServiceCallCount())
		require.Equal(t, reflect.TypeFor[*finality.ListenerManagerProvider](), sp.GetServiceArgsForCall(0))
	})

	t.Run("fails when no provider is registered", func(t *testing.T) {
		t.Parallel()
		sp := &mock.ServiceProvider{}
		sp.GetServiceReturns(nil, errors.New("service not found"))

		manager, err := finality.GetListenerManager(sp, "network1", "channel1")

		require.ErrorContains(t, err, "could not find provider")
		require.Nil(t, manager)
	})

	t.Run("fails when the service is not a provider", func(t *testing.T) {
		t.Parallel()
		sp := &mock.ServiceProvider{}
		sp.GetServiceReturns("not a provider", nil)

		manager, err := finality.GetListenerManager(sp, "network1", "channel1")

		require.ErrorContains(t, err, "unexpected provider type")
		require.Nil(t, manager)
	})

	t.Run("returns the provider's error", func(t *testing.T) {
		t.Parallel()
		expected := errors.New("creation failed")
		sp := &mock.ServiceProvider{}
		sp.GetServiceReturns(&fakeProvider{err: expected}, nil)

		manager, err := finality.GetListenerManager(sp, "network1", "channel1")

		require.ErrorIs(t, err, expected)
		require.Nil(t, manager)
	})
}
