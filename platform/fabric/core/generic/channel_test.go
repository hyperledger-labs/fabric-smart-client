/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package generic

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	xprotoutil "github.com/Chaguar/common/protoutil"
	"github.com/hyperledger/fabric-protos-go-apiv2/common"
	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

// blockLedger serves block 0 as block, or fails with err. A non-nil wait blocks
// every read until it is closed or the read's context ends.
type blockLedger struct {
	driver.Ledger
	mu    sync.Mutex
	block *common.Block
	err   error
	calls int
	// cancelled counts the reads that ended because their context did.
	cancelled int
	wait      chan struct{}
}

func (l *blockLedger) set(block *common.Block, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.block, l.err = block, err
}

func (l *blockLedger) cancelledReads() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cancelled
}

func (l *blockLedger) count() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.calls
}

// block0 is a driver.Block that exposes the header of the block it wraps, as the
// ledgers of both platforms do.
type block0 struct {
	driver.Block
	b *common.Block
}

func (b *block0) GetHeader() *common.BlockHeader { return b.b.GetHeader() }

func (l *blockLedger) GetBlockByNumber(ctx context.Context, number uint64) (driver.Block, error) {
	l.mu.Lock()
	l.calls++
	l.mu.Unlock()
	if l.wait != nil {
		select {
		case <-l.wait:
		case <-ctx.Done():
			l.mu.Lock()
			l.cancelled++
			l.mu.Unlock()
			return nil, ctx.Err()
		}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if number != 0 {
		return nil, errors.Errorf("unexpected block [%d]", number)
	}
	if l.err != nil {
		return nil, l.err
	}
	return &block0{b: l.block}, nil
}

func TestChannelKey(t *testing.T) {
	t.Parallel()
	header := &common.BlockHeader{Number: 0, DataHash: []byte("data")}
	ledger := &blockLedger{err: errors.New("unavailable")}
	c := &Channel{ChannelName: "ch1", Platform: "generic", LedgerService: ledger}

	_, err := c.ChannelKey(t.Context())
	require.ErrorContains(t, err, "failed reading block 0 of channel [ch1]: unavailable")

	// The failure is reported without another read until the retry time.
	ledger.set(&common.Block{Header: header}, nil)
	_, err = c.ChannelKey(t.Context())
	require.ErrorContains(t, err, "unavailable")
	require.Equal(t, 1, ledger.count())

	c.keyMu.Lock()
	c.keyRetryAt = time.Time{}
	c.keyMu.Unlock()
	key, err := c.ChannelKey(t.Context())
	require.NoError(t, err)
	require.Equal(t, &driver.ChannelKey{Platform: "generic", Channel: "ch1", GenesisHash: xprotoutil.BlockHeaderHash(header)}, key)

	// The key is read once, and callers get a copy.
	key.GenesisHash[0] ^= 0xff
	again, err := c.ChannelKey(t.Context())
	require.NoError(t, err)
	require.Equal(t, xprotoutil.BlockHeaderHash(header), again.GenesisHash)
	require.Equal(t, 2, ledger.count())
}

// A caller that gives up does not cancel the read while another caller still waits
// for it, and that caller gets the key of the one shared read.
func TestChannelKey_CallerLeaves(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ledger := &blockLedger{block: &common.Block{Header: &common.BlockHeader{}}, wait: make(chan struct{})}
		c := &Channel{ChannelName: "ch1", LedgerService: ledger}

		ctx, cancel := context.WithCancel(t.Context())
		first := make(chan error, 1)
		go func() { _, err := c.ChannelKey(ctx); first <- err }()
		second := make(chan error, 1)
		go func() { _, err := c.ChannelKey(t.Context()); second <- err }()
		synctest.Wait()

		cancel()
		require.ErrorIs(t, <-first, context.Canceled)
		synctest.Wait()
		require.Zero(t, ledger.cancelledReads())

		close(ledger.wait)
		require.NoError(t, <-second)
		require.Equal(t, 1, ledger.count())
	})
}

// Once every caller has given up, the read is cancelled and its failure is not
// recorded, so the next caller reads again.
func TestChannelKey_AllCallersLeave(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ledger := &blockLedger{block: &common.Block{Header: &common.BlockHeader{}}, wait: make(chan struct{})}
		c := &Channel{ChannelName: "ch1", LedgerService: ledger}

		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { _, err := c.ChannelKey(ctx); done <- err }()
		synctest.Wait()
		cancel()
		require.ErrorIs(t, <-done, context.Canceled)
		synctest.Wait()
		require.Equal(t, 1, ledger.cancelledReads())

		close(ledger.wait)
		_, err := c.ChannelKey(t.Context())
		require.NoError(t, err)
		require.Equal(t, 2, ledger.count())
	})
}

func TestChannelKey_NoHeader(t *testing.T) {
	t.Parallel()
	c := &Channel{ChannelName: "ch1", LedgerService: &blockLedger{block: &common.Block{}}}

	_, err := c.ChannelKey(t.Context())
	require.ErrorContains(t, err, "block 0 of channel [ch1] has no header")
}
