/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package ledger_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"

	cmock "github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/services/ledger"
	viewmock "github.com/hyperledger-labs/fabric-smart-client/platform/view/mock"
)

func TestProvider_Ledger(t *testing.T) {
	t.Parallel()
	mockGRPC := &cmock.GRPCClientProvider{}
	mockQS := &cmock.Provider{}
	mockGRPC.NotificationServiceClientReturns(&grpc.ClientConn{}, nil)
	p := ledger.NewProvider(mockGRPC, mockQS)

	// Test successful ledger creation
	l, err := p.Ledger("test-net", "")
	require.NoError(t, err)
	require.NotNil(t, l)

	// Test singleton behavior: same network should reuse the same ledger
	// by checking that GRPCClientProvider.NotificationServiceClient is called only once
	l2, err := p.Ledger("test-net", "")
	require.NoError(t, err)
	require.NotNil(t, l2)
	require.Equal(t, 1, mockGRPC.NotificationServiceClientCallCount())

	// Test different network results in another call
	l3, err := p.Ledger("test-net2", "")
	require.NoError(t, err)
	require.NotNil(t, l3)
	require.Equal(t, 2, mockGRPC.NotificationServiceClientCallCount())
}

func TestGetLedgerProvider(t *testing.T) {
	t.Parallel()
	fakeSP := &viewmock.ServiceProvider{}
	p := ledger.NewProvider(nil, nil)

	fakeSP.GetServiceReturns(p, nil)

	lp, err := ledger.GetLedgerProvider(fakeSP)
	require.NoError(t, err)
	require.Equal(t, p, lp)

	require.Equal(t, 1, fakeSP.GetServiceCallCount())
	arg := fakeSP.GetServiceArgsForCall(0)
	require.Equal(t, reflect.TypeFor[*ledger.Provider](), arg)
}

func TestProvider_NewLedger_GRPCClientError(t *testing.T) {
	t.Parallel()
	mockGRPC := &cmock.GRPCClientProvider{}
	mockQS := &cmock.Provider{}
	expectedErr := errors.New("grpc connection error")
	mockGRPC.NotificationServiceClientReturns(nil, expectedErr)

	p := ledger.NewProvider(mockGRPC, mockQS)

	l, err := p.Ledger("test-net", "")
	require.Error(t, err)
	require.Nil(t, l)
	require.Equal(t, expectedErr, err)
}

func TestGetLedgerProvider_Error(t *testing.T) {
	t.Parallel()
	fakeSP := &viewmock.ServiceProvider{}
	expectedErr := errors.New("service not found")
	fakeSP.GetServiceReturns(nil, expectedErr)

	lp, err := ledger.GetLedgerProvider(fakeSP)
	require.Error(t, err)
	require.Nil(t, lp)
	require.ErrorContains(t, err, "failed getting service [*ledger.Provider]")
}
