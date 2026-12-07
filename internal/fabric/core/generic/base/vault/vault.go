/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package vault

import (
	"bytes"
	"context"
	"sync"
	"time"

	"go.opentelemetry.io/otel/trace"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/services/storage/vault"
	"github.com/hyperledger-labs/fabric-smart-client/internal/runner"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/collections/iterators"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/collections/maps"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/collections/slices"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	fdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	driver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver/ledger"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics"
	dbdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/tracing"
)

type Logger = logging.Logger

// ErrRWSetOpen is wrapped by the error of a call that finds the read-write set
// of its transaction still open: opening another set for the transaction, or
// committing, discarding or matching it. The set stays open from the call that
// opened it until [driver.RWSet.Done], so the call can succeed once the view
// holding the set closes it.
var ErrRWSetOpen = errors.New("read-write set is open")

type TxInterceptor interface {
	driver.RWSet
	RWs() *ReadWriteSet
	Reopen(qe VersionedQueryExecutor) error
}

type Populator interface {
	Populate(rwsetBytes []byte, namespaces ...driver.Namespace) (ReadWriteSet, error)
}

type Marshaller interface {
	Marshal(txID string, rws *ReadWriteSet) ([]byte, error)
	Append(destination *ReadWriteSet, raw []byte, nss ...string) error
}

type TxStatusStore interface {
	GetTxStatus(ctx context.Context, txID driver.TxID) (*driver.TxStatus, error)
}

type NewInterceptorFunc[V driver.ValidationCode] func(logger Logger, ctx context.Context, rwSet ReadWriteSet, qe VersionedQueryExecutor, vaultStore TxStatusStore, txid driver.TxID) TxInterceptor

type txCommitIndex struct {
	ctx         context.Context
	txID        driver.TxID
	block       driver.BlockNum
	indexInBloc driver.TxNum
}

type commitInput struct {
	txCommitIndex
	rws *ReadWriteSet
}

// Vault models a key-value Store that can be modified by committing rwsets
type Vault[V driver.ValidationCode] struct {
	logger           Logger
	interceptorsLock sync.RWMutex
	interceptors     map[driver.TxID]TxInterceptor

	vcProvider driver.ValidationCodeProvider[V]

	newInterceptor NewInterceptorFunc[V]
	populator      Populator
	metrics        *Metrics

	commitBatcher runner.BatchRunner[txCommitIndex]
	rwMapper      *rwSetMapper
	vaultStore    vault.CachedVaultStore
	tracer        trace.Tracer
}

// New returns a new instance of Vault
func New[V driver.ValidationCode](
	logger Logger,
	vaultStore vault.CachedVaultStore,
	vcProvider driver.ValidationCodeProvider[V],
	newInterceptor NewInterceptorFunc[V],
	populator Populator,
	metricsProvider metrics.Provider,
	tracerProvider tracing.Provider,
	versionBuilder VersionBuilder,
) *Vault[V] {
	v := &Vault[V]{
		logger:         logger,
		interceptors:   make(map[driver.TxID]TxInterceptor),
		vcProvider:     vcProvider,
		newInterceptor: newInterceptor,
		populator:      populator,
		metrics:        NewMetrics(metricsProvider),
		rwMapper:       &rwSetMapper{vb: versionBuilder, logger: logger},
		vaultStore:     vaultStore,
		tracer:         tracerProvider.Tracer("vault", tracing.WithMetricsOpts(tracing.MetricsOpts{})),
	}
	v.commitBatcher = runner.NewSerialRunner(v.commitTXs)
	return v
}

func (db *Vault[V]) NewQueryExecutor(ctx context.Context) (driver.QueryExecutor, error) {
	return db.vaultStore.NewGlobalLockVaultReader(ctx)
}

func (db *Vault[V]) Status(ctx context.Context, txID driver.TxID) (V, string, error) {
	tx, err := db.vaultStore.GetTxStatus(ctx, txID)
	if err != nil || tx == nil {
		return db.vcProvider.FromInt32(driver.Unknown), "", err
	}
	return db.vcProvider.FromInt32(tx.Code), tx.Message, nil
}

func (db *Vault[V]) DiscardTx(ctx context.Context, txID driver.TxID, message string) error {
	db.interceptorsLock.Lock()
	defer db.interceptorsLock.Unlock()

	if _, err := db.UnmapInterceptor(txID); err != nil {
		return err
	}
	return db.vaultStore.SetStatuses(ctx, driver.Invalid, message, txID)
}

