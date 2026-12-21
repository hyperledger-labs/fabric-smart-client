/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package network

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/config"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

// The fakes embed their driver interface: Network only reaches a few methods, and an
// unimplemented one nil-panics rather than silently returning a zero value.

type stubConfigService struct {
	config.Network
}

func (stubConfigService) DriverName() string         { return "fabric" }
func (stubConfigService) IsChannelQuiet(string) bool { return false }
func (stubConfigService) ChannelIDs() []string       { return []string{"a", "b"} }
func (stubConfigService) DefaultChannel() string     { return "fast" }

type stubChannel struct {
	driver.Channel

	closeErr error
	closed   bool
	onClose  func()
}

func (c *stubChannel) Close() error {
	c.closed = true
	if c.onClose != nil {
		c.onClose()
	}

	return c.closeErr
}

// newTestNetwork builds a Network whose NewChannel hands out the given channels and records
// every name it is asked to allocate.
func newTestNetwork(t *testing.T, channels map[string]*stubChannel) (*Network, *[]string) {
	t.Helper()

	var allocated []string
	n, err := NewNetwork("net", stubConfigService{}, nil, nil, nil, nil,
		func(ctx context.Context, _ driver.FabricNetworkService, _ config.Network, name string, _ bool) (driver.Channel, error) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			allocated = append(allocated, name)

			return channels[name], nil
		})
	require.NoError(t, err)

	return n, &allocated
}

// TestNetworkClose_OnlyOpenedChannels checks Close closes the opened channels without
// allocating the ones never opened.
func TestNetworkClose_OnlyOpenedChannels(t *testing.T) {
	t.Parallel()

	opened, unopened := &stubChannel{}, &stubChannel{}
	n, allocated := newTestNetwork(t, map[string]*stubChannel{"a": opened, "b": unopened})
	require.NoError(t, n.Open(t.Context(), "a"))

	require.NoError(t, n.Close())

	assert.True(t, opened.closed)
	assert.False(t, unopened.closed)
	assert.Equal(t, []string{"a"}, *allocated)
}

// TestNetworkClose_ChannelCloseFails checks a channel that fails to close does not prevent
// closing the others and is reported.
func TestNetworkClose_ChannelCloseFails(t *testing.T) {
	t.Parallel()

	failing := &stubChannel{closeErr: errors.New("close exploded")}
	healthy := &stubChannel{}
	n, _ := newTestNetwork(t, map[string]*stubChannel{"a": failing, "b": healthy})
	for _, name := range []string{"a", "b"} {
		require.NoError(t, n.Open(t.Context(), name))
	}

	require.ErrorContains(t, n.Close(), "close exploded")
	assert.True(t, failing.closed)
	assert.True(t, healthy.closed)
}

// closingMembership is a local membership that records whether it was closed.
type closingMembership struct {
	driver.LocalMembership
	closed bool
}

func (m *closingMembership) Close() error {
	m.closed = true
	return nil
}

// TestNetworkClose_ClosesLocalMembership checks Close also closes a local membership that
// implements io.Closer, which stops its identity provisioning.
func TestNetworkClose_ClosesLocalMembership(t *testing.T) {
	t.Parallel()

	lm := &closingMembership{}
	n, err := NewNetwork("net", stubConfigService{}, nil, lm, nil, nil, nil)
	require.NoError(t, err)

	require.NoError(t, n.Close())
	assert.True(t, lm.closed)
}

// TestNetworkClose_KeepsClosedChannels checks a lookup while Close runs, as a committer still
// processing a block makes, gets the closed channel instead of opening a new one.
func TestNetworkClose_KeepsClosedChannels(t *testing.T) {
	t.Parallel()

	ch := &stubChannel{}
	n, allocated := newTestNetwork(t, map[string]*stubChannel{"a": ch})
	require.NoError(t, n.Open(t.Context(), "a"))
	var late driver.Channel
	ch.onClose = func() { late, _ = n.Channel("a") }

	require.NoError(t, n.Close())

	assert.Same(t, ch, late)
	assert.Equal(t, []string{"a"}, *allocated)
}

