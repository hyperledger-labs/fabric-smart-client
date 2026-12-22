/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package chaincode_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	fdrivermock "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/mock"
	vmock "github.com/hyperledger-labs/fabric-smart-client/internal/view/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	fdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/chaincode"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

// On a channel without chaincodes, as on a Chaguar network, every chaincode view
// fails with "chaincode not found" instead of panicking.
func TestViewsOnChannelWithoutChaincodes(t *testing.T) {
	t.Parallel()

	newContext := func(t *testing.T) *vmock.Context {
		t.Helper()
		ch := &fdrivermock.Channel{} // ChaincodeManager returns nil
		ch.NameReturns("test-channel")
		membership := &fdrivermock.LocalMembership{}
		membership.DefaultIdentityReturns([]byte("id"))
		fns := &fdrivermock.FabricNetworkService{}
		fns.NameReturns("test-network")
		fns.ChannelReturns(ch, nil)
		fns.LocalMembershipReturns(membership)
		provider := &fdrivermock.FabricNetworkServiceProvider{}
		provider.FabricNetworkServiceReturns(fns, nil)

		ctx := &vmock.Context{}
		ctx.ContextReturns(t.Context())
		ctx.GetServiceReturns(fabric.NewNetworkServiceProvider(provider, &dummySubscriber{}), nil)
		return ctx
	}

	for name, v := range map[string]view.View{
		"endorse": chaincode.NewEndorseView("my-chaincode", "f"),
		"query":   chaincode.NewQueryView("my-chaincode", "f"),
		"invoke":  chaincode.NewInvokeView("my-chaincode", "f"),
		"events": chaincode.NewListenToEventsView("my-chaincode", func(*fdriver.ChaincodeEvent) (bool, error) {
			return true, nil
		}),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var err error
			require.NotPanics(t, func() { _, err = v.Call(newContext(t)) })
			require.ErrorContains(t, err, "fabric chaincode my-chaincode not found")
		})
	}
}
