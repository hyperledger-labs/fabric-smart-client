/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package preamble

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/preamble/preamblepb"
)

func TestHighest(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		a, b Range
		want uint32
		ok   bool
	}{
		"overlap picks the highest common": {Range{1, 3}, Range{2, 5}, 3, true},
		"one version in common":            {Range{1, 2}, Range{2, 2}, 2, true},
		"same range":                       {Range{1, 1}, Range{1, 1}, 1, true},
		"disjoint":                         {Range{1, 1}, Range{2, 3}, 0, false},
	} {
		v, ok := Highest(tc.a, tc.b)
		require.Equal(t, tc.ok, ok, name)
		if ok {
			require.Equal(t, tc.want, v, name)
		}
	}
}

func TestPeerRange(t *testing.T) {
	t.Parallel()
	p := &preamblepb.Preamble{Ranges: []*preamblepb.ComponentRange{{Component: "iou", Min: 1, Max: 2}}}
	require.Equal(t, Range{1, 2}, PeerRange(p, "iou"))
	require.Equal(t, DefaultRange, PeerRange(p, "view"), "a component the peer does not list")
	require.Equal(t, DefaultRange, PeerRange(nil, "iou"), "a peer without a preamble")
}

// unregisterComponentAlias removes the alias of name, so a test can restore the registry.
func unregisterComponentAlias(name string) {
	aliasMu.Lock()
	defer aliasMu.Unlock()
	delete(aliases, name)
}

// A peer of v0.31 names the Chaguar component fabricx, a peer of v1 chaguar: every binary reads
// either as the other, with or without the Chaguar platform.
func TestBuiltInChaguarAlias(t *testing.T) {
	t.Parallel()
	for listed, read := range map[string]string{"chaguar": "fabricx", "fabricx": "chaguar"} {
		peer := &preamblepb.Preamble{Ranges: []*preamblepb.ComponentRange{{Component: listed, Min: 2, Max: 3}}}
		require.Equal(t, Range{2, 3}, PeerRange(peer, read))
		v, ok := StatedVersion(map[string]uint32{listed: 2}, read)
		require.True(t, ok)
		require.Equal(t, uint32(2), v)
	}
	_, ok := ListedRange(&preamblepb.Preamble{Ranges: []*preamblepb.ComponentRange{{Component: "view", Min: 1, Max: 1}}}, "chaguar")
	require.False(t, ok, "a peer that lists neither name")
}

// TestComponentAlias changes process-wide state, so it runs alone.
func TestComponentAlias(t *testing.T) { //nolint:paralleltest
	RegisterComponentAlias("iou-new", "iou")
	t.Cleanup(func() { unregisterComponentAlias("iou") })

	onlyAlias := &preamblepb.Preamble{Ranges: []*preamblepb.ComponentRange{{Component: "iou-new", Min: 2, Max: 3}}}
	require.Equal(t, Range{2, 3}, PeerRange(onlyAlias, "iou"), "a peer that lists only the alias")
	both := &preamblepb.Preamble{Ranges: []*preamblepb.ComponentRange{{Component: "iou-new", Min: 2, Max: 3}, {Component: "iou", Min: 1, Max: 2}}}
	require.Equal(t, Range{1, 2}, PeerRange(both, "iou"), "the name wins over its alias")
	require.Equal(t, DefaultRange, PeerRange(onlyAlias, "view"))

	v, ok := StatedVersion(map[string]uint32{"iou-new": 3}, "iou")
	require.True(t, ok)
	require.Equal(t, uint32(3), v, "a version stated under the alias")
	v, ok = StatedVersion(map[string]uint32{"iou-new": 3, "iou": 2}, "iou")
	require.True(t, ok)
	require.Equal(t, uint32(2), v, "the name wins over its alias")
	_, ok = StatedVersion(map[string]uint32{"view": 1}, "iou")
	require.False(t, ok)

	require.Panics(t, func() { RegisterComponentAlias("iou-other", "iou") }, "a second alias for a name")
	require.Panics(t, func() { RegisterComponentAlias("iou-new", "view") }, "an alias registered twice")
	require.Panics(t, func() { RegisterComponentAlias("Bad/Name", "view") })
	require.Panics(t, func() { RegisterComponentAlias("view", "view") })
}

func TestFSCComponents(t *testing.T) {
	t.Parallel()
	require.Equal(t, []Component{
		{Name: "view", Range: Range{1, 1}},
		{Name: "fabric", Range: Range{2, 2}},
		{Name: "chaguar", Range: Range{2, 2}},
		{Name: "fabricx", Range: Range{2, 2}},
	}, FSCComponents)
}

// TestSetComponents changes process-wide state, so it runs alone and restores the default.
func TestSetComponents(t *testing.T) { //nolint:paralleltest
	t.Cleanup(func() { require.NoError(t, SetComponents(FSCComponents)) })

	require.NoError(t, SetComponents(append(FSCComponents, Component{Name: "iou", Range: Range{1, 2}})))
	r, ok := LocalRange("iou")
	require.True(t, ok)
	require.Equal(t, Range{1, 2}, r)
	p, err := decode(LocalBytes())
	require.NoError(t, err)
	require.Equal(t, Range{1, 2}, PeerRange(p, "iou"), "the preamble publishes the components")

	err = SetComponents([]Component{{Name: "iou", Range: Range{1, 1}}, {Name: "iou", Range: Range{2, 3}}})
	require.EqualError(t, err, "component [iou] registered twice: [1, 1] and [2, 3]")
	for _, bad := range []Component{{Name: "Iou", Range: Range{1, 1}}, {Name: "a/b", Range: Range{1, 1}}, {Name: "iou", Range: Range{0, 1}}, {Name: "iou", Range: Range{2, 1}}} {
		require.Error(t, SetComponents([]Component{bad}), bad)
	}
	_, ok = LocalRange("iou")
	require.True(t, ok, "a failed SetComponents keeps the components")
}

// TestRegisterComponent changes process-wide state, so it runs alone and restores the default.
func TestRegisterComponent(t *testing.T) { //nolint:paralleltest
	t.Cleanup(func() { require.NoError(t, SetComponents(FSCComponents)) })

	RegisterComponent("iou", Range{Min: 1, Max: 2})
	r, ok := LocalRange("iou")
	require.True(t, ok)
	require.Equal(t, Range{1, 2}, r)
	require.Len(t, Components(), len(FSCComponents)+1, "FSC's components stay")
	require.PanicsWithError(t, "component [iou] registered twice: [1, 2] and [2, 3]", func() { RegisterComponent("iou", Range{Min: 2, Max: 3}) })
	require.Panics(t, func() { RegisterComponent("view", Range{Min: 1, Max: 2}) }, "an FSC component cannot be registered again")
	require.Panics(t, func() { RegisterComponent("Bad/Name", Range{Min: 1, Max: 1}) })
	require.Panics(t, func() { RegisterComponent("empty", Range{Min: 3, Max: 2}) }, "an empty range")
}
