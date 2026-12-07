/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package committer

import (
	"context"
	stderrors "errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/hyperledger/fabric-protos-go-apiv2/common"
	"github.com/hyperledger/fabric-protos-go-apiv2/peer"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace/noop"

	commoncommitter "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/base/committer"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/committer/fake"
	fdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	cdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/events"
)

func TestProcessNamespaceAndGetProcessNamespace(t *testing.T) {
	t.Parallel()

	c := &Committer{}
	require.NoError(t, c.ProcessNamespace("ns1", "ns2"))
	require.Equal(t, []string{"ns1", "ns2"}, c.GetProcessNamespace())
}

// TestProcessNamespaceConcurrent adds namespaces from several goroutines while
// others read them, as concurrent service builds do during block commits.
func TestProcessNamespaceConcurrent(t *testing.T) {
	t.Parallel()

	c := &Committer{}
	var wg sync.WaitGroup
	for i := range 10 {
		ns := fmt.Sprintf("ns%d", i)
		wg.Go(func() { assert.NoError(t, c.ProcessNamespace(ns)) })
		wg.Go(func() { _ = c.GetProcessNamespace() })
	}
	wg.Wait()

	require.Len(t, c.GetProcessNamespace(), 10)
}

func TestAddTransactionFilter(t *testing.T) {
	t.Parallel()

	c := &Committer{TransactionFilters: commoncommitter.NewAggregatedTransactionFilter()}
	require.NoError(t, c.AddTransactionFilter(&fake.Filter{AcceptValue: true}))

	ok, err := c.TransactionFilters.Accept("tx1", []byte("env"))
	require.NoError(t, err)
	require.True(t, ok)
}

func TestStatusUnknownWithoutStoredEnvelope(t *testing.T) {
	t.Parallel()

	c := &Committer{
		logger: logger,
		Vault: &fake.Vault{
			StatusFn: func(context.Context, cdriver.TxID) (fdriver.ValidationCode, string, error) {
				return fdriver.Unknown, "", nil
			},
		},
		EnvelopeService: &fake.EnvelopeService{
			ExistsFn: func(context.Context, string) bool { return false },
		},
	}

	vc, msg, err := c.Status(t.Context(), "tx1")
	require.NoError(t, err)
	require.Equal(t, fdriver.Unknown, vc)
	require.Empty(t, msg)
}

func TestStatusUnknownWithStoredEnvelopeBecomesBusy(t *testing.T) {
	t.Parallel()

	rws := &fake.RWSet{}
	c := &Committer{
		Vault: &fake.Vault{
			StatusFn: func(context.Context, cdriver.TxID) (fdriver.ValidationCode, string, error) {
				return fdriver.Unknown, "", nil
			},
		},
		EnvelopeService: &fake.EnvelopeService{
			ExistsFn: func(context.Context, string) bool { return true },
		},
		RWSetLoaderService: &fake.RWSetLoader{
			GetFromEnvelopeFn: func(context.Context, cdriver.TxID) (fdriver.RWSet, fdriver.ProcessTransaction, error) {
				return rws, nil, nil
			},
		},
	}

	vc, _, err := c.Status(t.Context(), "tx1")
	require.NoError(t, err)
	require.Equal(t, fdriver.Busy, vc)
	require.Equal(t, 1, rws.DoneCount)
}

func TestDiscardTxUnknownAndNoEnvelopeSetsDiscarded(t *testing.T) {
	t.Parallel()

	calledSetDiscarded := false
	calledDiscard := false
	c := &Committer{
		logger: logger,
		Vault: &fake.Vault{
			StatusFn: func(context.Context, cdriver.TxID) (fdriver.ValidationCode, string, error) {
				return fdriver.Unknown, "", nil
			},
			SetDiscardedFn: func(context.Context, cdriver.TxID, string) error {
				calledSetDiscarded = true
				return nil
			},
			DiscardTxFn: func(context.Context, cdriver.TxID, string) error {
				calledDiscard = true
				return nil
			},
		},
		EnvelopeService: &fake.EnvelopeService{
			ExistsFn: func(context.Context, string) bool { return false },
		},
	}

	require.NoError(t, c.DiscardTx(t.Context(), "tx1", "invalid"))
	require.True(t, calledSetDiscarded)
	require.False(t, calledDiscard)
}

func TestFilterUnknownEnvelopeSelectsByNamespace(t *testing.T) {
	t.Parallel()

	rws := &fake.RWSet{
		NamespacesList: []cdriver.Namespace{"ns1"},
	}
	c := &Committer{
		logger:            logger,
		ProcessNamespaces: []string{"ns1"},
		RWSetLoaderService: &fake.RWSetLoader{
			InspectFromEnvFn: func(context.Context, cdriver.TxID, []byte) (fdriver.RWSet, fdriver.ProcessTransaction, error) {
				return rws, nil, nil
			},
		},
		TransactionFilters: commoncommitter.NewAggregatedTransactionFilter(),
	}

	ok, err := c.filterUnknownEnvelope(t.Context(), "tx1", []byte("env"))
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, 1, rws.DoneCount)
}

func TestFilterUnknownEnvelopeSelectsByInitializedRead(t *testing.T) {
	t.Parallel()

	rws := &fake.RWSet{
		NamespacesList: []cdriver.Namespace{"nsX"},
		ReadKeys: map[cdriver.Namespace][]string{
			"nsX": {"asset_initialized_flag"},
		},
	}
	c := &Committer{
		logger:            logger,
		ProcessNamespaces: []string{"other"},
		RWSetLoaderService: &fake.RWSetLoader{
			InspectFromEnvFn: func(context.Context, cdriver.TxID, []byte) (fdriver.RWSet, fdriver.ProcessTransaction, error) {
				return rws, nil, nil
			},
		},
		TransactionFilters: commoncommitter.NewAggregatedTransactionFilter(),
	}

	ok, err := c.filterUnknownEnvelope(t.Context(), "tx2", []byte("env"))
	require.NoError(t, err)
	require.True(t, ok)
}

func TestFilterUnknownEnvelopeFallsBackToBusyStatus(t *testing.T) {
	t.Parallel()

	rws := &fake.RWSet{
		NamespacesList: []cdriver.Namespace{"nsX"},
		ReadKeys:       map[cdriver.Namespace][]string{"nsX": {}},
	}
	c := &Committer{
		logger: logger,
		Vault: &fake.Vault{
			StatusFn: func(context.Context, cdriver.TxID) (fdriver.ValidationCode, string, error) {
				return fdriver.Busy, "", nil
			},
		},
		RWSetLoaderService: &fake.RWSetLoader{
			InspectFromEnvFn: func(context.Context, cdriver.TxID, []byte) (fdriver.RWSet, fdriver.ProcessTransaction, error) {
				return rws, nil, nil
			},
		},
		TransactionFilters: commoncommitter.NewAggregatedTransactionFilter(),
	}

	ok, err := c.filterUnknownEnvelope(t.Context(), "tx3", []byte("env"))
	require.NoError(t, err)
	require.True(t, ok)
}

