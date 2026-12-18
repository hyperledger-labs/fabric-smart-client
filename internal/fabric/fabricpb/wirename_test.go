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

// A Fabric node writes "fabric" into the transactions it sends and stores, and refuses
// "generic", the name v0.32 and older nodes write, as an unknown platform.
func TestFabricWireName(t *testing.T) {
	t.Parallel()
	require.Equal(t, "fabric", fabric.DriverName)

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
	require.Equal(t, fabric.DriverName, msg.GetPlatform())
	require.Equal(t, local, fabricpb.EnvelopeKey(msg))
	back, err := fabricpb.JSONFor(env, fabric.DriverName)
	require.NoError(t, err)
	requireWireKey(t, back)

	// An envelope and a channel key that say "generic" are refused.
	msg.Platform = "generic"
	renamed, err := proto.Marshal(msg)
	require.NoError(t, err)
	_, err = fabricpb.JSONFor(renamed, fabric.DriverName)
	require.EqualError(t, err, "transaction for platform [generic] on a [fabric] network")
	_, err = fabricpb.JSONFromEnvelope(renamed)
	require.ErrorIs(t, err, fabricpb.ErrNoFormat)
	var outer transaction.SerializedTransaction
	require.NoError(t, json.Unmarshal(raw, &outer))
	outer.Key.Platform = "generic"
	renamedJSON, err := json.Marshal(&outer)
	require.NoError(t, err)
	_, err = fabricpb.EnvelopeFromJSONFor(renamedJSON, fabric.DriverName)
	require.EqualError(t, err, "wrapped transaction carries a channel key of platform [generic]")
}

// requireWireKey checks that raw, a serialized Fabric transaction, names its platform "fabric".
func requireWireKey(t *testing.T, raw []byte) {
	t.Helper()
	var outer transaction.SerializedTransaction
	require.NoError(t, json.Unmarshal(raw, &outer))
	require.NotNil(t, outer.Key)
	require.Equal(t, fabric.DriverName, outer.Key.Platform)
}
