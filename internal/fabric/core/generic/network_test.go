/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package generic

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

// The fakes embed their driver interface: Network only reaches a few methods, and an
// unimplemented one nil-panics rather than silently returning a zero value.

type stubConfigService struct {
	driver.ConfigService
}

func (stubConfigService) DriverName() string         { return "generic" }
func (stubConfigService) IsChannelQuiet(string) bool { return false }
func (stubConfigService) DefaultChannel() string     { return "a" }
func (stubConfigService) ChannelIDs() []string       { return []string{"a", "b"} }

type stubChannel struct {
	driver.Channel

	closeErr error
	closed   bool
}

func (c *stubChannel) Close() error {
	c.closed = true

	return c.closeErr
}

// newTestNetwork builds a Network whose NewChannel hands out the given channels and records
// every name it is asked to allocate.
func newTestNetwork(t *testing.T, channels map[string]*stubChannel) (*Network, *[]string) {
	t.Helper()

	var allocated []string
	n, err := NewNetwork("net", stubConfigService{}, nil, nil, nil, nil,
		func(ctx context.Context, _ driver.FabricNetworkService, name string, _ bool) (driver.Channel, error) {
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

// Channel looks channels up: an opened one is returned, a configured one that is not open fails
// with "is not open", and one that is not configured fails too. No lookup opens a channel.
func TestNetworkChannel_LooksUp(t *testing.T) {
	t.Parallel()

	a := &stubChannel{}
	n, allocated := newTestNetwork(t, map[string]*stubChannel{"a": a, "b": {}})

	_, err := n.Channel("b")
	require.EqualError(t, err, "channel [b] is not open")
	_, err = n.Ledger("b")
	require.EqualError(t, err, "channel [b] is not open")
	_, err = n.Committer("b")
	require.EqualError(t, err, "channel [b] is not open")
	_, err = n.Channel("x")
	require.EqualError(t, err, "channel [x] is not configured on network [net]")

	require.NoError(t, n.Open(t.Context(), ""), "the empty name opens the default channel")
	ch, err := n.Channel("")
	require.NoError(t, err)
	require.Same(t, a, ch)
	require.NoError(t, n.Open(t.Context(), "a"), "opening an open channel does nothing")
	assert.Equal(t, []string{"a"}, *allocated)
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

// A lookup does not wait for a channel being opened.
func TestNetworkChannel_DoesNotWaitForOpen(t *testing.T) {
	t.Parallel()

	opening, release := make(chan struct{}), make(chan struct{})
	n, err := NewNetwork("net", stubConfigService{}, nil, nil, nil, nil,
		func(_ context.Context, _ driver.FabricNetworkService, name string, _ bool) (driver.Channel, error) {
			if name == "b" {
				close(opening)
				<-release
			}
			return &stubChannel{}, nil
		})
	require.NoError(t, err)
	require.NoError(t, n.Open(t.Context(), "a"))

	var wg sync.WaitGroup
	wg.Go(func() { assert.NoError(t, n.Open(t.Context(), "b")) })
	<-opening
	done := make(chan error, 1)
	go func() { _, err := n.Channel("a"); done <- err }()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("Channel waited for the open of another channel")
	}
	close(release)
	wg.Wait()
}
