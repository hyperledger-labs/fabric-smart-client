/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package committer

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/collections/sets"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

type MockVault struct {
	mock.Mock
}

func (m *MockVault) Statuses(_ context.Context, ids ...driver.TxID) ([]driver.TxValidationStatus, error) {
	args := m.Called(ids)
	return args.Get(0).([]driver.TxValidationStatus), args.Error(1)
}

type MockFinalityListener struct {
	mock.Mock
}

func (m *MockFinalityListener) OnStatus(_ context.Context, txID driver.TxID, status int, statusMessage string) {
	m.Called(txID, status, statusMessage)
}

func TestFinalityManager_AddListener(t *testing.T) {
	t.Parallel()
	listenerManager := newFinalityListenerManager(logging.MustGetLogger(), &noop.Tracer{})
	vault := &MockVault{}
	manager := NewFinalityManager(listenerManager, logging.MustGetLogger(), vault, noop.NewTracerProvider(), 10)
	listener := &MockFinalityListener{}

	err := manager.AddListener("txID", listener)
	require.NoError(t, err)
	require.Len(t, manager.listenerManager.TxIDs(), 1)
	require.Contains(t, manager.listenerManager.TxIDs(), "txID")

	// Adding listener with empty txID should return an error
	err = manager.AddListener("", listener)
	require.Error(t, err)
	require.Len(t, manager.listenerManager.TxIDs(), 1)
}

func TestFinalityManager_RemoveListener(t *testing.T) {
	t.Parallel()
	listenerManager := newFinalityListenerManager(logging.MustGetLogger(), &noop.Tracer{})
	vault := &MockVault{}
	manager := NewFinalityManager(listenerManager, logging.MustGetLogger(), vault, noop.NewTracerProvider(), 10)
	listener := &MockFinalityListener{}

	require.NoError(t, manager.AddListener("txID", listener))

	manager.RemoveListener("txID", listener)
	require.Empty(t, manager.listenerManager.TxIDs())

	// Removing non-existing listener should do nothing
	manager.RemoveListener("non-existing", listener)
	require.Empty(t, manager.listenerManager.TxIDs())
}

func TestFinalityManager_Run(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		listenerManager := newFinalityListenerManager(logging.MustGetLogger(), &noop.Tracer{})
		vault := &MockVault{}
		manager := NewFinalityManager(listenerManager, logging.MustGetLogger(), vault, noop.NewTracerProvider(), 10)

		ctx := t.Context()

		manager.Run(ctx)

		// Let the goroutines run; when the test ends and t.Context() is cancelled, the bubble
		// fails the test if one of them is still blocked.
		time.Sleep(2 * time.Second)
	})
}

func TestFinalityManager_RunStatusListener(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		event := driver.FinalityEvent{
			TxID:              "txID",
			ValidationCode:    1,
			ValidationMessage: "message",
		}

		vault := &MockVault{}
		listenerManager := newFinalityListenerManager(logging.MustGetLogger(), &noop.Tracer{})
		manager := NewFinalityManager(listenerManager, logging.MustGetLogger(), vault, noop.NewTracerProvider(), 10)
		manager.postStatuses = sets.New(1)

		// no listeners
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		manager.runStatusListener(ctx)

		// with listeners
		vault.On("Statuses", []string{"txID"}).Return([]driver.TxValidationStatus{{
			TxID:           "txID",
			ValidationCode: 1,
			Message:        "message",
		}}, nil)
		listener := &MockFinalityListener{}
		listener.On("OnStatus", event.TxID, event.ValidationCode, event.ValidationMessage).Once()
		require.NoError(t, manager.AddListener("txID", listener))

		ctx, cancel = context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		go manager.runEventQueue(ctx)
		manager.runStatusListener(ctx)
		listener.AssertExpectations(t)

		// Error case: Vault returns an error
		vault.On("Statuses", []string{"txID"}).Return(nil, errors.New("some error"))
		listener = &MockFinalityListener{}
		listener.On("OnStatus", event.TxID, event.ValidationCode, event.ValidationMessage)
		require.NoError(t, manager.AddListener("txID", listener))
		manager.listenerManager.(*finalityListenerManager).txIDListeners["txID"] = []driver.FinalityListener{listener}

		ctx, cancel = context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		manager.runStatusListener(ctx)
		listener.AssertNotCalled(t, "OnStatus", event.TxID, event.ValidationCode, event.ValidationMessage)

		vault.AssertExpectations(t)
	})
}

func TestFinalityManager_CloneListeners(t *testing.T) {
	t.Parallel()
	listenerManager := newFinalityListenerManager(logging.MustGetLogger(), &noop.Tracer{})
	vault := &MockVault{}
	manager := NewFinalityManager(listenerManager, logging.MustGetLogger(), vault, noop.NewTracerProvider(), 10)
	listener := &MockFinalityListener{}
	require.NoError(t, manager.AddListener("txID", listener))

	clone := listenerManager.cloneListeners("txID")
	require.Len(t, clone, 1)
	require.Equal(t, clone[0], listener)
}

func TestFinalityManager_Dispatch_PanicRecovery(t *testing.T) {
	t.Parallel()
	listenerManager := newFinalityListenerManager(logging.MustGetLogger(), &noop.Tracer{})
	vault := &MockVault{}
	manager := NewFinalityManager(listenerManager, logging.MustGetLogger(), vault, noop.NewTracerProvider(), 10)
	listener := &MockFinalityListener{}
	event := driver.FinalityEvent{
		Ctx:            t.Context(),
		TxID:           "txID",
		ValidationCode: 1,
	}
	require.NoError(t, manager.AddListener("txID", listener))

	listener.On("OnStatus", event.TxID, event.ValidationCode, event.ValidationMessage).Once().Run(func(_ mock.Arguments) {
		panic("listener panic")
	})
	require.NotPanics(t, func() {
		manager.listenerManager.InvokeListeners(event)
	})
	listener.AssertExpectations(t)
}

// ctxCapturingVault records the context handed to Statuses so the test can inspect
// whether it is linked to the runStatusListener loop context.
type ctxCapturingVault struct {
	called chan context.Context
}

func (v *ctxCapturingVault) Statuses(ctx context.Context, _ ...driver.TxID) ([]driver.TxValidationStatus, error) {
	select {
	case v.called <- ctx:
	default:
	}
	return nil, nil
}

func TestFinalityManager_StatusListenerContextPropagates(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		vault := &ctxCapturingVault{called: make(chan context.Context, 1)}
		listenerManager := newFinalityListenerManager(logging.MustGetLogger(), &noop.Tracer{})
		manager := NewFinalityManager(listenerManager, logging.MustGetLogger(), vault, noop.NewTracerProvider(), 10)
		require.NoError(t, manager.AddListener("txID", &MockFinalityListener{}))

		loopCtx, cancelLoop := context.WithCancel(t.Context())
		go manager.runStatusListener(loopCtx)

		var captured context.Context
		select {
		case captured = <-vault.called:
		case <-time.After(5 * time.Second):
			t.Fatal("vault.Statuses was never called")
		}

		cancelLoop()
		require.Eventually(t, func() bool { return captured.Err() != nil }, 2*time.Second, 20*time.Millisecond,
			"context passed to Statuses must be derived from the loop ctx, so that stopping the "+
				"listener also aborts the vault query it is waiting on")
	})
}
