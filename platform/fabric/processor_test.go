/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fabric

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	fdrivermock "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

type mockProcessor struct {
	ProcessCount int
	LastError    error
	LastReq      driver.Request
	LastTx       driver.ProcessTransaction
	LastRws      *RWSet
	LastNs       string
}

func (m *mockProcessor) Process(_ context.Context, req driver.Request, tx driver.ProcessTransaction, rws *RWSet, ns string) error {
	m.ProcessCount++
	m.LastReq = req
	m.LastTx = tx
	m.LastRws = rws
	m.LastNs = ns
	return m.LastError
}

type mockProcessorManagerInner struct {
	driver.ProcessorManager
	AddProcessorCount        int
	SetDefaultProcessorCount int
	AddChannelProcessorCount int
	LastError                error

	LastProcessor driver.Processor
}

func (m *mockProcessorManagerInner) AddProcessor(_ string, p driver.Processor) error {
	m.AddProcessorCount++
	m.LastProcessor = p
	return m.LastError
}

func (m *mockProcessorManagerInner) SetDefaultProcessor(p driver.Processor) error {
	m.SetDefaultProcessorCount++
	m.LastProcessor = p
	return m.LastError
}

func (m *mockProcessorManagerInner) AddChannelProcessor(_, _ string, p driver.Processor) error {
	m.AddChannelProcessorCount++
	m.LastProcessor = p
	return m.LastError
}

type mockProcessTx struct {
	driver.ProcessTransaction
}

type mockReq struct {
	driver.Request
}

func TestProcessorManager(t *testing.T) {
	t.Parallel()

	mockPMI := &mockProcessorManagerInner{}
	pm := &ProcessorManager{pm: mockPMI}

	mp := &mockProcessor{}

	require.NoError(t, pm.SetDefaultProcessor(mp))
	require.Equal(t, 1, mockPMI.SetDefaultProcessorCount)
	require.NotNil(t, mockPMI.LastProcessor)

	// Test inner processor wrapper
	innerProc := mockPMI.LastProcessor

	mr := &mockReq{}
	mtx := &mockProcessTx{}
	mrws := &fdrivermock.RWSet{}

	mp.LastError = errors.New("proc err")
	err := innerProc.Process(t.Context(), mr, mtx, mrws, "ns2")
	require.ErrorContains(t, err, "proc err")
	require.Equal(t, 1, mp.ProcessCount)
	require.Equal(t, "ns2", mp.LastNs)
	require.NotNil(t, mp.LastReq)
	require.NotNil(t, mp.LastTx)
	require.NotNil(t, mp.LastRws)
}