func (db *Vault[V]) UnmapInterceptor(txID driver.TxID) (TxInterceptor, error) {
	m, err := db.unmapInterceptors(txID)
	if err != nil {
		return nil, err
	}
	return m[txID], nil
}

func (db *Vault[V]) unmapInterceptors(txIDs ...driver.TxID) (map[driver.TxID]TxInterceptor, error) {
	result, notFound := maps.SubMap(db.interceptors, txIDs...)

	if len(notFound) > 0 {
		return nil, errors.Errorf("read-write set for txids [%v] could not be found", notFound)
	}

	for txID, i := range result {
		if !i.IsClosed() {
			return nil, errors.Wrapf(ErrRWSetOpen, "attempted to retrieve read-write set for %s when done has not been called", txID)
		}
		delete(db.interceptors, txID)
	}

	return result, nil
}

func (db *Vault[V]) CommitTX(ctx context.Context, txID driver.TxID, block driver.BlockNum, indexInBloc driver.TxNum) error {
	start := time.Now()
	err := db.commitBatcher.Run(txCommitIndex{
		ctx:         ctx,
		txID:        txID,
		block:       block,
		indexInBloc: indexInBloc,
	})
	db.metrics.BatchedCommitDuration.Observe(time.Since(start).Seconds())
	return err
}

func (db *Vault[V]) commitTXs(txs []txCommitIndex) []error {
	ctx, span := db.tracer.Start(context.Background(), "batch_commit_txs")
	defer span.End()
	db.logger.Debugf("Commit %d transactions", len(txs))
	start := time.Now()
	txIDs := make([]driver.TxID, len(txs))
	for i, tx := range txs {
		txIDs[i] = tx.txID
	}
	db.logger.Debugf("UnmapInterceptors [%v]", txIDs)
	db.interceptorsLock.Lock()
	interceptors, err := db.unmapInterceptors(txIDs...)
	db.interceptorsLock.Unlock()
	if err != nil {
		return slices.Repeat(errors.Wrapf(err, "failed to unmap interceptor for [%v]", txIDs), len(txs))
	}

	inputs := make([]commitInput, len(txs))
	for i, tx := range txs {
		inputs[i] = commitInput{txCommitIndex: tx, rws: interceptors[tx.txID].RWs()}
		span.AddLink(trace.LinkFromContext(tx.ctx))
	}

	// A failure fails every tx in the batch. Transient ones (deadlock, lost
	// connection) are retried by the committer, within its retry budget.
	if err := db.commitRWs(ctx, inputs...); err != nil {
		db.vaultStore.Invalidate(txIDs...)
		return slices.Repeat(err, len(txs))
	}
	db.metrics.CommitDuration.Observe(time.Since(start).Seconds() / float64(len(txs)))
	return slices.Repeat[error](nil, len(txs))
}

func (db *Vault[V]) commitRWs(ctx context.Context, inputs ...commitInput) error {
	for _, input := range inputs {
		db.logger.DebugfContext(input.ctx, "Begin update for tx [%d:%d][%s]", input.block, input.indexInBloc, input.txID) //nolint:contextcheck // deliberately logging against this tx's own originating context (for trace correlation), not commitRWs' batch-level ctx: this call batches transactions submitted by different, possibly-already-returned callers
	}

	db.logger.Debugf("parse writes from [%d] inputs", len(inputs))
	txs, err := db.rwMapper.mapTxWrites(inputs)
	if err != nil {
		return err
	}

	return errors.Wrap(db.vaultStore.Store(ctx, txs...), "failed writing txids")
}

func (db *Vault[V]) SetDiscarded(ctx context.Context, txID driver.TxID, message string) error {
	return db.vaultStore.SetStatuses(ctx, driver.Invalid, message, txID)
}

func (db *Vault[V]) NewRWSet(ctx context.Context, txID driver.TxID) (fdriver.RWSet, error) {
	db.logger.Debugf("NewRWSet[%s]", txID)

	return db.buildRWSet(ctx, txID, EmptyRWSet(), dbdriver.LevelDefault)
}

func (db *Vault[V]) NewRWSetWithIsolationLevel(ctx context.Context, txID driver.TxID, isolationLevel dbdriver.IsolationLevel) (fdriver.RWSet, error) {
	db.logger.Debugf("NewRWSet[%s]", txID)

	return db.buildRWSet(ctx, txID, EmptyRWSet(), isolationLevel)
}

