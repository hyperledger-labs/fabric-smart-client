/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fabricpb_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/fabricpb"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/transaction"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

// A Fabric node knows its platform as "fabric" and writes "generic", the only name nodes
// before v0.32 read, into the transactions it sends and stores; it reads both names.
func TestFabricWireName(t *testing.T) {
	t.Parallel()
	require.Equal(t, "fabric", fabric.DriverName)
	require.Equal(t, fabric.DriverName, fabricpb.CanonicalPlatform("generic"))
	require.Equal(t, "generic", fabricpb.WirePlatform(fabric.DriverName))
	require.Equal(t, testFlat, fabricpb.WirePlatform(testFlat), "other platforms write their own name")

	sender := newFabricNode(t)
	local := &driver.ChannelKey{Platform: fabric.DriverName, Channel: "channel", GenesisHash: []byte("genesis")}
	sender.channel.ChannelKeyReturns(local, nil)
	w, _ := sender.endorsedTx(t)
	raw, err := w.Bytes()
	require.NoError(t, err)
	requireWireKey(t, raw)

	env, err := fabricpb.EnvelopeFromJSONFor(raw, fabric.DriverName)
	require.NoError(t, err)
	msg := &fabricpb.TransactionEnvelope{}
	require.NoError(t, proto.Unmarshal(env, msg))
	require.Equal(t, "generic", msg.GetPlatform())
	require.Equal(t, local, fabricpb.EnvelopeKey(msg))
	back, err := fabricpb.JSONFor(env, fabric.DriverName)
	require.NoError(t, err)
	requireWireKey(t, back)

	// An envelope whose platform field reads "fabric" instead of "generic" reads the same.
	msg.Platform = fabric.DriverName
	renamed, err := proto.Marshal(msg)
	require.NoError(t, err)
	_, err = fabricpb.JSONFor(renamed, fabric.DriverName)
	require.NoError(t, err)
	var outer transaction.SerializedTransaction
	require.NoError(t, json.Unmarshal(raw, &outer))
	outer.Key.Platform = fabric.DriverName
	renamedJSON, err := json.Marshal(&outer)
	require.NoError(t, err)
	_, err = fabricpb.EnvelopeFromJSONFor(renamedJSON, fabric.DriverName)
	require.NoError(t, err)
}

// requireWireKey checks that raw, a serialized Fabric transaction, names its platform "generic".
func requireWireKey(t *testing.T, raw []byte) {
	t.Helper()
	var outer transaction.SerializedTransaction
	require.NoError(t, json.Unmarshal(raw, &outer))
	require.NotNil(t, outer.Key)
	require.Equal(t, "generic", outer.Key.Platform)
}