func TestExtractStoredEnvelopeToVaultFallsBackToETx(t *testing.T) {
	t.Parallel()

	doneFromETx := &fake.RWSet{}
	c := &Committer{
		RWSetLoaderService: &fake.RWSetLoader{
			GetFromEnvelopeFn: func(context.Context, cdriver.TxID) (fdriver.RWSet, fdriver.ProcessTransaction, error) {
				return nil, nil, stderrors.New("from-envelope-failed")
			},
			GetFromETxFn: func(context.Context, cdriver.TxID) (fdriver.RWSet, fdriver.ProcessTransaction, error) {
				return doneFromETx, nil, nil
			},
		},
	}

	require.NoError(t, c.extractStoredEnvelopeToVault(t.Context(), "tx4"))
	require.Equal(t, 1, doneFromETx.DoneCount)
}

func TestPostProcessTx(t *testing.T) {
	t.Parallel()

	c := &Committer{
		ChannelConfig: &fake.ChannelConfig{IDValue: "chan1"},
		ProcessorManager: &fake.ProcessorManager{
			ProcessByIDFn: func(context.Context, string, cdriver.TxID) error {
				return nil
			},
		},
	}
	require.NoError(t, c.postProcessTx(t.Context(), "tx5"))
}

// ctxKey marks a context in tests that check it is passed down.
type ctxKey struct{}

func TestFetchEnvelope(t *testing.T) {
	t.Parallel()

	t.Run("ledger error", func(t *testing.T) {
		t.Parallel()
		c := &Committer{
			Ledger: &fake.Ledger{
				GetByIDFn: func(context.Context, string) (fdriver.ProcessedTransaction, error) {
					return nil, stderrors.New("ledger-down")
				},
			},
		}
		_, err := c.fetchEnvelope(t.Context(), "tx6")
		require.ErrorContains(t, err, "failed fetching tx")
	})

	t.Run("invalid processed tx", func(t *testing.T) {
		t.Parallel()
		c := &Committer{
			Ledger: &fake.Ledger{
				GetByIDFn: func(context.Context, string) (fdriver.ProcessedTransaction, error) {
					return &fake.ProcessedTransaction{Valid: false, ValidationCodeValue: int32(peer.TxValidationCode_INVALID_OTHER_REASON)}, nil
				},
			},
		}
		_, err := c.fetchEnvelope(t.Context(), "tx7")
		require.ErrorContains(t, err, "should have been valid")
	})

	t.Run("valid tx returns envelope", func(t *testing.T) {
		t.Parallel()
		expected := []byte("env-raw")
		c := &Committer{
			Ledger: &fake.Ledger{
				GetByIDFn: func(ctx context.Context, _ string) (fdriver.ProcessedTransaction, error) {
					// The ledger read runs under the caller's context.
					if ctx.Value(ctxKey{}) == nil {
						return nil, stderrors.New("caller's context not passed down")
					}
					return &fake.ProcessedTransaction{Valid: true, EnvelopeBytes: expected}, nil
				},
			},
		}
		got, err := c.fetchEnvelope(context.WithValue(t.Context(), ctxKey{}, true), "tx8")
		require.NoError(t, err)
		require.Equal(t, expected, got)
	})
}

func TestNotifyTxStatusPublishesTwoEvents(t *testing.T) {
	t.Parallel()

	publisher := &fake.Publisher{}
	c := &Committer{
		ConfigService:   &fake.ConfigService{NetworkNameValue: "net1"},
		ChannelConfig:   &fake.ChannelConfig{IDValue: "ch1"},
		EventsPublisher: publisher,
	}

	c.notifyTxStatus("tx9", fdriver.Valid, "ok")
	require.Len(t, publisher.Events, 2)

	first, ok := publisher.Events[0].(*fdriver.TransactionStatusChanged)
	require.True(t, ok)
	require.Equal(t, "tx9", first.TxID)
	require.Equal(t, fdriver.Valid, first.VC)
	require.Equal(t, "ok", first.ValidationMessage)

	second, ok := publisher.Events[1].(*fdriver.TransactionStatusChanged)
	require.True(t, ok)
	require.Equal(t, "tx9", second.TxID)
	require.Equal(t, fdriver.Valid, second.VC)
	require.Equal(t, "ok", second.ValidationMessage)
	require.NotEqual(t, first.ThisTopic, second.ThisTopic)
}

func TestAddDeleteListenerAndNotifyFinality(t *testing.T) {
	t.Parallel()

	c := &Committer{
		logger:    logger,
		listeners: map[string][]chan FinalityEvent{},
	}
	ch := make(chan FinalityEvent, 1)

	c.addListener("tx10", ch)
	c.notifyFinality(FinalityEvent{Ctx: t.Context(), TxID: "tx10"})

	select {
	case event := <-ch:
		require.Equal(t, "tx10", event.TxID)
	default:
		t.Fatalf("expected finality event")
	}

	c.deleteListener("tx10", ch)
	require.Empty(t, c.listeners["tx10"])
}

func TestIsFinalForKnownStatuses(t *testing.T) {
	t.Parallel()

	t.Run("valid", func(t *testing.T) {
		t.Parallel()
		c := &Committer{
			logger:        logger,
			ChannelConfig: &fake.ChannelConfig{FinalityRetries: 1},
			Vault: &fake.Vault{
				StatusFn: func(context.Context, cdriver.TxID) (fdriver.ValidationCode, string, error) {
					return fdriver.Valid, "", nil
				},
			},
		}
		require.NoError(t, c.IsFinal(t.Context(), "tx11"))
	})

	t.Run("invalid", func(t *testing.T) {
		t.Parallel()
		c := &Committer{
			logger:        logger,
			ChannelConfig: &fake.ChannelConfig{FinalityRetries: 1},
			Vault: &fake.Vault{
				StatusFn: func(context.Context, cdriver.TxID) (fdriver.ValidationCode, string, error) {
					return fdriver.Invalid, "", nil
				},
			},
		}
		err := c.IsFinal(t.Context(), "tx12")
		require.ErrorIs(t, err, fdriver.ErrTransactionInvalid)
		require.ErrorContains(t, err, "transaction [tx12] is not valid")
	})
}

// A transaction that turns Invalid while the committer listens is reported
// with the sentinel, whether a poll or a finality event finds it.
func TestListenToReportsInvalidTransaction(t *testing.T) {
	t.Parallel()

	newCommitter := func(vc fdriver.ValidationCode) *Committer {
		return &Committer{
			logger: logger,
			Vault: &fake.Vault{
				StatusFn: func(context.Context, cdriver.TxID) (fdriver.ValidationCode, string, error) {
					return vc, "", nil
				},
				SetDiscardedFn: func(context.Context, cdriver.TxID, string) error { return nil },
			},
			EnvelopeService: &fake.EnvelopeService{},
			tracer:          noop.NewTracerProvider().Tracer("test"),
			listeners:       map[string][]chan FinalityEvent{},
			pollingTimeout:  time.Millisecond,
		}
	}

	t.Run("poll", func(t *testing.T) {
		t.Parallel()
		err := newCommitter(fdriver.Invalid).listenTo(t.Context(), "tx-poll", time.Second, fdriver.Busy)
		require.ErrorIs(t, err, fdriver.ErrTransactionInvalid)
		require.ErrorContains(t, err, "transaction [tx-poll] is not valid")
	})

	t.Run("event", func(t *testing.T) {
		t.Parallel()
		c := newCommitter(fdriver.Unknown)
		event := &FinalityEvent{Ctx: t.Context(), TxID: "tx-event", ValidationCode: fdriver.Invalid, ValidationMessage: "MVCC_READ_CONFLICT"}
		require.NoError(t, c.DiscardEndorserTransaction(t.Context(), "tx-event", 1, nil, event))

		errCh := make(chan error, 1)
		go func() { errCh <- c.listenTo(t.Context(), "tx-event", time.Minute, fdriver.Busy) }()
		require.Eventually(t, func() bool {
			c.mutex.Lock()
			defer c.mutex.Unlock()
			return len(c.listeners["tx-event"]) == 1
		}, time.Second, time.Millisecond)
		c.notifyFinality(*event)

		err := <-errCh
		require.ErrorIs(t, err, fdriver.ErrTransactionInvalid)
		require.ErrorContains(t, err, "MVCC_READ_CONFLICT")
	})
}

