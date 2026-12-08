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
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc/testdata/initiator"
)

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
