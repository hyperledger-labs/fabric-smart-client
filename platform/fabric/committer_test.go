/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fabric

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	fdrivermock "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

type mockCommitter struct {
	driver.Committer
	ProcessNamespaceCount       int
	AddFinalityListenerCount    int
	RemoveFinalityListenerCount int
}

func (m *mockCommitter) ProcessNamespace(_ ...string) error {
	m.ProcessNamespaceCount++
	return nil
}

func (*mockCommitter) Start(_ context.Context) error {
	return nil
}

func (m *mockCommitter) AddFinalityListener(_ context.Context, _ string, _ driver.FinalityListener) error {
	m.AddFinalityListenerCount++
	return nil
}

func (m *mockCommitter) RemoveFinalityListener(_ context.Context, _ string, _ driver.FinalityListener) error {
	m.RemoveFinalityListenerCount++
	return nil
}

func TestCommitter(t *testing.T) {
	t.Parallel()

	mockCh := &fdrivermock.Channel{}
	mc := &mockCommitter{}
	mockCh.CommitterReturns(mc)

	committer := newCommitter(mockCh)

	require.NoError(t, committer.ProcessNamespace("ns1"))
	require.Equal(t, 1, mc.ProcessNamespaceCount)

	require.NoError(t, committer.AddFinalityListener(t.Context(), "txid1", nil))
	require.Equal(t, 1, mc.AddFinalityListenerCount)

	require.NoError(t, committer.RemoveFinalityListener(t.Context(), "txid1", nil))
	require.Equal(t, 1, mc.RemoveFinalityListenerCount)
}