func TestListenToReturnsContextErrorWhenCanceled(t *testing.T) {
	t.Parallel()

	c := &Committer{
		logger:          logger,
		Vault:           &fake.Vault{},
		EnvelopeService: &fake.EnvelopeService{},
		tracer:          noop.NewTracerProvider().Tracer("test"),
		listeners:       map[string][]chan FinalityEvent{},
		pollingTimeout:  5 * time.Millisecond,
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	err := c.listenTo(ctx, "tx13", 20*time.Millisecond, fdriver.Busy)
	require.ErrorIs(t, err, context.Canceled)
	require.NotErrorIs(t, err, fdriver.ErrFinalityTimeout)
	require.NotErrorIs(t, err, fdriver.ErrTransactionInvalid)
	require.ErrorContains(t, err, "last known status [busy]")
}

func TestCommitTXBusyPath(t *testing.T) {
	t.Parallel()

	committed := false
	c := &Committer{
		logger:        logger,
		ChannelConfig: &fake.ChannelConfig{IDValue: "testchannel"},
		Vault: &fake.Vault{
			StatusFn: func(context.Context, cdriver.TxID) (fdriver.ValidationCode, string, error) {
				return fdriver.Busy, "", nil
			},
			CommitTxFn: func(context.Context, cdriver.TxID, cdriver.BlockNum, cdriver.TxNum) error {
				committed = true
				return nil
			},
		},
		ProcessorManager: &fake.ProcessorManager{
			ProcessByIDFn: func(context.Context, string, cdriver.TxID) error {
				return nil
			},
		},
	}

	require.NoError(t, c.CommitTX(t.Context(), "tx14", 7, 2, nil))
	require.True(t, committed)
}

func TestNewInitializesHandlersAndQueues(t *testing.T) {
	t.Parallel()

	c := New(
		&fake.ConfigService{NetworkNameValue: "net1"},
		&fake.ChannelConfig{IDValue: "ch1"},
		&fake.Vault{},
		&fake.EnvelopeService{},
		&fake.Ledger{},
		&fake.RWSetLoader{},
		&fake.ProcessorManager{},
		&fake.Publisher{},
		nil,
		nil,
		nil,
		nil,
		NewSerialDependencyResolver(),
		false,
		nil,
		noop.NewTracerProvider(),
		&fake.MetricsProvider{},
	)
	require.NotNil(t, c)
	require.NotNil(t, c.Handlers[common.HeaderType_CONFIG])
	require.NotNil(t, c.Handlers[common.HeaderType_ENDORSER_TRANSACTION])
	require.NotNil(t, c.events)
	require.Equal(t, 2000, cap(c.events))
}

func TestAddAndRemoveFinalityListener(t *testing.T) {
	t.Parallel()

	lm := &fake.ListenerManager{}
	fm := commoncommitter.NewFinalityManager[fdriver.ValidationCode](lm, logger, nil, noop.NewTracerProvider(), 1, fdriver.Valid, fdriver.Invalid)
	c := &Committer{FinalityManager: fm}

	listener := &fake.FinalityListener{}
	require.NoError(t, c.AddFinalityListener("tx20", listener))
	require.Equal(t, cdriver.TxID("tx20"), lm.AddedTx)

	require.NoError(t, c.RemoveFinalityListener("tx20", listener))
	require.Equal(t, cdriver.TxID("tx20"), lm.RemovedTx)
}

func TestRunEventNotifiersProcessesQueue(t *testing.T) {
	t.Parallel()

	publisher := &fake.Publisher{PublishedC: make(chan events.Event, 2)}
	lm := &fake.ListenerManager{}
	c := &Committer{
		logger:          logger,
		ConfigService:   &fake.ConfigService{NetworkNameValue: "net-run"},
		ChannelConfig:   &fake.ChannelConfig{IDValue: "ch-run"},
		EventsPublisher: publisher,
		metrics:         NewMetrics(noop.NewTracerProvider(), &fake.MetricsProvider{}, "testNet", "testChannel"),
		FinalityManager: commoncommitter.NewFinalityManager[fdriver.ValidationCode](lm, logger, nil, noop.NewTracerProvider(), 1, fdriver.Valid, fdriver.Invalid),
		listeners:       map[string][]chan FinalityEvent{},
		events:          make(chan FinalityEvent, 1),
	}

	done := make(chan FinalityEvent, 1)
	c.addListener("tx21", done)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go c.runEventNotifiers(ctx)

	c.events <- FinalityEvent{
		Ctx:               t.Context(),
		TxID:              "tx21",
		ValidationCode:    fdriver.Valid,
		ValidationMessage: "ok",
	}

	select {
	case event := <-done:
		require.Equal(t, "tx21", event.TxID)
	case <-time.After(2 * time.Second):
		t.Fatalf("event not received")
	}

	for i := range 2 {
		select {
		case e := <-publisher.PublishedC:
			status, ok := e.(*fdriver.TransactionStatusChanged)
			require.True(t, ok)
			require.Equal(t, fdriver.Valid, status.VC)
		case <-time.After(2 * time.Second):
			t.Fatalf("publisher did not receive event %d", i+1)
		}
	}
}

func TestCommitUnknownStoredEnvelopePath(t *testing.T) {
	t.Parallel()

	rws := &fake.RWSet{}
	committed := false
	c := &Committer{
		logger:        logger,
		ChannelConfig: &fake.ChannelConfig{IDValue: "ch-unknown"},
		Vault: &fake.Vault{
			CommitTxFn: func(context.Context, cdriver.TxID, cdriver.BlockNum, cdriver.TxNum) error {
				committed = true
				return nil
			},
		},
		EnvelopeService: &fake.EnvelopeService{
			ExistsFn: func(context.Context, string) bool { return true },
		},
		RWSetLoaderService: &fake.RWSetLoader{
			GetFromEnvelopeFn: func(context.Context, cdriver.TxID) (fdriver.RWSet, fdriver.ProcessTransaction, error) {
				return rws, nil, nil
			},
		},
		ProcessorManager: &fake.ProcessorManager{
			ProcessByIDFn: func(context.Context, string, cdriver.TxID) error { return nil },
		},
	}

	err := c.commitUnknown(t.Context(), "tx22", 3, 1, nil)
	require.NoError(t, err)
	require.Equal(t, 1, rws.DoneCount)
	require.True(t, committed)
}

func TestCommitUnknownAdditionalPaths(t *testing.T) {
	t.Parallel()

	t.Run("fetch envelope failure", func(t *testing.T) {
		t.Parallel()
		c := &Committer{
			logger: logger,
			EnvelopeService: &fake.EnvelopeService{
				ExistsFn: func(context.Context, string) bool { return false },
			},
			Ledger: &fake.Ledger{
				GetByIDFn: func(context.Context, string) (fdriver.ProcessedTransaction, error) {
					return nil, stderrors.New("ledger-failed")
				},
			},
		}
		err := c.commitUnknown(t.Context(), "tx24", 1, 1, nil)
		require.ErrorContains(t, err, "failed getting rwset for tx [tx24]")
	})

	t.Run("filtered out unknown envelope", func(t *testing.T) {
		t.Parallel()
		stored := false
		c := &Committer{
			logger: logger,
			Vault: &fake.Vault{
				StatusFn: func(context.Context, cdriver.TxID) (fdriver.ValidationCode, string, error) {
					return fdriver.Unknown, "", nil
				},
			},
			EnvelopeService: &fake.EnvelopeService{
				ExistsFn: func(context.Context, string) bool { return false },
				StoreEnvelopeFn: func(context.Context, string, any) error {
					stored = true
					return nil
				},
			},
			RWSetLoaderService: &fake.RWSetLoader{
				InspectFromEnvFn: func(context.Context, cdriver.TxID, []byte) (fdriver.RWSet, fdriver.ProcessTransaction, error) {
					return &fake.RWSet{
						NamespacesList: []cdriver.Namespace{"ns-other"},
						ReadKeys:       map[cdriver.Namespace][]string{"ns-other": {}},
					}, nil, nil
				},
			},
			TransactionFilters: commoncommitter.NewAggregatedTransactionFilter(),
		}
		err := c.commitUnknown(t.Context(), "tx25", 1, 1, &common.Envelope{})
		require.NoError(t, err)
		require.False(t, stored)
	})

	t.Run("selected unknown envelope is stored and committed", func(t *testing.T) {
		t.Parallel()
		stored := false
		committed := false
		done := &fake.RWSet{}
		c := &Committer{
			logger:            logger,
			ChannelConfig:     &fake.ChannelConfig{IDValue: "ch-unknown2"},
			ProcessNamespaces: []string{"ns-include"},
			Vault: &fake.Vault{
				CommitTxFn: func(context.Context, cdriver.TxID, cdriver.BlockNum, cdriver.TxNum) error {
					committed = true
					return nil
				},
				RWSExistsFn: func(context.Context, cdriver.TxID) bool {
					return false
				},
			},
			EnvelopeService: &fake.EnvelopeService{
				ExistsFn: func(context.Context, string) bool { return false },
				StoreEnvelopeFn: func(context.Context, string, any) error {
					stored = true
					return nil
				},
			},
			RWSetLoaderService: &fake.RWSetLoader{
				InspectFromEnvFn: func(context.Context, cdriver.TxID, []byte) (fdriver.RWSet, fdriver.ProcessTransaction, error) {
					return &fake.RWSet{NamespacesList: []cdriver.Namespace{"ns-include"}}, nil, nil
				},
				GetFromEnvelopeFn: func(context.Context, cdriver.TxID) (fdriver.RWSet, fdriver.ProcessTransaction, error) {
					return done, nil, nil
				},
			},
			TransactionManager: &fake.TransactionManager{
				NewProcessedFromPayloadFn: func([]byte) (fdriver.ProcessedTransaction, int32, error) {
					return &fake.ProcessedTransaction{ResultsBytes: []byte("rws")}, int32(common.HeaderType_ENDORSER_TRANSACTION), nil
				},
			},
			ProcessorManager: &fake.ProcessorManager{
				ProcessByIDFn: func(context.Context, string, cdriver.TxID) error { return nil },
			},
		}

		err := c.commitUnknown(t.Context(), "tx26", 2, 1, &common.Envelope{Payload: []byte("payload")})
		require.NoError(t, err)
		require.True(t, stored)
		require.True(t, committed)
		require.GreaterOrEqual(t, done.DoneCount, 1)
	})
}

func TestStart(t *testing.T) {
	t.Parallel()

	c := &Committer{
		logger:          logger,
		FinalityManager: commoncommitter.NewFinalityManager[fdriver.ValidationCode](&fake.ListenerManager{}, logger, nil, noop.NewTracerProvider(), 1, fdriver.Valid, fdriver.Invalid),
		metrics:         NewMetrics(noop.NewTracerProvider(), &fake.MetricsProvider{}, "testNet", "testChannel"),
		listeners:       map[string][]chan FinalityEvent{},
		events:          make(chan FinalityEvent, 1),
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	require.NoError(t, c.Start(ctx))
}

func TestIsFinalUnknownRemotePaths(t *testing.T) {
	t.Parallel()

	t.Run("remote finality confirms", func(t *testing.T) {
		t.Parallel()
		c := &Committer{
			logger:        logger,
			ConfigService: &fake.ConfigService{PeerAddress: "peerA"},
			ChannelConfig: &fake.ChannelConfig{FinalityRetries: 1, FinalityUnknownTimeout: 0},
			Vault: &fake.Vault{
				StatusFn: func(context.Context, cdriver.TxID) (fdriver.ValidationCode, string, error) {
					return fdriver.Unknown, "", nil
				},
			},
			EnvelopeService: &fake.EnvelopeService{
				ExistsFn: func(context.Context, string) bool { return false },
			},
			FabricFinality: &fake.FabricFinality{Err: nil},
		}
		require.NoError(t, c.IsFinal(t.Context(), "tx27"))
	})

	t.Run("remote finality fails and tx is still unknown", func(t *testing.T) {
		t.Parallel()
		calls := 0
		c := &Committer{
			logger:        logger,
			ConfigService: &fake.ConfigService{PeerAddress: "peerB"},
			ChannelConfig: &fake.ChannelConfig{FinalityRetries: 1, FinalityUnknownTimeout: 0},
			Vault: &fake.Vault{
				StatusFn: func(context.Context, cdriver.TxID) (fdriver.ValidationCode, string, error) {
					calls++
					return fdriver.Unknown, "", nil
				},
			},
			EnvelopeService: &fake.EnvelopeService{
				ExistsFn: func(context.Context, string) bool { return false },
			},
			FabricFinality: &fake.FabricFinality{Err: stderrors.New("not-final")},
		}

		err := c.IsFinal(t.Context(), "tx28")
		require.ErrorContains(t, err, "not-final")
		require.NotErrorIs(t, err, fdriver.ErrTransactionInvalid)
		require.GreaterOrEqual(t, calls, 2)
	})
}

func TestCommitReturnsUnmarshalError(t *testing.T) {
	t.Parallel()

	c := &Committer{
		logger:             logger,
		ChannelConfig:      &fake.ChannelConfig{IDValue: "ch-commit"},
		DependencyResolver: NewSerialDependencyResolver(),
		metrics:            NewMetrics(noop.NewTracerProvider(), &fake.MetricsProvider{}, "testNet", "testChannel"),
	}

	block := &common.Block{
		Header:   &common.BlockHeader{Number: 7},
		Data:     &common.BlockData{Data: [][]byte{[]byte("bad-tx")}},
		Metadata: &common.BlockMetadata{},
	}
	err := c.Commit(t.Context(), block)
	require.ErrorContains(t, err, "unmarshal tx failed")
}

func TestCommitTxs(t *testing.T) {
	t.Parallel()

	t.Run("successful handler enqueues event", func(t *testing.T) {
		t.Parallel()
		c := &Committer{
			logger:        logger,
			ChannelConfig: &fake.ChannelConfig{IDValue: "ch-ct", CommitParallelismValue: 1},
			metrics:       NewMetrics(noop.NewTracerProvider(), &fake.MetricsProvider{}, "testNet", "testChannel"),
			events:        make(chan FinalityEvent, 1),
			Handlers: map[common.HeaderType]TransactionHandler{
				common.HeaderType_ENDORSER_TRANSACTION: func(ctx context.Context, _ *common.BlockMetadata, tx CommitTx) (*FinalityEvent, error) {
					return &FinalityEvent{Ctx: ctx, TxID: tx.TxID, ValidationCode: fdriver.Valid}, nil
				},
			},
		}

		err := c.commitTxs(
			t.Context(),
			ParallelExecutable[SerialExecutable[CommitTx]]{
				{{TxID: "tx31", BlkNum: 1, TxNum: 0, Type: common.HeaderType_ENDORSER_TRANSACTION}},
			},
			&common.BlockMetadata{},
		)
		require.NoError(t, err)
		require.Len(t, c.events, 1)
	})

	t.Run("handler not found is ignored", func(t *testing.T) {
		t.Parallel()
		c := &Committer{
			logger:        logger,
			ChannelConfig: &fake.ChannelConfig{IDValue: "ch-ct2", CommitParallelismValue: 1},
			metrics:       NewMetrics(noop.NewTracerProvider(), &fake.MetricsProvider{}, "testNet", "testChannel"),
			events:        make(chan FinalityEvent, 1),
			Handlers:      map[common.HeaderType]TransactionHandler{},
		}

		err := c.commitTxs(
			t.Context(),
			ParallelExecutable[SerialExecutable[CommitTx]]{
				{{TxID: "tx32", BlkNum: 1, TxNum: 0, Type: common.HeaderType_MESSAGE}},
			},
			&common.BlockMetadata{},
		)
		require.NoError(t, err)
		require.Empty(t, c.events)
	})

	t.Run("handler error is returned", func(t *testing.T) {
		t.Parallel()
		c := &Committer{
			logger:        logger,
			ChannelConfig: &fake.ChannelConfig{IDValue: "ch-ct3", CommitParallelismValue: 1},
			metrics:       NewMetrics(noop.NewTracerProvider(), &fake.MetricsProvider{}, "testNet", "testChannel"),
			events:        make(chan FinalityEvent, 1),
			Handlers: map[common.HeaderType]TransactionHandler{
				common.HeaderType_ENDORSER_TRANSACTION: func(context.Context, *common.BlockMetadata, CommitTx) (*FinalityEvent, error) {
					return nil, stderrors.New("handler-failed")
				},
			},
		}

		err := c.commitTxs(
			t.Context(),
			ParallelExecutable[SerialExecutable[CommitTx]]{
				{{TxID: "tx33", BlkNum: 1, TxNum: 0, Type: common.HeaderType_ENDORSER_TRANSACTION}},
			},
			&common.BlockMetadata{},
		)
		require.ErrorContains(t, err, "failed calling handler for tx [tx33]")
	})
}

func TestNotifyChaincodeListenersPublishes(t *testing.T) {
	t.Parallel()

	publisher := &fake.Publisher{}
	c := &Committer{
		logger:          logger,
		EventsPublisher: publisher,
	}

	event := &fdriver.ChaincodeEvent{ChaincodeID: "cc1"}
	c.notifyChaincodeListeners(event)
	require.Len(t, publisher.Events, 1)
	require.Same(t, event, publisher.Events[0])
}

func TestDiscardTxAdditionalBranches(t *testing.T) {
	t.Parallel()

	t.Run("status lookup error", func(t *testing.T) {
		t.Parallel()
		c := &Committer{
			logger: logger,
			Vault: &fake.Vault{
				StatusFn: func(context.Context, cdriver.TxID) (fdriver.ValidationCode, string, error) {
					return fdriver.Unknown, "", stderrors.New("status-failed")
				},
			},
		}
		err := c.DiscardTx(t.Context(), "tx-discard-err", "bad")
		require.ErrorContains(t, err, "failed getting tx's status in state db")
	})

	t.Run("unknown with stored envelope extract failure", func(t *testing.T) {
		t.Parallel()
		c := &Committer{
			logger: logger,
			Vault: &fake.Vault{
				StatusFn: func(context.Context, cdriver.TxID) (fdriver.ValidationCode, string, error) {
					return fdriver.Unknown, "", nil
				},
			},
			EnvelopeService: &fake.EnvelopeService{
				ExistsFn: func(context.Context, string) bool { return true },
			},
			RWSetLoaderService: &fake.RWSetLoader{
				GetFromEnvelopeFn: func(context.Context, cdriver.TxID) (fdriver.RWSet, fdriver.ProcessTransaction, error) {
					return nil, nil, stderrors.New("env-failed")
				},
				GetFromETxFn: func(context.Context, cdriver.TxID) (fdriver.RWSet, fdriver.ProcessTransaction, error) {
					return nil, nil, stderrors.New("etx-failed")
				},
			},
		}
		err := c.DiscardTx(t.Context(), "tx-discard-extract", "bad")
		require.ErrorContains(t, err, "failed to extract stored envelope")
	})

	t.Run("busy tx with rwset discards it in vault", func(t *testing.T) {
		t.Parallel()
		discarded := false
		c := &Committer{
			logger: logger,
			Vault: &fake.Vault{
				StatusFn: func(context.Context, cdriver.TxID) (fdriver.ValidationCode, string, error) {
					return fdriver.Busy, "", nil
				},
				RWSExistsFn: func(context.Context, cdriver.TxID) bool { return true },
				DiscardTxFn: func(context.Context, cdriver.TxID, string) error {
					discarded = true
					return nil
				},
			},
		}
		require.NoError(t, c.DiscardTx(t.Context(), "tx-discard", "invalid"))
		require.True(t, discarded)
	})

	t.Run("busy tx without rwset sets discarded", func(t *testing.T) {
		t.Parallel()
		setDiscarded := false
		c := &Committer{
			logger: logger,
			Vault: &fake.Vault{
				StatusFn: func(context.Context, cdriver.TxID) (fdriver.ValidationCode, string, error) {
					return fdriver.Busy, "", nil
				},
				SetDiscardedFn: func(context.Context, cdriver.TxID, string) error {
					setDiscarded = true
					return nil
				},
				DiscardTxFn: func(context.Context, cdriver.TxID, string) error {
					return stderrors.New("read-write set could not be found")
				},
			},
		}
		require.NoError(t, c.DiscardTx(t.Context(), "tx-discard", "invalid"))
		require.True(t, setDiscarded)
	})

	for _, vc := range []fdriver.ValidationCode{fdriver.Valid, fdriver.Invalid} {
		t.Run(fmt.Sprintf("final status %d without rwset is left unchanged", vc), func(t *testing.T) {
			t.Parallel()
			c := &Committer{
				logger: logger,
				Vault: &fake.Vault{
					StatusFn: func(context.Context, cdriver.TxID) (fdriver.ValidationCode, string, error) {
						return vc, "", nil
					},
					SetDiscardedFn: func(context.Context, cdriver.TxID, string) error {
						return stderrors.New("unexpected status write")
					},
				},
			}
			require.NoError(t, c.DiscardTx(t.Context(), "tx-final", "invalid"))
		})
	}

	t.Run("vault discard error is returned", func(t *testing.T) {
		t.Parallel()
		c := &Committer{
			logger: logger,
			Vault: &fake.Vault{
				StatusFn: func(context.Context, cdriver.TxID) (fdriver.ValidationCode, string, error) {
					return fdriver.Busy, "", nil
				},
				RWSExistsFn: func(context.Context, cdriver.TxID) bool { return true },
				DiscardTxFn: func(context.Context, cdriver.TxID, string) error {
					return stderrors.New("write-failed")
				},
			},
		}
		require.ErrorContains(t, c.DiscardTx(t.Context(), "tx-discard", "invalid"), "write-failed")
	})

	t.Run("set discarded error is returned", func(t *testing.T) {
		t.Parallel()
		c := &Committer{
			logger: logger,
			Vault: &fake.Vault{
				StatusFn: func(context.Context, cdriver.TxID) (fdriver.ValidationCode, string, error) {
					return fdriver.Busy, "", nil
				},
				SetDiscardedFn: func(context.Context, cdriver.TxID, string) error {
					return stderrors.New("write-failed")
				},
			},
		}
		require.ErrorContains(t, c.DiscardTx(t.Context(), "tx-discard", "invalid"), "write-failed")
	})
}

func TestCommitTXAdditionalBranches(t *testing.T) {
	t.Parallel()

	t.Run("status lookup error", func(t *testing.T) {
		t.Parallel()
		c := &Committer{
			logger: logger,
			Vault: &fake.Vault{
				StatusFn: func(context.Context, cdriver.TxID) (fdriver.ValidationCode, string, error) {
					return fdriver.Unknown, "", stderrors.New("status-failed")
				},
			},
		}
		err := c.CommitTX(t.Context(), "tx-commit-status", 1, 0, nil)
		require.ErrorContains(t, err, "failed getting tx's status in state db")
	})

	t.Run("already valid", func(t *testing.T) {
		t.Parallel()
		c := &Committer{
			logger: logger,
			Vault: &fake.Vault{
				StatusFn: func(context.Context, cdriver.TxID) (fdriver.ValidationCode, string, error) {
					return fdriver.Valid, "", nil
				},
			},
		}
		err := c.CommitTX(t.Context(), "tx-commit-valid", 1, 0, nil)
		require.NoError(t, err)
	})

	t.Run("already invalid", func(t *testing.T) {
		t.Parallel()
		c := &Committer{
			logger: logger,
			Vault: &fake.Vault{
				StatusFn: func(context.Context, cdriver.TxID) (fdriver.ValidationCode, string, error) {
					return fdriver.Invalid, "", nil
				},
			},
		}
		err := c.CommitTX(t.Context(), "tx-commit-invalid", 1, 0, nil)
		require.ErrorContains(t, err, "is invalid")
	})

	t.Run("unknown path delegates to commitUnknown", func(t *testing.T) {
		t.Parallel()
		c := &Committer{
			logger: logger,
			Vault: &fake.Vault{
				StatusFn: func(context.Context, cdriver.TxID) (fdriver.ValidationCode, string, error) {
					return fdriver.Unknown, "", nil
				},
			},
			EnvelopeService: &fake.EnvelopeService{
				ExistsFn: func(context.Context, string) bool { return false },
			},
			Ledger: &fake.Ledger{
				GetByIDFn: func(context.Context, string) (fdriver.ProcessedTransaction, error) {
					return nil, stderrors.New("ledger-down")
				},
			},
		}
		err := c.CommitTX(t.Context(), "tx-commit-unknown", 1, 0, nil)
		require.ErrorContains(t, err, "failed getting rwset for tx [tx-commit-unknown]")
	})

	t.Run("invalid status code", func(t *testing.T) {
		t.Parallel()
		c := &Committer{
			logger: logger,
			Vault: &fake.Vault{
				StatusFn: func(context.Context, cdriver.TxID) (fdriver.ValidationCode, string, error) {
					return fdriver.ValidationCode(99), "", nil
				},
			},
		}
		err := c.CommitTX(t.Context(), "tx-commit-code", 1, 0, nil)
		require.ErrorContains(t, err, "invalid status code [99]")
	})
}

// Another replica commits the transaction between the two status reads.
func TestCommitEndorserTransactionSkipsTxCommittedByAnotherReplica(t *testing.T) {
	t.Parallel()
	reads := 0
	c := &Committer{
		logger: logger,
		Vault: &fake.Vault{
			StatusFn: func(context.Context, cdriver.TxID) (fdriver.ValidationCode, string, error) {
				reads++
				if reads == 1 {
					return fdriver.Busy, "", nil
				}
				return fdriver.Valid, "", nil
			},
		},
	}
	alreadyValid, err := c.CommitEndorserTransaction(t.Context(), "tx1", 52, 0, &common.Envelope{}, &FinalityEvent{TxID: "tx1"})
	require.NoError(t, err)
	require.False(t, alreadyValid)
}

// replicaVault is a vault whose status turns Valid after the first read, as when
// another replica sharing the vault commits the transaction in between. It maps
// a read-write set when one is loaded or opened and unmaps it on CommitTX, as
// the generic vault does.
func replicaVault() (*fake.Vault, map[cdriver.TxID]bool) {
	mapped := map[cdriver.TxID]bool{}
	reads := 0
	return &fake.Vault{
		StatusFn: func(context.Context, cdriver.TxID) (fdriver.ValidationCode, string, error) {
			reads++
			if reads == 1 {
				return fdriver.Unknown, "", nil
			}
			return fdriver.Valid, "", nil
		},
		NewRWSetFn: func(_ context.Context, txID cdriver.TxID) (fdriver.RWSet, error) {
			mapped[txID] = true
			return &fake.RWSet{}, nil
		},
		RWSExistsFn: func(_ context.Context, txID cdriver.TxID) bool { return mapped[txID] },
		CommitTxFn: func(_ context.Context, txID cdriver.TxID, _ cdriver.BlockNum, _ cdriver.TxNum) error {
			delete(mapped, txID)
			return nil
		},
	}, mapped
}

// The vault reports the transaction Unknown, so Status loads its stored
// envelope, and another replica commits it before CommitTX reads its status.
// The skip releases the loaded read-write set.
func TestCommitEndorserTransactionReleasesRWSetAfterStatusRace(t *testing.T) {
	t.Parallel()
	v, mapped := replicaVault()
	c := &Committer{
		logger:          logger,
		Vault:           v,
		EnvelopeService: &fake.EnvelopeService{ExistsFn: func(context.Context, string) bool { return true }},
		RWSetLoaderService: &fake.RWSetLoader{
			GetFromEnvelopeFn: func(ctx context.Context, txID cdriver.TxID) (fdriver.RWSet, fdriver.ProcessTransaction, error) {
				rws, err := v.NewRWSet(ctx, txID)
				return rws, nil, err
			},
		},
	}

	alreadyValid, err := c.CommitEndorserTransaction(t.Context(), "tx1", 52, 0, &common.Envelope{}, &FinalityEvent{TxID: "tx1"})
	require.NoError(t, err)
	require.False(t, alreadyValid)
	require.False(t, mapped["tx1"], "the read-write set of tx1 is still mapped")
}

// Another replica commits the config transaction after applyConfigCommit opened
// its read-write set.
func TestApplyConfigCommitReleasesRWSetOfTxCommittedByAnotherReplica(t *testing.T) {
	t.Parallel()
	v, mapped := replicaVault()
	c := &Committer{logger: logger, Vault: v, ChannelConfig: &fake.ChannelConfig{}}
	// CommitConfig reads the status before applyConfigCommit
	_, _, err := v.Status(t.Context(), "config1")
	require.NoError(t, err)

	require.NoError(t, c.applyConfigCommit(t.Context(), "config1", 3, 0, []byte("envelope")))
	require.False(t, mapped["config1"], "the read-write set of config1 is still mapped")
}

// A failure to release the read-write set does not fail the commit: the
// transaction is Valid.
func TestCommitTXOfTxCommittedByAnotherReplicaIgnoresReleaseFailure(t *testing.T) {
	t.Parallel()
	v, mapped := replicaVault()
	mapped["tx1"] = true
	commits := 0
	v.CommitTxFn = func(context.Context, cdriver.TxID, cdriver.BlockNum, cdriver.TxNum) error {
		commits++
		return stderrors.New("store-failed")
	}
	c := &Committer{logger: logger, Vault: v}
	_, _, err := v.Status(t.Context(), "tx1")
	require.NoError(t, err)

	require.NoError(t, c.CommitTX(t.Context(), "tx1", 52, 0, nil))
	require.Equal(t, 1, commits, "the release of tx1 was not attempted")
}

// The replica built the read-write set of the transaction, and another replica
// committed it before this one received the block, so the first status read is
// already Valid. The skip releases the set.
func TestCommitEndorserTransactionReleasesRWSetOnFirstRead(t *testing.T) {
	t.Parallel()
	v, mapped := replicaVault()
	mapped["tx1"] = true
	_, _, err := v.Status(t.Context(), "tx1")
	require.NoError(t, err)
	c := &Committer{logger: logger, Vault: v}

	alreadyValid, err := c.CommitEndorserTransaction(t.Context(), "tx1", 52, 0, &common.Envelope{}, &FinalityEvent{TxID: "tx1"})
	require.NoError(t, err)
	require.True(t, alreadyValid)
	require.False(t, mapped["tx1"], "the read-write set of tx1 is still mapped")
}

func TestCommitAdditionalBranches(t *testing.T) {
	t.Parallel()

	t.Run("processed transaction parse failure", func(t *testing.T) {
		t.Parallel()
		c := &Committer{
			logger: logger,
			TransactionManager: &fake.TransactionManager{
				NewProcessedFromPayloadFn: func([]byte) (fdriver.ProcessedTransaction, int32, error) {
					return nil, -1, stderrors.New("parse-failed")
				},
			},
		}
		err := c.commitBusyTx(t.Context(), "tx-commit-parse", 1, 0, &common.Envelope{Payload: []byte("payload")})
		require.ErrorContains(t, err, "parse-failed")
	})

	t.Run("rwset match failure discards tx", func(t *testing.T) {
		t.Parallel()
		c := &Committer{
			logger: logger,
			Vault: &fake.Vault{
				RWSExistsFn: func(context.Context, cdriver.TxID) bool { return false },
				MatchFn: func(context.Context, cdriver.TxID, []byte) error {
					return stderrors.New("mismatch")
				},
			},
			EnvelopeService: &fake.EnvelopeService{
				ExistsFn: func(context.Context, string) bool { return true },
			},
			RWSetLoaderService: &fake.RWSetLoader{
				GetFromEnvelopeFn: func(context.Context, cdriver.TxID) (fdriver.RWSet, fdriver.ProcessTransaction, error) {
					return &fake.RWSet{}, nil, nil
				},
			},
			TransactionManager: &fake.TransactionManager{
				NewProcessedFromPayloadFn: func([]byte) (fdriver.ProcessedTransaction, int32, error) {
					return &fake.ProcessedTransaction{ResultsBytes: []byte("rws")}, int32(common.HeaderType_ENDORSER_TRANSACTION), nil
				},
			},
		}
		err := c.commitBusyTx(t.Context(), "tx-commit-match", 1, 0, &common.Envelope{Payload: []byte("payload")})
		require.ErrorContains(t, err, "rwsets do not match")
	})

	t.Run("store envelope failure", func(t *testing.T) {
		t.Parallel()
		c := &Committer{
			logger: logger,
			Vault: &fake.Vault{
				RWSExistsFn: func(context.Context, cdriver.TxID) bool { return true },
			},
			EnvelopeService: &fake.EnvelopeService{
				StoreEnvelopeFn: func(context.Context, string, any) error {
					return stderrors.New("store-failed")
				},
			},
			TransactionManager: &fake.TransactionManager{
				NewProcessedFromPayloadFn: func([]byte) (fdriver.ProcessedTransaction, int32, error) {
					return &fake.ProcessedTransaction{ResultsBytes: []byte("rws")}, int32(common.HeaderType_ENDORSER_TRANSACTION), nil
				},
			},
		}
		err := c.commitBusyTx(t.Context(), "tx-commit-store", 1, 0, &common.Envelope{Payload: []byte("payload")})
		require.ErrorContains(t, err, "failed to store unknown envelope")
	})

	t.Run("rwset from envelope failure", func(t *testing.T) {
		t.Parallel()
		c := &Committer{
			logger: logger,
			Vault: &fake.Vault{
				RWSExistsFn: func(context.Context, cdriver.TxID) bool { return true },
			},
			EnvelopeService: &fake.EnvelopeService{
				StoreEnvelopeFn: func(context.Context, string, any) error { return nil },
			},
			RWSetLoaderService: &fake.RWSetLoader{
				GetFromEnvelopeFn: func(context.Context, cdriver.TxID) (fdriver.RWSet, fdriver.ProcessTransaction, error) {
					return nil, nil, stderrors.New("rws-failed")
				},
			},
			TransactionManager: &fake.TransactionManager{
				NewProcessedFromPayloadFn: func([]byte) (fdriver.ProcessedTransaction, int32, error) {
					return &fake.ProcessedTransaction{ResultsBytes: []byte("rws")}, int32(common.HeaderType_ENDORSER_TRANSACTION), nil
				},
			},
		}
		err := c.commitBusyTx(t.Context(), "tx-commit-rws", 1, 0, &common.Envelope{Payload: []byte("payload")})
		require.ErrorContains(t, err, "failed to get rws from envelope")
	})

	t.Run("post process failure", func(t *testing.T) {
		t.Parallel()
		c := &Committer{
			logger:        logger,
			ChannelConfig: &fake.ChannelConfig{IDValue: "ch-commit-post"},
			ProcessorManager: &fake.ProcessorManager{
				ProcessByIDFn: func(context.Context, string, cdriver.TxID) error {
					return stderrors.New("process-failed")
				},
			},
			Vault: &fake.Vault{},
		}
		err := c.commitBusyTx(t.Context(), "tx-commit-post", 1, 0, nil)
		require.ErrorContains(t, err, "process-failed")
	})

	t.Run("vault commit failure", func(t *testing.T) {
		t.Parallel()
		c := &Committer{
			logger:        logger,
			ChannelConfig: &fake.ChannelConfig{IDValue: "ch-commit-vault"},
			ProcessorManager: &fake.ProcessorManager{
				ProcessByIDFn: func(context.Context, string, cdriver.TxID) error { return nil },
			},
			Vault: &fake.Vault{
				CommitTxFn: func(context.Context, cdriver.TxID, cdriver.BlockNum, cdriver.TxNum) error {
					return stderrors.New("vault-commit-failed")
				},
			},
		}
		err := c.commitBusyTx(t.Context(), "tx-commit-vault", 1, 0, nil)
		require.ErrorContains(t, err, "vault-commit-failed")
	})
}

func TestListenToAdditionalBranches(t *testing.T) {
	t.Parallel()

	t.Run("timeout when status remains unavailable", func(t *testing.T) {
		t.Parallel()
		c := &Committer{
			logger:         logger,
			tracer:         noop.NewTracerProvider().Tracer("test"),
			listeners:      map[string][]chan FinalityEvent{},
			pollingTimeout: 10 * time.Millisecond,
			Vault: &fake.Vault{
				StatusFn: func(context.Context, cdriver.TxID) (fdriver.ValidationCode, string, error) {
					return fdriver.Unknown, "", nil
				},
			},
			EnvelopeService: &fake.EnvelopeService{},
		}

		err := c.listenTo(t.Context(), "tx-listen-timeout", 50*time.Millisecond, fdriver.Unknown)
		require.ErrorContains(t, err, "failed to listen to transaction")
	})

	t.Run("timeout check sees valid tx", func(t *testing.T) {
		t.Parallel()
		c := &Committer{
			logger:         logger,
			tracer:         noop.NewTracerProvider().Tracer("test"),
			listeners:      map[string][]chan FinalityEvent{},
			pollingTimeout: 5 * time.Millisecond,
			Vault: &fake.Vault{
				StatusFn: func(context.Context, cdriver.TxID) (fdriver.ValidationCode, string, error) {
					return fdriver.Valid, "", nil
				},
			},
			EnvelopeService: &fake.EnvelopeService{},
		}
		require.NoError(t, c.listenTo(t.Context(), "tx-listen-valid", 20*time.Millisecond, fdriver.Unknown))
	})

	t.Run("timeout check sees invalid tx", func(t *testing.T) {
		t.Parallel()
		c := &Committer{
			logger:         logger,
			tracer:         noop.NewTracerProvider().Tracer("test"),
			listeners:      map[string][]chan FinalityEvent{},
			pollingTimeout: 5 * time.Millisecond,
			Vault: &fake.Vault{
				StatusFn: func(context.Context, cdriver.TxID) (fdriver.ValidationCode, string, error) {
					return fdriver.Invalid, "", nil
				},
			},
			EnvelopeService: &fake.EnvelopeService{},
		}
		err := c.listenTo(t.Context(), "tx-listen-invalid", 20*time.Millisecond, fdriver.Unknown)
		require.ErrorContains(t, err, "is not valid")
	})
}

func TestIsFinalAdditionalBranches(t *testing.T) {
	t.Parallel()

	t.Run("status lookup error", func(t *testing.T) {
		t.Parallel()
		c := &Committer{
			logger:        logger,
			ChannelConfig: &fake.ChannelConfig{FinalityRetries: 1},
			Vault: &fake.Vault{
				StatusFn: func(context.Context, cdriver.TxID) (fdriver.ValidationCode, string, error) {
					return fdriver.Unknown, "", stderrors.New("status-down")
				},
			},
		}
		err := c.IsFinal(t.Context(), "tx-final-status")
		require.ErrorContains(t, err, "failed getting transaction status from vault")
	})

	t.Run("invalid status code", func(t *testing.T) {
		t.Parallel()
		c := &Committer{
			logger:        logger,
			ChannelConfig: &fake.ChannelConfig{FinalityRetries: 1},
			Vault: &fake.Vault{
				StatusFn: func(context.Context, cdriver.TxID) (fdriver.ValidationCode, string, error) {
					return fdriver.ValidationCode(99), "", nil
				},
			},
		}
		err := c.IsFinal(t.Context(), "tx-final-code")
		require.ErrorContains(t, err, "invalid status code")
	})

	t.Run("busy status falls back to listener", func(t *testing.T) {
		t.Parallel()
		c := &Committer{
			logger: logger,
			ChannelConfig: &fake.ChannelConfig{
				FinalityRetries:     1,
				WaitForEventTimeout: 50 * time.Millisecond,
			},
			Vault: &fake.Vault{
				StatusFn: func(context.Context, cdriver.TxID) (fdriver.ValidationCode, string, error) {
					return fdriver.Busy, "", nil
				},
			},
			tracer:          noop.NewTracerProvider().Tracer("test"),
			listeners:       map[string][]chan FinalityEvent{},
			pollingTimeout:  10 * time.Millisecond,
			EnvelopeService: &fake.EnvelopeService{},
		}
		err := c.IsFinal(t.Context(), "tx-final-busy")
		require.ErrorContains(t, err, "failed to listen to transaction")
	})
}

func TestIsFinal_BusyTimesOutWithStatus(t *testing.T) {
	t.Parallel()

	c := &Committer{
		logger: logger,
		ChannelConfig: &fake.ChannelConfig{
			FinalityRetries:     1,
			WaitForEventTimeout: 20 * time.Millisecond,
		},
		Vault: &fake.Vault{
			StatusFn: func(context.Context, cdriver.TxID) (fdriver.ValidationCode, string, error) {
				return fdriver.Busy, "", nil
			},
		},
		tracer:          noop.NewTracerProvider().Tracer("test"),
		listeners:       map[string][]chan FinalityEvent{},
		pollingTimeout:  5 * time.Millisecond,
		EnvelopeService: &fake.EnvelopeService{},
	}

	err := c.IsFinal(t.Context(), "tx-busy-timeout")
	require.Error(t, err)
	require.ErrorIs(t, err, fdriver.ErrFinalityTimeout)
	require.NotErrorIs(t, err, fdriver.ErrTransactionInvalid)
	require.Contains(t, err.Error(), "busy")
}

func TestIsFinal_BusyRetriesSleep(t *testing.T) {
	t.Parallel()

	const (
		retries = 3
		delay   = 20 * time.Millisecond
	)

	statusCalls := 0
	c := &Committer{
		logger: logger,
		ChannelConfig: &fake.ChannelConfig{
			FinalityRetries:        retries,
			FinalityUnknownTimeout: delay,
			WaitForEventTimeout:    10 * time.Millisecond,
		},
		Vault: &fake.Vault{
			StatusFn: func(context.Context, cdriver.TxID) (fdriver.ValidationCode, string, error) {
				statusCalls++
				return fdriver.Busy, "", nil
			},
		},
		tracer:          noop.NewTracerProvider().Tracer("test"),
		listeners:       map[string][]chan FinalityEvent{},
		pollingTimeout:  5 * time.Millisecond,
		EnvelopeService: &fake.EnvelopeService{},
	}

	start := time.Now()
	err := c.IsFinal(t.Context(), "tx-busy-sleep")
	elapsed := time.Since(start)

	require.Error(t, err)
	require.ErrorIs(t, err, fdriver.ErrFinalityTimeout)
	require.Contains(t, err.Error(), "busy")

	expectedMinSleep := time.Duration(retries-1) * delay
	require.GreaterOrEqual(t, elapsed, expectedMinSleep, "expected %d retries with delay %v to take at least %v, took %v", retries, delay, expectedMinSleep, elapsed)
	require.GreaterOrEqual(t, statusCalls, retries)
}

func TestIsFinal_BusyRetryStopsOnCancel(t *testing.T) {
	t.Parallel()

	c := &Committer{
		logger: logger,
		ChannelConfig: &fake.ChannelConfig{
			FinalityRetries:        3,
			FinalityUnknownTimeout: time.Minute,
		},
		Vault: &fake.Vault{
			StatusFn: func(context.Context, cdriver.TxID) (fdriver.ValidationCode, string, error) {
				return fdriver.Busy, "", nil
			},
		},
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	err := c.IsFinal(ctx, "tx-busy-cancel")
	require.ErrorIs(t, err, context.Canceled)
	require.ErrorContains(t, err, "last known status [busy]")
}
