/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package config_test

import (
	"context"
	"sync"
	"testing"
	"time"

	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	"github.com/stretchr/testify/require"

	channelconfig "github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/channel/config"
	"github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/channel/config/mock"
	fconfig "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/config"
	fdrivermock "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/mock"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/protoutil"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/services/queryservice"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
)

// configEnvelope returns a config transaction carrying sequence seq.
func configEnvelope(seq uint64) *cb.Envelope {
	cenv := &cb.ConfigEnvelope{Config: &cb.Config{Sequence: seq}}
	payload := &cb.Payload{Data: protoutil.MarshalOrPanic(cenv)}
	return &cb.Envelope{Payload: protoutil.MarshalOrPanic(payload)}
}

// block returns a block whose metadata names lastConfig as its last config
// block, holding env if it is not nil.
func block(lastConfig uint64, env *cb.Envelope) *cb.Block {
	obm := &cb.OrdererBlockMetadata{LastConfig: &cb.LastConfig{Index: lastConfig}}
	md := make([][]byte, len(cb.BlockMetadataIndex_name))
	md[cb.BlockMetadataIndex_SIGNATURES] = protoutil.MarshalOrPanic(&cb.Metadata{Value: protoutil.MarshalOrPanic(obm)})
	b := &cb.Block{Data: &cb.BlockData{}, Metadata: &cb.BlockMetadata{Metadata: md}}
	if env != nil {
		b.Data.Data = [][]byte{protoutil.MarshalOrPanic(env)}
	}
	return b
}

// ledgerOf serves blocks as the channel's ledger.
func ledgerOf(blocks ...*cb.Block) *mock.Ledger {
	l := &mock.Ledger{}
	l.HeightReturns(uint64(len(blocks)), nil)
	l.GetBlockByNumberCalls(func(_ context.Context, n uint64) (*cb.Block, error) {
		if n >= uint64(len(blocks)) {
			return nil, errors.Errorf("no block [%d]", n)
		}
		return blocks[n], nil
	})
	return l
}

// committedConfigs is a ledger with configs 0, 1 and 2 in blocks 0, 2 and 3.
func committedConfigs() *mock.Ledger {
	return ledgerOf(
		block(0, configEnvelope(0)),
		block(0, nil),
		block(2, configEnvelope(1)),
		block(3, configEnvelope(2)),
		block(3, nil),
	)
}

// startMonitor runs a monitor whose committer reports the config at sequence 0
// first and the one at sequence latest afterwards. It returns a function
// listing the sequences membership was updated with, and one that waits for
// three more polls, so a test can check that nothing more gets applied.
func startMonitor(t *testing.T, ledger channelconfig.Ledger, latest uint64) (applied func() []uint64, morePolls func()) {
	t.Helper()
	queryService := &mock.QueryService{}
	queryService.GetConfigTransactionReturnsOnCall(0, &queryservice.ConfigTransactionInfo{Envelope: configEnvelope(0), Version: 0}, nil)
	queryService.GetConfigTransactionReturns(&queryservice.ConfigTransactionInfo{Envelope: configEnvelope(latest), Version: latest}, nil)

	var mu sync.Mutex
	var updates []uint64
	membership := &mock.MembershipService{}
	membership.UpdateWithCalls(func(env *cb.Envelope, _ fconfig.Network, configure func(string, []*grpcconn.ConnectionConfig) error) error {
		// Runs on the monitor goroutine, where require cannot stop the test.
		payload, err := protoutil.UnmarshalPayload(env.Payload)
		if err != nil {
			t.Errorf("unmarshal payload: %v", err)
			return err
		}
		cenv, err := protoutil.UnmarshalConfigEnvelope(payload.Data)
		if err != nil {
			t.Errorf("unmarshal config envelope: %v", err)
			return err
		}
		mu.Lock()
		defer mu.Unlock()
		updates = append(updates, cenv.GetConfig().GetSequence())
		return configure("", nil)
	})

	monitor, err := channelconfig.NewChannelConfigMonitor(
		&channelconfig.Config{PollInterval: 10 * time.Millisecond, InitialRetryDelay: time.Millisecond, MaxRetryDelay: time.Millisecond},
		queryService, membership, &mock.OrderingService{}, ledger, &fdrivermock.ConfigService{}, "testnet", "mychannel",
	)
	require.NoError(t, err)
	require.NoError(t, monitor.Start(t.Context()))
	t.Cleanup(func() { require.NoError(t, monitor.Stop()) })

	applied = func() []uint64 {
		mu.Lock()
		defer mu.Unlock()
		return append([]uint64(nil), updates...)
	}
	morePolls = func() {
		n := queryService.GetConfigTransactionCallCount()
		require.Eventually(t, func() bool { return queryService.GetConfigTransactionCallCount() >= n+3 }, 2*time.Second, 10*time.Millisecond)
	}
	return applied, morePolls
}

// TestMonitorCatchesUpOnSkippedConfigs covers two config updates committing
// between two polls: membership validates each config against its predecessor,
// so the one in between is fetched from the ledger and applied first.
func TestMonitorCatchesUpOnSkippedConfigs(t *testing.T) {
	t.Parallel()
	applied, morePolls := startMonitor(t, committedConfigs(), 2)

	require.Eventually(t, func() bool { return len(applied()) >= 3 }, 2*time.Second, 10*time.Millisecond)
	morePolls()
	require.Equal(t, []uint64{0, 1, 2}, applied())
}

