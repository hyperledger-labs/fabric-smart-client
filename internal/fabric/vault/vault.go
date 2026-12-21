/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package vault

import (
	"bytes"
	"context"
	"slices"
	"sync"
	"time"

	"go.opentelemetry.io/otel/trace"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/rwset"
	fstore "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/vault"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/collections/iterators"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/tracing"
)

// ErrRWSetOpen is wrapped by the error of a call that finds the read-write set
// of its transaction still open: opening another set for the transaction, or
// committing, discarding or matching it. The set stays open from the call that
// opened it until [driver.RWSet.Done], so the call can succeed once the view
// holding the set closes it.
var ErrRWSetOpen = errors.New("read-write set is open")

type TxInterceptor interface {
	driver.RWSet
	RWs() *rwset.ReadWriteSet
	Reopen(qe VersionedQueryExecutor) error
}

type Populator interface {
	Populate(rwsetBytes []byte, namespaces ...vstore.Namespace) (rwset.ReadWriteSet, error)
}

type Marshaller interface {
	Marshal(txID string, rws *rwset.ReadWriteSet) ([]byte, error)
	Append(destination *rwset.ReadWriteSet, raw []byte, nss ...string) error
}

type TxStatusStore interface {
	GetTxStatus(ctx context.Context, txID driver.TxID) (*fstore.TxStatus, error)
}

type NewInterceptorFunc func(logger logging.Logger, rwSet rwset.ReadWriteSet, qe VersionedQueryExecutor, vaultStore TxStatusStore, txid driver.TxID) TxInterceptor

type txCommitIndex struct {
	ctx         context.Context
	txID        driver.TxID
	block       driver.BlockNum
	indexInBloc driver.TxNum
}

type commitInput struct {
	txCommitIndex
	rws *rwset.ReadWriteSet
}

// Vault models a key-value Store that can be modified by committing rwsets.
type Vault struct {
	logger           logging.Logger
	interceptorsLock sync.RWMutex
	interceptors     map[driver.TxID]TxInterceptor

	newInterceptor NewInterceptorFunc
	populator      Populator
	metrics        *Metrics

	rwMapper   *rwSetMapper
	vaultStore vault.CachedVaultStore
	tracer     trace.Tracer
}

// New returns a new instance of Vault.
func New(
	logger logging.Logger,
	vaultStore vault.CachedVaultStore,
	newInterceptor NewInterceptorFunc,
	populator Populator,
	metricsProvider metrics.Provider,
	tracerProvider tracing.Provider,
	versionBuilder VersionBuilder,
) *Vault {
	return &Vault{
		logger:         logger,
		interceptors:   make(map[driver.TxID]TxInterceptor),
		newInterceptor: newInterceptor,
		populator:      populator,
		metrics:        NewMetrics(metricsProvider),
		rwMapper:       &rwSetMapper{vb: versionBuilder, logger: logger},
		vaultStore:     vaultStore,
		tracer:         tracerProvider.Tracer("vault", tracing.WithMetricsOpts(tracing.MetricsOpts{})),
	}
}

func (v *Vault) NewQueryExecutor(ctx context.Context) (driver.QueryExecutor, error) {
	return v.vaultStore.NewGlobalLockVaultReader(ctx)
}

func (v *Vault) Status(ctx context.Context, txID driver.TxID) (driver.ValidationCode, string, error) {
	tx, err := v.vaultStore.GetTxStatus(ctx, txID)
	if err != nil || tx == nil {
		return fstore.ValidationCodeOf(fstore.TxStatusUnknown), "", err
	}
	return fstore.ValidationCodeOf(tx.Code), tx.Message, nil
}

func (v *Vault) DiscardTx(ctx context.Context, txID driver.TxID, message string) error {
	v.interceptorsLock.Lock()
	defer v.interceptorsLock.Unlock()

	if _, err := v.UnmapInterceptor(txID); err != nil {
		return err
	}
	return v.vaultStore.SetStatuses(ctx, fstore.TxStatusInvalid, message, txID)
}

func (v *Vault) UnmapInterceptor(txID driver.TxID) (TxInterceptor, error) {
	m, err := v.unmapInterceptors(txID)
	if err != nil {
		return nil, err
	}
	return m[txID], nil
}

