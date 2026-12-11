/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package chaincode_test

import (
	"testing"

	fdrivermock "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	viewmock "github.com/hyperledger-labs/fabric-smart-client/platform/view/mock"
)

type dummySubscriber struct{}

func (*dummySubscriber) Subscribe(_ string, _ driver.Listener)   {}
func (*dummySubscriber) Unsubscribe(_ string, _ driver.Listener) {}

func setupMockContext(t *testing.T) (*viewmock.Context, *fdrivermock.ChaincodeInvocation, *fdrivermock.Envelope) {
	t.Helper()
	return setupMockContextWithSubscriber(t, &dummySubscriber{})
}

func setupMockContextWithSubscriber(t *testing.T, sub driver.Subscriber) (*viewmock.Context, *fdrivermock.ChaincodeInvocation, *fdrivermock.Envelope) {
	t.Helper()
	mockCtx := &viewmock.Context{}
	mockCtx.ContextReturns(t.Context())
	mockChaincodeInvocation := &fdrivermock.ChaincodeInvocation{}
	mockChaincodeInvocation.WithSignerIdentityReturns(mockChaincodeInvocation)
	mockChaincodeInvocation.WithTransientEntryReturns(mockChaincodeInvocation, nil)
	mockChaincodeInvocation.WithEndorsersByMSPIDsReturns(mockChaincodeInvocation)
	mockChaincodeInvocation.WithEndorsersFromMyOrgReturns(mockChaincodeInvocation)
	mockChaincodeInvocation.WithNumRetriesReturns(mockChaincodeInvocation)
	mockChaincodeInvocation.WithRetrySleepReturns(mockChaincodeInvocation)
	mockChaincodeInvocation.WithMatchEndorsementPolicyReturns(mockChaincodeInvocation)
	mockChaincodeInvocation.WithTxIDReturns(mockChaincodeInvocation)

	mockEnv := &fdrivermock.Envelope{}

	mockChaincodeInvocation.SubmitReturns("mock-txid", []byte("mock-result"), nil)
	mockChaincodeInvocation.QueryReturns([]byte("mock-result"), nil)
	mockChaincodeInvocation.EndorseReturns(mockEnv, nil)

	mockChaincode := &fdrivermock.Chaincode{}
	mockChaincode.NewInvocationReturns(mockChaincodeInvocation)

	mockChaincodeManager := &fdrivermock.ChaincodeManager{}
	mockChaincodeManager.ChaincodeReturns(mockChaincode)

	mockChannel := &fdrivermock.Channel{}
	mockChannel.NameReturns("test-channel")
	mockChannel.ChaincodeManagerReturns(mockChaincodeManager)

	mockLocalMembership := &fdrivermock.LocalMembership{}
	mockLocalMembership.DefaultIdentityReturns([]byte("id"))

	mockFns := &fdrivermock.FabricNetworkService{}
	mockFns.NameReturns("test-network")
	mockFns.ChannelReturns(mockChannel, nil)
	mockFns.LocalMembershipReturns(mockLocalMembership)

	mockFnsProvider := &fdrivermock.FabricNetworkServiceProvider{}
	mockFnsProvider.FabricNetworkServiceReturns(mockFns, nil)

	nsp := fabric.NewNetworkServiceProvider(mockFnsProvider, sub)
	mockCtx.GetServiceReturns(nsp, nil)

	return mockCtx, mockChaincodeInvocation, mockEnv
}