// TestMonitorCatchesUpWithALaggingLedger covers a ledger that does not hold
// the latest config yet: the monitor applies what the ledger holds, and the
// latest config, now next in line, on a later poll.
func TestMonitorCatchesUpWithALaggingLedger(t *testing.T) {
	t.Parallel()
	applied, morePolls := startMonitor(t, committedConfigs(), 3)

	require.Eventually(t, func() bool { return len(applied()) >= 4 }, 2*time.Second, 10*time.Millisecond)
	morePolls()
	require.Equal(t, []uint64{0, 1, 2, 3}, applied())
}

// TestMonitorRejectsALedgerThatLies covers blocks a faulty or malicious
// committer could serve: the catch-up fails without applying anything, and
// without looping or panicking.
func TestMonitorRejectsALedgerThatLies(t *testing.T) {
	t.Parallel()
	for name, tail := range map[string][]*cb.Block{
		"last config after the block": {block(7, nil)},
		"no last config":              {{Metadata: &cb.BlockMetadata{Metadata: [][]byte{protoutil.MarshalOrPanic(&cb.Metadata{Value: protoutil.MarshalOrPanic(&cb.OrdererBlockMetadata{})})}}}},
		"no metadata":                 {{}},
		"no config transaction":       {block(1, nil)},
		"repeated sequence":           {block(1, configEnvelope(2)), block(2, configEnvelope(2))},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ledger := ledgerOf(append([]*cb.Block{block(0, configEnvelope(0))}, tail...)...)
			applied, _ := startMonitor(t, ledger, 2)

			require.Eventually(t, func() bool { return ledger.HeightCallCount() >= 3 }, 2*time.Second, 10*time.Millisecond)
			require.Equal(t, []uint64{0}, applied())
		})
	}
}

// TestMonitorRejectsALastConfigAtTheHeight covers a block naming the block at
// the reported height as its last config. The ledger serves that block anyway,
// and a walk that followed it would read it again and again. The block is
// refused before it is read: every attempt reads the height and one block.
func TestMonitorRejectsALastConfigAtTheHeight(t *testing.T) {
	t.Parallel()
	ledger := ledgerOf(block(0, configEnvelope(0)), block(2, nil), block(2, configEnvelope(2)))
	ledger.HeightReturns(2, nil)
	applied, _ := startMonitor(t, ledger, 2)

	require.Eventually(t, func() bool { return ledger.HeightCallCount() >= 3 }, 2*time.Second, 10*time.Millisecond)
	// Blocks first: an attempt reads the height before its block.
	blocks := ledger.GetBlockByNumberCallCount()
	require.LessOrEqual(t, blocks, ledger.HeightCallCount())
	require.Equal(t, []uint64{0}, applied())
}

// TestMonitorCatchesUpWithALedgerAhead covers a ledger that already holds a
// config the query service does not report yet: the monitor stops at the
// reported one, so it does not apply that config a second time later.
func TestMonitorCatchesUpWithALedgerAhead(t *testing.T) {
	t.Parallel()
	ledger := ledgerOf(
		block(0, configEnvelope(0)),
		block(0, nil),
		block(2, configEnvelope(1)),
		block(3, configEnvelope(2)),
		block(4, configEnvelope(3)),
	)
	applied, morePolls := startMonitor(t, ledger, 2)

	require.Eventually(t, func() bool { return len(applied()) >= 3 }, 2*time.Second, 10*time.Millisecond)
	morePolls()
	require.Equal(t, []uint64{0, 1, 2}, applied())
}

// chainOf is a ledger holding configs 0 to n, each in a block of its own.
func chainOf(n uint64) *mock.Ledger {
	blocks := make([]*cb.Block, 0, n+1)
	for seq := range n + 1 {
		blocks = append(blocks, block(seq, configEnvelope(seq)))
	}
	return ledgerOf(blocks...)
}

// TestMonitorCatchUpIsCapped covers a committer reporting more missing configs
// than the cap. The height and the reported sequence both come from the
// committer, so only the cap bounds what one catch-up reads and holds; a node
// that is that far behind loads the latest configuration when it restarts.
func TestMonitorCatchUpIsCapped(t *testing.T) {
	t.Parallel()
	t.Run("at the cap", func(t *testing.T) {
		t.Parallel()
		applied, _ := startMonitor(t, chainOf(channelconfig.MaxCatchUp), channelconfig.MaxCatchUp)

		require.Eventually(t, func() bool { return len(applied()) == channelconfig.MaxCatchUp+1 }, 2*time.Second, 10*time.Millisecond)
	})
	t.Run("past the cap", func(t *testing.T) {
		t.Parallel()
		ledger := chainOf(channelconfig.MaxCatchUp + 1)
		applied, _ := startMonitor(t, ledger, channelconfig.MaxCatchUp+1)

		require.Eventually(t, func() bool { return ledger.HeightCallCount() >= 3 }, 2*time.Second, 10*time.Millisecond)
		require.Equal(t, []uint64{0}, applied())
	})
}
