/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package rwset

import (
	"context"
	stderrors "errors"
	"fmt"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	rwsetfake "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/rwset/fake"
	rwsetmock "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/rwset/mock"
	fdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

func TestRequestID(t *testing.T) {
	t.Parallel()
	req := &request{id: "tx1"}
	require.Equal(t, "tx1", req.ID())
}

func TestProcessorManagerConfigurationHelpers(t *testing.T) {
	t.Parallel()

	pm := NewProcessorManager(nil, nil)

	custom := &rwsetmock.Processor{}
	require.NoError(t, pm.AddProcessor("ns1", custom))
	require.Same(t, custom, pm.processors["ns1"])

	defaultP := &rwsetmock.Processor{}
	require.NoError(t, pm.SetDefaultProcessor(defaultP))
	require.Same(t, defaultP, pm.defaultProcessor)

	// AddChannelProcessor creates the per-channel map on first use for a channel.
	require.NoError(t, pm.AddChannelProcessor("ch1", "ns2", custom))
	require.Same(t, custom, pm.channelProcessors["ch1"]["ns2"])

	second := &rwsetmock.Processor{}
	require.NoError(t, pm.AddChannelProcessor("ch1", "ns3", second))
	require.Same(t, custom, pm.channelProcessors["ch1"]["ns2"])
	require.Same(t, second, pm.channelProcessors["ch1"]["ns3"])
}

func TestProcessorManagerProcessByID(t *testing.T) {
	t.Parallel()

	t.Run("channel provider error", func(t *testing.T) {
		t.Parallel()
		channelProvider := &rwsetfake.ChannelProvider{ChannelErr: stderrors.New("channel-failed")}
		pm := NewProcessorManager(
			channelProvider,
			nil,
		)
		err := pm.ProcessByID(t.Context(), "ch1", "tx1")
		require.Error(t, err)
		require.ErrorContains(t, err, "failed getting channel")
	})

	t.Run("no entry found", func(t *testing.T) {
		t.Parallel()
		loader := &rwsetmock.RWSetLoader{}
		channelProvider := &rwsetfake.ChannelProvider{ChannelValue: newFakeChannel(false, false, loader)}
		pm := NewProcessorManager(
			channelProvider,
			nil,
		)
		require.NoError(t, pm.ProcessByID(t.Context(), "ch1", "tx1"))
		require.Equal(t, 0, loader.GetRWSetFromEvnCallCount())
		require.Equal(t, 0, loader.GetRWSetFromETxCallCount())
	})

	t.Run("extraction error", func(t *testing.T) {
		t.Parallel()
		loader := &rwsetmock.RWSetLoader{}
		loader.GetRWSetFromEvnReturns(nil, nil, stderrors.New("extract-failed"))
		channelProvider := &rwsetfake.ChannelProvider{ChannelValue: newFakeChannel(true, false, loader)}
		pm := NewProcessorManager(
			channelProvider,
			nil,
		)
		err := pm.ProcessByID(t.Context(), "ch1", "tx1")
		require.Error(t, err)
		require.ErrorContains(t, err, "failed extraction")
	})

	t.Run("custom and default processors are used", func(t *testing.T) {
		t.Parallel()
		rws := &rwsetfake.RWSet{NamespacesList: []driver.Namespace{"ns-custom", "ns-default"}}
		tx := &rwsetfake.ProcessTransaction{IDValue: "tx1", NetworkValue: "network", ChannelValue: "ch1", Function: "invoke", Args: []string{"a"}}
		custom := &rwsetmock.Processor{}
		defaultP := &rwsetmock.Processor{}
		loader := &rwsetmock.RWSetLoader{}
		loader.GetRWSetFromEvnReturns(rws, tx, nil)
		channelProvider := &rwsetfake.ChannelProvider{ChannelValue: newFakeChannel(true, false, loader)}

		pm := NewProcessorManager(
			channelProvider,
			defaultP,
		)
		require.NoError(t, pm.AddProcessor("ns-custom", custom))
		require.NoError(t, pm.ProcessByID(t.Context(), "ch1", "tx1"))

		require.Equal(t, 1, custom.ProcessCallCount())
		_, req, processTX, _, ns := custom.ProcessArgsForCall(0)
		require.Equal(t, "tx1", req.ID())
		require.Equal(t, "tx1", processTX.ID())
		require.Equal(t, "ns-custom", ns)

		require.Equal(t, 1, defaultP.ProcessCallCount())
		_, req, _, _, ns = defaultP.ProcessArgsForCall(0)
		require.Equal(t, "tx1", req.ID())
		require.Equal(t, "ns-default", ns)
		require.Equal(t, 1, rws.DoneCalls)
	})

	t.Run("etx path and processor error", func(t *testing.T) {
		t.Parallel()
		rws := &rwsetfake.RWSet{NamespacesList: []driver.Namespace{"ns1"}}
		tx := &rwsetfake.ProcessTransaction{IDValue: "tx1", NetworkValue: "network", ChannelValue: "ch1"}
		loader := &rwsetmock.RWSetLoader{}
		loader.GetRWSetFromETxReturns(rws, tx, nil)
		channelProvider := &rwsetfake.ChannelProvider{ChannelValue: newFakeChannel(false, true, loader)}
		processor := &rwsetmock.Processor{}
		processor.ProcessReturns(stderrors.New("process-failed"))
		pm := NewProcessorManager(
			channelProvider,
			processor,
		)
		err := pm.ProcessByID(t.Context(), "ch1", "tx1")
		require.ErrorContains(t, err, "process-failed")
		require.Equal(t, 1, rws.DoneCalls)
	})
}

func newFakeChannel(envExists, txExists bool, loader fdriver.RWSetLoader) *rwsetfake.Channel {
	return &rwsetfake.Channel{
		EnvelopeServiceValue:    &rwsetfake.EnvelopeService{ExistsValue: envExists},
		TransactionServiceValue: &rwsetfake.EndorserTransactionService{ExistsValue: txExists},
		RWSetLoaderValue:        loader,
	}
}

// Registration stays open for the manager's lifetime, so an application may
// register a processor while the committer dispatches a transaction on another
// goroutine. Run under -race, this fails if the registries are unguarded.
func TestProcessorManagerConcurrentRegistrationAndDispatch(t *testing.T) {
	t.Parallel()

	// rwsetfake.RWSet counts Done calls without synchronisation, so each
	// dispatch gets its own fake: the contention under test is the manager's
	// registries, not the fixture's counter.
	loader := &rwsetmock.RWSetLoader{}
	loader.GetRWSetFromEvnCalls(func(context.Context, string) (fdriver.RWSet, fdriver.ProcessTransaction, error) {
		return &rwsetfake.RWSet{NamespacesList: []driver.Namespace{"ns1"}},
			&rwsetfake.ProcessTransaction{IDValue: "tx1", ChannelValue: "ch1"},
			nil
	})
	channelProvider := &rwsetfake.ChannelProvider{ChannelValue: newFakeChannel(true, false, loader)}

	pm := NewProcessorManager(channelProvider, &rwsetmock.Processor{})

	var wg sync.WaitGroup
	for i := range 50 {
		wg.Go(func() {
			require.NoError(t, pm.ProcessByID(t.Context(), "ch1", "tx1"))
		})
		wg.Go(func() {
			require.NoError(t, pm.AddProcessor(fmt.Sprintf("ns%d", i), &rwsetmock.Processor{}))
		})
		wg.Go(func() {
			require.NoError(t, pm.AddChannelProcessor("ch1", fmt.Sprintf("ns%d", i), &rwsetmock.Processor{}))
		})
		wg.Go(func() {
			require.NoError(t, pm.SetDefaultProcessor(&rwsetmock.Processor{}))
		})
	}
	wg.Wait()
}

// A processor's Process call is arbitrary application code, so it must not run
// with the registry locked: a processor that registers another processor would
// otherwise deadlock.
func TestProcessorManagerProcessMayRegister(t *testing.T) {
	t.Parallel()

	rws := &rwsetfake.RWSet{NamespacesList: []driver.Namespace{"ns1"}}
	tx := &rwsetfake.ProcessTransaction{IDValue: "tx1", ChannelValue: "ch1"}
	loader := &rwsetmock.RWSetLoader{}
	loader.GetRWSetFromEvnReturns(rws, tx, nil)
	channelProvider := &rwsetfake.ChannelProvider{ChannelValue: newFakeChannel(true, false, loader)}

	pm := NewProcessorManager(channelProvider, nil)

	reentrant := &rwsetmock.Processor{}
	reentrant.ProcessCalls(func(_ context.Context, _ fdriver.Request, _ fdriver.ProcessTransaction, _ fdriver.RWSet, _ string) error {
		return pm.AddProcessor("ns-from-processor", &rwsetmock.Processor{})
	})
	require.NoError(t, pm.AddProcessor("ns1", reentrant))

	require.NoError(t, pm.ProcessByID(t.Context(), "ch1", "tx1"))
	_, ok := pm.processor("ns-from-processor")
	require.True(t, ok)
}