func (db *Vault[V]) NewRWSetFromBytes(ctx context.Context, txID driver.TxID, rwsetBytes []byte) (driver.RWSet, error) {
	db.logger.Debugf("NewRWSetFromBytes[%s]", txID)
	rwSet, err := db.populator.Populate(rwsetBytes)
	if err != nil {
		return nil, errors.Wrapf(err, "failed populating tx [%s]", txID)
	}

	return db.buildRWSet(ctx, txID, rwSet, dbdriver.LevelDefault)
}

func (db *Vault[V]) buildRWSet(ctx context.Context, txID driver.TxID, rws ReadWriteSet, isolationLevel dbdriver.IsolationLevel) (driver.RWSet, error) {
	qe, err := db.vaultStore.NewTxLockVaultReader(ctx, txID, isolationLevel)
	if err != nil {
		return nil, err
	}
	i := db.newInterceptor(db.logger, ctx, rws, qe, db.vaultStore, txID)

	db.interceptorsLock.Lock()
	defer db.interceptorsLock.Unlock()
	if interceptor, ok := db.interceptors[txID]; ok && !interceptor.IsClosed() {
		return nil, errors.Wrapf(ErrRWSetOpen, "rwset already exists for [%s]", txID)
	}
	db.interceptors[txID] = i

	return i, nil
}

func (db *Vault[V]) InspectRWSet(_ context.Context, rwsetBytes []byte, namespaces ...driver.Namespace) (driver.RWSet, error) {
	rwSet, err := db.populator.Populate(rwsetBytes, namespaces...)
	if err != nil {
		return nil, errors.Wrap(err, "failed populating ephemeral txID")
	}
	return &Inspector{Rws: rwSet}, nil
}

func (db *Vault[V]) Match(ctx context.Context, txID driver.TxID, rwsRaw []byte) error {
	if len(rwsRaw) == 0 {
		return errors.New("passed empty rwset")
	}

	db.logger.Debugf("UnmapInterceptor [%s]", txID)
	db.interceptorsLock.RLock()
	defer db.interceptorsLock.RUnlock()
	i, in := db.interceptors[txID]
	if !in {
		return errors.Errorf("read-write set for txid %s could not be found", txID)
	}
	if !i.IsClosed() {
		return errors.Wrapf(ErrRWSetOpen, "attempted to retrieve read-write set for %s when done has not been called", txID)
	}

	db.logger.Debugf("get lock [%s]", txID)

	rwsRaw2, err := i.Bytes()
	if err != nil {
		return err
	}

	if !bytes.Equal(rwsRaw, rwsRaw2) {
		target, err := db.InspectRWSet(ctx, rwsRaw)
		if err != nil {
			return errors.Wrap(err, "rwsets do not match")
		}
		if err2 := i.Equals(target); err2 != nil {
			return errors.Wrap(err2, "rwsets do not match")
		}
		// TODO: vault should support Fabric's rwset fully
		db.logger.Debugf("byte representation differs, but rwsets match [%s]", txID)
	}
	return nil
}

func (db *Vault[V]) Close() error {
	return db.vaultStore.Close()
}

func (db *Vault[V]) RWSExists(_ context.Context, txID driver.TxID) bool {
	db.interceptorsLock.RLock()
	defer db.interceptorsLock.RUnlock()
	_, in := db.interceptors[txID]
	return in
}

func (db *Vault[V]) Statuses(ctx context.Context, txIDs ...driver.TxID) ([]driver.TxValidationStatus[V], error) {
	it, err := db.vaultStore.GetTxStatuses(ctx, txIDs...)
	if err != nil {
		return nil, err
	}
	statuses := make([]driver.TxValidationStatus[V], 0, len(txIDs))
	err = iterators.ForEach(it, func(status *driver.TxStatus) error {
		statuses = append(statuses, driver.TxValidationStatus[V]{
			TxID:           status.TxID,
			ValidationCode: db.vcProvider.FromInt32(status.Code),
			Message:        status.Message,
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return statuses, nil
}

func (db *Vault[V]) SetStatus(ctx context.Context, txID driver.TxID, code V) error {
	return db.vaultStore.SetStatuses(ctx, db.vcProvider.ToInt32(code), "", txID)
}
