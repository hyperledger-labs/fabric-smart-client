/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fabric

import (
	"testing"

	"github.com/stretchr/testify/require"

	fdrivermock "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
)

type mockChannelSubscriber struct {
	vdriver.Subscriber
}

type mockChannelLedger struct {
	driver.Ledger
}

func TestChannel(t *testing.T) {
	t.Parallel()

	subscriber := &mockChannelSubscriber{}
	fns := &fdrivermock.FabricNetworkService{}
	ch := &fdrivermock.Channel{}

	ch.NameReturns("mychannel")

	channel := NewChannel(subscriber, fns, ch)

	require.Equal(t, "mychannel", channel.Name())
	require.Equal(t, 1, ch.NameCallCount())

	require.NotNil(t, channel.Vault())

	// Test Ledger
	mockLedger := &mockChannelLedger{}
	ch.LedgerReturns(mockLedger)
	require.NotNil(t, channel.Ledger())
	require.Equal(t, 1, ch.LedgerCallCount())

	// Test MSPManager
	mockMembership := &fdrivermock.ChannelMembership{}
	ch.ChannelMembershipReturns(mockMembership)
	require.NotNil(t, channel.MSPManager())
	require.Equal(t, 1, ch.ChannelMembershipCallCount())

	// Test ConfigSequence
	mockMembership.ConfigSequenceReturns(uint64(42), nil)
	seq, err := channel.ConfigSequence()
	require.NoError(t, err)
	require.Equal(t, uint64(42), seq)
	require.Equal(t, 1, mockMembership.ConfigSequenceCallCount())

	// Test ACLChecker
	require.NotNil(t, channel.ACLChecker())

	// Test Committer
	require.NotNil(t, channel.Committer())

	// Test Finality
	mockFinality := &fdrivermock.Finality{}
	ch.FinalityReturns(mockFinality)
	require.NotNil(t, channel.Finality())
	require.Equal(t, 1, ch.FinalityCallCount())

	// Test Delivery. Reuse the package-level mockDelivery (delivery_test.go)
	// instead of a local stub; internal/fabric/mock has no Delivery fake.
	ch.DeliveryReturns(&mockDelivery{})
	require.NotNil(t, channel.Delivery())
	require.Equal(t, 1, ch.DeliveryCallCount())

	// Test MetadataService. Reuse the package-level mockMetaSvc (vault_test.go).
	ch.MetadataServiceReturns(&mockMetaSvc{})
	require.NotNil(t, channel.MetadataService())
	require.Equal(t, 2, ch.MetadataServiceCallCount())

	// Test Chaincode.
	mcc := &mockChaincode{}
	ccMgr := &fdrivermock.ChaincodeManager{}
	ccMgr.ChaincodeReturns(mcc)
	ch.ChaincodeManagerReturns(ccMgr)
	chaincode := channel.Chaincode("mycc")
	require.NotNil(t, chaincode)
	require.Same(t, mcc, chaincode.chaincode)
	require.Equal(t, "mycc", ccMgr.ChaincodeArgsForCall(0))
	require.Equal(t, 1, ch.ChaincodeManagerCallCount())
}

// A channel without a chaincode manager, as on a Chaguar network, has no chaincodes.
func TestChannelChaincodeWithoutManager(t *testing.T) {
	t.Parallel()
	channel := NewChannel(&mockChannelSubscriber{}, &fdrivermock.FabricNetworkService{}, &fdrivermock.Channel{})
	require.Nil(t, channel.Chaincode("cc"))

	ch := &fdrivermock.Channel{}
	ch.ChaincodeManagerReturns(&fdrivermock.ChaincodeManager{})
	require.NotNil(t, NewChannel(&mockChannelSubscriber{}, &fdrivermock.FabricNetworkService{}, ch).Chaincode("cc"))
}
