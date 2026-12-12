/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package network

import (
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

func (stubConfigService) DriverName() string         { return "generic" }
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
		func(_ driver.FabricNetworkService, _ config.Network, name string, _ bool) (driver.Channel, error) {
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
	_, err := n.Channel("a")
	require.NoError(t, err)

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
		_, err := n.Channel(name)
		require.NoError(t, err)
	}

	require.ErrorContains(t, n.Close(), "close exploded")
	assert.True(t, failing.closed)
	assert.True(t, healthy.closed)
}

// TestNetworkClose_KeepsClosedChannels checks a lookup while Close runs, as a committer still
// processing a block makes, gets the closed channel instead of opening a new one.
func TestNetworkClose_KeepsClosedChannels(t *testing.T) {
	t.Parallel()

	ch := &stubChannel{}
	n, allocated := newTestNetwork(t, map[string]*stubChannel{"a": ch})
	_, err := n.Channel("a")
	require.NoError(t, err)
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
		func(driver.FabricNetworkService, config.Network, string, bool) (driver.Channel, error) {
			close(entered)
			<-release
			return ch, nil
		})
	require.NoError(t, err)

	opened := make(chan error, 1)
	go func() {
		_, err := n.Channel("a")
		opened <- err
	}()
	<-entered

	closed := make(chan error, 1)
	go func() { closed <- n.Close() }()
	select {
	case <-closed:
		t.Fatal("Close returned while channel [a] was still being opened")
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
		func(_ driver.FabricNetworkService, _ config.Network, name string, _ bool) (driver.Channel, error) {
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
		_, err := n.Channel("slow")
		slowDone <- err
	}()
	<-entered

	fastDone := make(chan error, 1)
	go func() {
		_, err := n.Channel("fast")
		fastDone <- err
	}()
	select {
	case err := <-fastDone:
		require.NoError(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("opening channel [fast] waited for channel [slow]")
	}
	release <- struct{}{}
	require.NoError(t, <-slowDone)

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