// TestNetworkClose_WaitsForChannelBeingOpened checks Close closes a channel that is still being
// opened when Close starts, instead of leaving it open.
func TestNetworkClose_WaitsForChannelBeingOpened(t *testing.T) {
	t.Parallel()

	entered, release := make(chan struct{}), make(chan struct{})
	ch := &stubChannel{}
	n, err := NewNetwork("net", stubConfigService{}, nil, nil, nil, nil,
		func(context.Context, driver.FabricNetworkService, config.Network, string, bool) (driver.Channel, error) {
			close(entered)
			<-release
			return ch, nil
		})
	require.NoError(t, err)

	opened := make(chan error, 1)
	go func() {
		opened <- n.Open(t.Context(), "a")
	}()
	<-entered

	closed := make(chan error, 1)
	go func() { closed <- n.Close() }()
	select {
	case err := <-closed:
		t.Fatalf("Close returned (%v) while channel [a] was still being opened", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	require.NoError(t, <-opened)
	require.NoError(t, <-closed)
	assert.True(t, ch.closed)
}

// TestNetworkChannel_BuildsDoNotBlockOtherChannels checks a channel still being opened does not
// hold up opening another one, and that a channel is opened once.
func TestNetworkChannel_BuildsDoNotBlockOtherChannels(t *testing.T) {
	t.Parallel()

	entered, release := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() { close(release) }) // frees the slow open if the test fails first
	var opened []string
	n, err := NewNetwork("net", stubConfigService{}, nil, nil, nil, nil,
		func(_ context.Context, _ driver.FabricNetworkService, _ config.Network, name string, _ bool) (driver.Channel, error) {
			if name == "slow" {
				close(entered)
				<-release
			} else {
				opened = append(opened, name)
			}
			return &stubChannel{}, nil
		})
	require.NoError(t, err)

	slowDone := make(chan error, 1)
	go func() {
		slowDone <- n.Open(t.Context(), "slow")
	}()
	<-entered

	fastDone := make(chan error, 1)
	go func() {
		fastDone <- n.Open(t.Context(), "fast")
	}()
	select {
	case err := <-fastDone:
		require.NoError(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("opening channel [fast] waited for channel [slow]")
	}
	release <- struct{}{}
	require.NoError(t, <-slowDone)

	require.NoError(t, n.Open(t.Context(), "fast"), "opening an open channel does nothing")
	first, err := n.Channel("fast")
	require.NoError(t, err)
	again, err := n.Channel("fast")
	require.NoError(t, err)
	assert.Same(t, first, again)
	byDefault, err := n.Channel("")
	require.NoError(t, err)
	assert.Same(t, first, byDefault, "the default channel shares the instance of its name")
	assert.Equal(t, []string{"fast"}, opened)
}

// Channel looks channels up: a configured channel that is not open fails with "is not open", and
// one that is not configured fails too. No lookup opens a channel.
func TestNetworkChannel_LooksUp(t *testing.T) {
	t.Parallel()

	n, allocated := newTestNetwork(t, map[string]*stubChannel{"a": {}, "b": {}})

	_, err := n.Channel("b")
	require.EqualError(t, err, "channel [b] is not open")
	_, err = n.Channel("x")
	require.EqualError(t, err, "channel [x] is not configured on network [net]")
	assert.Empty(t, *allocated)
}

// A cancelled context fails Open, which leaves the channel closed, and a later Open opens it.
func TestNetworkOpen_CancelledContext(t *testing.T) {
	t.Parallel()

	n, allocated := newTestNetwork(t, map[string]*stubChannel{"a": {}})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	require.ErrorIs(t, n.Open(ctx, "a"), context.Canceled)
	_, err := n.Channel("a")
	require.EqualError(t, err, "channel [a] is not open")

	require.NoError(t, n.Open(t.Context(), "a"))
	assert.Equal(t, []string{"a"}, *allocated)
}
