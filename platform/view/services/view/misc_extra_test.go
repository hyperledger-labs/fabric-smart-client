/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package view_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/view/mock"
)

func TestSessionsDelete(t *testing.T) {
	t.Parallel()
	// Already tested in sessions_test.go
}

func TestServiceProviderString(t *testing.T) {
	t.Parallel()
	sp := view.NewServiceProvider()
	err := sp.RegisterService("foo")
	require.NoError(t, err)
	s := sp.String()
	require.Contains(t, s, "services [")
	require.Contains(t, s, "string")
}

func TestStream(t *testing.T) {
	t.Parallel()
	sp := view.NewServiceProvider()
	mockStream := &mock.Stream{}
	err := sp.RegisterService(mockStream)
	require.NoError(t, err)

	s, err := view.GetStream(sp)
	require.NoError(t, err)
	require.Equal(t, mockStream, s)

	_, err = view.GetStream(view.NewServiceProvider())
	require.ErrorIs(t, err, view.ErrServiceNotFound)
}

func TestWrappedContext(t *testing.T) {
	t.Parallel()
	type contextKey string
	parent := &mock.ParentContext{}
	ctx := context.WithValue(context.Background(), contextKey("key"), "value")
	wrapped := view.WrapContext(ctx, parent)
	require.Equal(t, ctx, wrapped.Context())
}
