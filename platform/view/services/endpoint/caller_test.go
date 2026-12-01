/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package endpoint_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/endpoint"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/endpoint/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/view"
)

func TestCaller(t *testing.T) {
	t.Parallel()

	t.Run("known caller with organization", func(t *testing.T) {
		t.Parallel()
		svc, err := endpoint.NewService(&mock.BindingStore{})
		require.NoError(t, err)
		id := view.Identity("alice-id")
		_, err = svc.AddResolver("alice", "org1.example.com", "org1", nil, nil, id)
		require.NoError(t, err)

		name, org, err := svc.Caller(t.Context(), id)
		require.NoError(t, err)
		require.Equal(t, "alice", name)
		require.Equal(t, "org1", org)
	})

	t.Run("known caller without organization", func(t *testing.T) {
		t.Parallel()
		svc, err := endpoint.NewService(&mock.BindingStore{})
		require.NoError(t, err)
		id := view.Identity("bob-id")
		_, err = svc.AddResolver("bob", "example.com", "", nil, nil, id)
		require.NoError(t, err)

		name, org, err := svc.Caller(t.Context(), id)
		require.NoError(t, err)
		require.Equal(t, "bob", name)
		require.Empty(t, org)
	})

	t.Run("unknown caller", func(t *testing.T) {
		t.Parallel()
		svc, err := endpoint.NewService(&mock.BindingStore{})
		require.NoError(t, err)

		_, _, err = svc.Caller(t.Context(), view.Identity("nobody"))
		require.Error(t, err)
	})
}
