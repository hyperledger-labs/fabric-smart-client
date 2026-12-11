/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package viewservice_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	internalview "github.com/hyperledger-labs/fabric-smart-client/internal/view/services/view"
	viewapi "github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice"
)

func TestRegistry(t *testing.T) {
	t.Parallel()
	registry := viewservice.NewRegistry()
	require.NotNil(t, registry)

	// RegisterFactory / NewView
	factory := &mock.Factory{}
	err := registry.RegisterFactory("v1", factory)
	require.NoError(t, err)

	v := &mock.View{}
	factory.NewViewReturns(v, nil)
	v2, err := registry.NewView("v1", nil)
	require.NoError(t, err)
	require.Equal(t, v, v2)

	// NewView - factory not found
	_, err = registry.NewView("v2", nil)
	require.Error(t, err)
	require.Contains(t, err.Error(), "no factory found")

	// NewView - panic in factory
	factory.NewViewStub = func(_ []byte) (viewapi.View, error) {
		panic("factory-panic")
	}
	_, err = registry.NewView("v1", nil)
	require.Error(t, err)
	require.Contains(t, err.Error(), "panic creating view")

	// RegisterResponderFactory
	rfactory := &mock.Factory{}
	responder := &mock.View{}
	rfactory.NewViewReturns(responder, nil)
	err = registry.RegisterResponderFactory(rfactory, "initiator")
	require.NoError(t, err)

	r, err := registry.GetResponder("initiator")
	require.NoError(t, err)
	require.Equal(t, responder, r)

	// GetResponder - not found
	_, err = registry.GetResponder("not-found")
	require.Error(t, err)
	require.Contains(t, err.Error(), "responder not found")

	// GetResponder - error initiatedBy type
	_, err = registry.GetResponder(123)
	require.Error(t, err)

	// RegisterResponderWithIdentity / ExistResponderForCaller
	err = registry.RegisterResponderWithIdentity(responder, viewapi.Identity("id"), "initiator2")
	require.NoError(t, err)

	// Test RegisterResponderWithIdentity with view
	err = registry.RegisterResponderWithIdentity(responder, viewapi.Identity("id"), v)
	require.NoError(t, err)

	// Test RegisterResponderWithIdentity with invalid type
	err = registry.RegisterResponderWithIdentity(responder, viewapi.Identity("id"), 123)
	require.Error(t, err)
	require.Contains(t, err.Error(), "must be a view or a string")

	// Test RegisterResponderFactory error path
	factory.NewViewReturns(nil, errors.New("factory-error"))
	err = registry.RegisterResponderFactory(factory, "initiator3")
	require.Error(t, err)

	r2, id, err := registry.ExistResponderForCaller("initiator2")
	require.NoError(t, err)
	require.Equal(t, responder, r2)
	require.Equal(t, viewapi.Identity("id"), id)

	// ExistResponderForCaller - not found
	_, _, err = registry.ExistResponderForCaller("not-found")
	require.Error(t, err)

	// GetView - not found
	_, err = registry.GetView("not-found")
	require.Error(t, err)

	// GetView
	err = registry.RegisterResponder(responder, "") // This registers it as initiator
	require.NoError(t, err)

	v3, err := registry.GetView(viewapi.GetIdentifier(responder))
	require.NoError(t, err)
	require.Equal(t, responder, v3)

	// GetIdentifier / GetName
	require.NotEmpty(t, viewapi.GetIdentifier(v))
	require.NotEmpty(t, registry.GetIdentifier(v))
	require.NotEmpty(t, viewapi.GetName(v))
	require.Equal(t, "<nil view>", viewapi.GetIdentifier(nil))
	require.Equal(t, "<nil view>", viewapi.GetName(nil))

	// GetRegistry
	sp := internalview.NewServiceProvider()
	err = sp.RegisterService(registry)
	require.NoError(t, err)
	got, err := viewservice.GetRegistry(sp)
	require.NoError(t, err)
	require.Equal(t, registry, got)
}
