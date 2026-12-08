/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package node

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc/node/fake/sdk1"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc/node/fake/sdk2"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc/node/fake/sdk3"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc/support/libp2p"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc/testdata/initiator"
	fabricsdk "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/sdk"
	viewsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
)

// The modules of every AddModules call go into one Compose call, in call order, a value-typed
// module as a value and the others by pointer.
func TestNode_AddModules(t *testing.T) {
	t.Parallel()
	n := NewNode("pineapple").AddModules(&viewsdk.Module{}, &fabricsdk.Module{})
	n.AddModules(libp2p.Module{})
	require.Equal(t, []SDKEntry{{Type: "sdk.Compose(n, &sdk.Module{}, &sdk1.Module{}, libp2p.Module{})"}}, n.SDKs)
	require.Equal(t, []ModuleEntry{
		{Type: "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk.Module", Expr: "&sdk.Module{}"},
		{Type: "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/sdk.Module", Expr: "&sdk1.Module{}"},
		{Type: "github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc/support/libp2p.Module", Expr: "libp2p.Module{}"},
	}, n.Modules)
}

// A node has one view stack: AddModules and AddSDK do not mix, whichever comes first.
func TestNode_AddModulesRejectsSDKs(t *testing.T) {
	t.Parallel()
	require.PanicsWithValue(t, "node [a] has SDKs: AddModules cannot add a second view stack", func() {
		NewNode("a").AddSDK(&sdk1.DummySDK{}).AddModules(&viewsdk.Module{})
	})
	require.PanicsWithValue(t, "node [b] has modules: AddSDK cannot add a second view stack", func() {
		NewNode("b").AddModules(&viewsdk.Module{}).AddSDK(&sdk1.DummySDK{})
	})
	require.PanicsWithValue(t, "node [c] has modules: AddSDK cannot add a second view stack", func() {
		NewNode("c").AddModules(&viewsdk.Module{}).AddSDKWithBase(&sdk1.DummySDK{})
	})
}

func TestNode_AddSDKWithBase(t *testing.T) {
	t.Parallel()
	node := NewNode("pineapple")
	n := node.AddSDKWithBase(&sdk1.DummySDK{}, &sdk2.DummySDK{}, &sdk3.DummySDK{})
	require.NotNil(t, n)
	require.Equal(t, "sdk2.NewFrom(sdk3.NewFrom(sdk1.NewDummySDK(n)))", n.SDKs[0].Type)

	node = NewNode("pineapple")
	n = node.AddSDKWithBase(&sdk1.DummySDK{}, &sdk2.DummySDK{})
	require.NotNil(t, n)
	require.Equal(t, "sdk2.NewFrom(sdk1.NewDummySDK(n))", n.SDKs[0].Type)

	node = NewNode("pineapple")
	n = node.AddSDKWithBase(&sdk3.DummySDK{})
	require.NotNil(t, n)
	require.Equal(t, "sdk3.NewDummySDK(n)", n.SDKs[0].Type)
}

func TestNode_RegisterProtocolResponderNeedsProtocolView(t *testing.T) {
	t.Parallel()
	require.PanicsWithValue(t, "initiator *initiator.Initiator does not implement view.ProtocolView", func() {
		NewNode("n").RegisterProtocolResponder(&initiator.Initiator{}, &initiator.Initiator{})
	})
}

type halfNamedInitiator struct{ initiator.Initiator }

func (*halfNamedInitiator) Protocol() (component, name string) { return "testdata", "" }

func TestNode_RegisterProtocolResponderNeedsFullName(t *testing.T) {
	t.Parallel()
	require.PanicsWithValue(t, "initiator *node.halfNamedInitiator declares the protocol name [testdata/] with an empty part", func() {
		NewNode("n").RegisterProtocolResponder(&initiator.Initiator{}, &halfNamedInitiator{})
	})
}

func TestStringList(t *testing.T) {
	t.Parallel()
	require.Equal(t, []string{"a", "b"}, StringList[string]([]any{"a", "b"}))
	require.Equal(t, []string{"a", "b"}, StringList[string]([]string{"a", "b"}))
	require.Nil(t, StringList[string](nil))
}
