/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package viewservice_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	iviewservice "github.com/hyperledger-labs/fabric-smart-client/internal/view/viewservice"
	iviewservicemock "github.com/hyperledger-labs/fabric-smart-client/internal/view/viewservice/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice"
	viewservicemock "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice/mock"
)

func TestSessionsDelete(t *testing.T) {
	t.Parallel()
	// Already tested in sessions_test.go
}

func TestServiceProviderString(t *testing.T) {
	t.Parallel()
	sp := iviewservice.NewServiceProvider()
	err := sp.RegisterService("foo")
	require.NoError(t, err)
	s := sp.String()
	require.Contains(t, s, "services [")
	require.Contains(t, s, "string")
}

func TestStream(t *testing.T) {
	t.Parallel()
	sp := iviewservice.NewServiceProvider()
	mockStream := &viewservicemock.Stream{}
	err := sp.RegisterService(mockStream)
	require.NoError(t, err)

	s, err := viewservice.GetStream(sp)
	require.NoError(t, err)
	require.Equal(t, mockStream, s)

	_, err = viewservice.GetStream(iviewservice.NewServiceProvider())
	require.ErrorIs(t, err, view.ErrServiceNotFound)
}

func TestWrappedContext(t *testing.T) {
	t.Parallel()
	type contextKey string
	parent := &iviewservicemock.ParentContext{}
	ctx := context.WithValue(context.Background(), contextKey("key"), "value")
	wrapped := viewservice.WrapContext(ctx, parent)
	require.Equal(t, ctx, wrapped.Context())
}