func (v *Vault) unmapInterceptors(txIDs ...driver.TxID) (map[driver.TxID]TxInterceptor, error) {
	result := make(map[driver.TxID]TxInterceptor, len(txIDs))
	var notFound []driver.TxID
	for _, txID := range txIDs {
		if i, ok := v.interceptors[txID]; ok {
			result[txID] = i
		} else {
			notFound = append(notFound, txID)
		}
	}

	if len(notFound) > 0 {
		return nil, errors.Errorf("read-write set for txids [%v] could not be found", notFound)
	}

	for txID, i := range result {
		if !i.IsClosed() {
			return nil, errors.Wrapf(ErrRWSetOpen, "attempted to retrieve read-write set for %s when done has not been called", txID)
		}
		delete(v.interceptors, txID)
	}

	return result, nil
}

func (v *Vault) CommitTX(ctx context.Context, txID driver.TxID, block driver.BlockNum, indexInBloc driver.TxNum) error {
	start := time.Now()
	err := v.commitTXs(ctx, []txCommitIndex{{
		ctx:         ctx,
		txID:        txID,
		block:       block,
		indexInBloc: indexInBloc,
	}})[0]
	v.metrics.BatchedCommitDuration.Observe(time.Since(start).Seconds())
	return err
}

// commitTXs commits txs in one batch, detached from ctx's cancellation so a
// cancelled caller does not abort a commit midway.
func (v *Vault) commitTXs(ctx context.Context, txs []txCommitIndex) []error {
	ctx, span := v.tracer.Start(context.WithoutCancel(ctx), "batch_commit_txs")
	defer span.End()
	v.logger.Debugf("Commit %d transactions", len(txs))
	start := time.Now()
	txIDs := make([]driver.TxID, len(txs))
	for i, tx := range txs {
		txIDs[i] = tx.txID
	}
	v.logger.Debugf("UnmapInterceptors [%v]", txIDs)
	v.interceptorsLock.Lock()
	interceptors, err := v.unmapInterceptors(txIDs...)
	v.interceptorsLock.Unlock()
	if err != nil {
		return slices.Repeat([]error{errors.Wrapf(err, "failed to unmap interceptor for [%v]", txIDs)}, len(txs))
	}

	inputs := make([]commitInput, len(txs))
	for i, tx := range txs {
		inputs[i] = commitInput{txCommitIndex: tx, rws: interceptors[tx.txID].RWs()}
		span.AddLink(trace.LinkFromContext(tx.ctx)) //nolint:contextcheck // links the batch span to each tx's own span
	}

	// A failure fails every tx in the batch. Transient ones (deadlock, lost
	// connection) are retried by the committer, within its retry budget.
	if err := v.commitRWs(ctx, inputs...); err != nil {
		v.vaultStore.Invalidate(txIDs...)
		return slices.Repeat([]error{err}, len(txs))
	}
	v.metrics.CommitDuration.Observe(time.Since(start).Seconds() / float64(len(txs)))
	return make([]error, len(txs))
}

func (v *Vault) commitRWs(ctx context.Context, inputs ...commitInput) error {
	for _, input := range inputs {
		v.logger.DebugfContext(input.ctx, "Begin update for tx [%d:%d][%s]", input.block, input.indexInBloc, input.txID) //nolint:contextcheck // deliberately logging against this tx's own originating context (for trace correlation), not commitRWs' batch-level ctx: this call batches transactions submitted by different, possibly-already-returned callers
	}

	v.logger.Debugf("parse writes from [%d] inputs", len(inputs))
	txs, err := v.rwMapper.mapTxWrites(inputs)
	if err != nil {
		return err
	}

	return errors.Wrap(v.vaultStore.Store(ctx, txs...), "failed writing txids")
}

func (v *Vault) SetDiscarded(ctx context.Context, txID driver.TxID, message string) error {
	return v.vaultStore.SetStatuses(ctx, fstore.TxStatusInvalid, message, txID)
}

func (v *Vault) NewRWSet(ctx context.Context, txID driver.TxID) (driver.RWSet, error) {
	v.logger.Debugf("NewRWSet[%s]", txID)

	return v.buildRWSet(ctx, txID, rwset.EmptyRWSet(), vstore.LevelDefault)
}

func (v *Vault) NewRWSetWithIsolationLevel(ctx context.Context, txID driver.TxID, isolationLevel vstore.IsolationLevel) (driver.RWSet, error) {
	v.logger.Debugf("NewRWSet[%s]", txID)

	return v.buildRWSet(ctx, txID, rwset.EmptyRWSet(), isolationLevel)
}

func (v *Vault) NewRWSetFromBytes(ctx context.Context, txID driver.TxID, rwsetBytes []byte) (driver.RWSet, error) {
	v.logger.Debugf("NewRWSetFromBytes[%s]", txID)
	rwSet, err := v.populator.Populate(rwsetBytes)
	if err != nil {
		return nil, errors.Wrapf(err, "failed populating tx [%s]", txID)
	}

	return v.buildRWSet(ctx, txID, rwSet, vstore.LevelDefault)
}

func (v *Vault) buildRWSet(ctx context.Context, txID driver.TxID, rws rwset.ReadWriteSet, isolationLevel vstore.IsolationLevel) (driver.RWSet, error) {
	qe, err := v.vaultStore.NewTxLockVaultReader(ctx, txID, isolationLevel)
	if err != nil {
		return nil, err
	}
	i := v.newInterceptor(v.logger, rws, qe, v.vaultStore, txID)

	v.interceptorsLock.Lock()
	defer v.interceptorsLock.Unlock()
	if interceptor, ok := v.interceptors[txID]; ok && !interceptor.IsClosed() {
		return nil, errors.Wrapf(ErrRWSetOpen, "rwset already exists for [%s]", txID)
	}
	v.interceptors[txID] = i

	return i, nil
}

func (v *Vault) InspectRWSet(_ context.Context, rwsetBytes []byte, namespaces ...vstore.Namespace) (driver.RWSet, error) {
	rwSet, err := v.populator.Populate(rwsetBytes, namespaces...)
	if err != nil {
		return nil, errors.Wrap(err, "failed populating ephemeral txID")
	}
	return &Inspector{Rws: rwSet}, nil
}

func (v *Vault) Match(ctx context.Context, txID driver.TxID, rwsRaw []byte) error {
	if len(rwsRaw) == 0 {
		return errors.New("passed empty rwset")
	}

	v.logger.Debugf("UnmapInterceptor [%s]", txID)
	v.interceptorsLock.RLock()
	defer v.interceptorsLock.RUnlock()
	i, in := v.interceptors[txID]
	if !in {
		return errors.Errorf("read-write set for txid %s could not be found", txID)
	}
	if !i.IsClosed() {
		return errors.Wrapf(ErrRWSetOpen, "attempted to retrieve read-write set for %s when done has not been called", txID)
	}

	v.logger.Debugf("get lock [%s]", txID)

	rwsRaw2, err := i.Bytes()
	if err != nil {
		return err
	}

	if !bytes.Equal(rwsRaw, rwsRaw2) {
		target, err := v.InspectRWSet(ctx, rwsRaw)
		if err != nil {
			return errors.Wrap(err, "rwsets do not match")
		}
		if err2 := i.Equals(target); err2 != nil {
			return errors.Wrap(err2, "rwsets do not match")
		}
		// TODO: vault should support Fabric's rwset fully
		v.logger.Debugf("byte representation differs, but rwsets match [%s]", txID)
	}
	return nil
}

func (v *Vault) Close() error {
	return v.vaultStore.Close()
}

func (v *Vault) RWSExists(_ context.Context, txID driver.TxID) bool {
	v.interceptorsLock.RLock()
	defer v.interceptorsLock.RUnlock()
	_, in := v.interceptors[txID]
	return in
}

func (v *Vault) Statuses(ctx context.Context, txIDs ...driver.TxID) ([]driver.TxValidationStatus, error) {
	it, err := v.vaultStore.GetTxStatuses(ctx, txIDs...)
	if err != nil {
		return nil, err
	}
	statuses := make([]driver.TxValidationStatus, 0, len(txIDs))
	err = iterators.ForEach(it, func(status *fstore.TxStatus) error {
		statuses = append(statuses, driver.TxValidationStatus{
			TxID:           status.TxID,
			ValidationCode: fstore.ValidationCodeOf(status.Code),
			Message:        status.Message,
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return statuses, nil
}

func (v *Vault) SetStatus(ctx context.Context, txID driver.TxID, code driver.ValidationCode) error {
	return v.vaultStore.SetStatuses(ctx, fstore.TxStatusCodeOf(code), "", txID)
}
