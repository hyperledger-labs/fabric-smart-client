/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package vault

import (
	"context"
	"sync"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	fdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

type VersionedQueryExecutor interface {
	GetStateMetadata(ctx context.Context, namespace, key string) (fdriver.Metadata, fdriver.RawVersion, error)
	GetState(ctx context.Context, namespace, key string) (*fdriver.VaultRead, error)
	Done() error
}

type VersionComparator interface {
	Equal(v1, v2 fdriver.RawVersion) bool
}

type Interceptor struct {
	logger            logging.Logger
	qe                VersionedQueryExecutor
	vaultStore        TxStatusStore
	rws               fdriver.ReadWriteSet
	marshaller        Marshaller
	versionComparator VersionComparator
	closed            bool
	txID              fdriver.TxID
	vcProvider        fdriver.ValidationCodeProvider // TODO
	sync.RWMutex
}

func NewInterceptor(
	logger logging.Logger,
	rwSet fdriver.ReadWriteSet,
	qe VersionedQueryExecutor,
	vaultStore TxStatusStore,
	txID fdriver.TxID,
	vcProvider fdriver.ValidationCodeProvider,
	marshaller Marshaller,
	versionComparator VersionComparator,
) *Interceptor {
	logger.Debugf("new interceptor [%s]", txID)

	return &Interceptor{
		logger:            logger,
		txID:              txID,
		qe:                qe,
		vaultStore:        vaultStore,
		rws:               rwSet,
		vcProvider:        vcProvider,
		marshaller:        marshaller,
		versionComparator: versionComparator,
	}
}

// IsValid reports an error if a key in the read set is no longer at the version it was
// read at; a key that is absent from storage has no version. It reads storage under ctx.
func (i *Interceptor) IsValid(ctx context.Context) error {
	i.RLock()
	defer i.RUnlock()
	if i.qe == nil {
		return nil
	}
	for ns, nsMap := range i.rws.Reads {
		for k, v := range nsMap {
			vv, err := i.qe.GetState(ctx, ns, k)
			if err != nil {
				return err
			}
			var vaultVersion fdriver.RawVersion
			if vv != nil {
				vaultVersion = vv.Version
			}
			if !i.versionComparator.Equal(v, vaultVersion) {
				return errors.Errorf("invalid read [%s:%s]: vault at version [%v], read-write set at version [%v]", ns, k, vaultVersion, v)
			}
		}
	}
	return nil
}

func (i *Interceptor) Clear(ns string) error {
	if i.IsClosed() {
		return errors.New("this instance was closed")
	}

	i.rws.ReadSet.Clear(ns)
	i.rws.WriteSet.Clear(ns)
	i.rws.MetaWriteSet.Clear(ns)

	return nil
}

func (i *Interceptor) AddReadAt(_ context.Context, ns fdriver.Namespace, key string, version fdriver.Version) error {
	i.rws.ReadSet.Add(ns, key, version)
	return nil
}

func (i *Interceptor) GetReadKeyAt(ns string, pos int) (string, error) {
	if i.IsClosed() {
		return "", errors.New("this instance was closed")
	}

	key, in := i.rws.ReadSet.GetAt(ns, pos)
	if !in {
		return "", errors.Errorf("no read at position %d for namespace %s", pos, ns)
	}

	return key, nil
}

func (i *Interceptor) GetReadVersion(ns fdriver.Namespace, key fdriver.PKey) (fdriver.RawVersion, error) {
	if i.IsClosed() {
		return nil, errors.New("this instance was closed")
	}

	version, in := i.rws.ReadSet.Get(ns, key)
	if !in {
		return nil, errors.Errorf("no read of key %s for namespace %s", key, ns)
	}

	return version, nil
}

func (i *Interceptor) GetReadAt(ctx context.Context, ns string, pos int) (string, []byte, error) {
	if i.IsClosed() {
		return "", nil, errors.New("this instance was closed")
	}

	key, in := i.rws.ReadSet.GetAt(ns, pos)
	if !in {
		return "", nil, errors.Errorf("no read at position %d for namespace %s", pos, ns)
	}

	val, err := i.GetState(ctx, ns, key, fdriver.FromStorage)
	if err != nil {
		return "", nil, err
	}

	return key, val, nil
}

func (i *Interceptor) GetWriteAt(ns string, pos int) (string, []byte, error) {
	if i.IsClosed() {
		return "", nil, errors.New("this instance was closed")
	}

	key, in := i.rws.WriteSet.GetAt(ns, pos)
	if !in {
		return "", nil, errors.Errorf("no write at position %d for namespace %s", pos, ns)
	}

	return key, i.rws.WriteSet.Get(ns, key), nil
}

func (i *Interceptor) NumReads(ns string) int {
	return len(i.rws.Reads[ns])
}

func (i *Interceptor) NumWrites(ns string) int {
	return len(i.rws.Writes[ns])
}

func (i *Interceptor) Namespaces() []string {
	mergedMaps := map[string]struct{}{}

	for ns := range i.rws.Reads {
		mergedMaps[ns] = struct{}{}
	}
	for ns := range i.rws.Writes {
		mergedMaps[ns] = struct{}{}
	}

	namespaces := make([]string, 0, len(mergedMaps))
	for ns := range mergedMaps {
		namespaces = append(namespaces, ns)
	}

	return namespaces
}

func (i *Interceptor) DeleteState(ctx context.Context, namespace, key string) error {
	if i.IsClosed() {
		return errors.New("this instance was closed")
	}

	return i.SetState(ctx, namespace, key, nil)
}

func (i *Interceptor) SetState(_ context.Context, namespace, key string, value []byte) error {
	if i.IsClosed() {
		return errors.New("this instance was closed")
	}
	i.logger.Debugf("SetState [%s,%s], value of length [%d]", namespace, key, len(value))

	return i.rws.WriteSet.Add(namespace, key, value)
}

func (i *Interceptor) SetStateMetadata(_ context.Context, namespace, key string, value map[string][]byte) error {
	if i.IsClosed() {
		return errors.New("this instance was closed")
	}

	return i.rws.MetaWriteSet.Add(namespace, key, value)
}

func (i *Interceptor) SetStateMetadatas(ctx context.Context, ns fdriver.Namespace, kvs map[fdriver.PKey]fdriver.Metadata) map[fdriver.PKey]error {
	errs := make(map[fdriver.PKey]error)
	for pkey, value := range kvs {
		if err := i.SetStateMetadata(ctx, ns, pkey, value); err != nil {
			errs[pkey] = err
		}
	}
	return errs
}

func (i *Interceptor) GetStateMetadata(ctx context.Context, namespace, key string, opts ...fdriver.GetStateOpt) (map[string][]byte, error) {
	if i.IsClosed() {
		return nil, errors.New("this instance was closed")
	}

	if len(opts) > 1 {
		return nil, errors.Errorf("a single getoption is supported, %d provided", len(opts))
	}

	opt := fdriver.FromStorage
	if len(opts) == 1 {
		opt = opts[0]
	}

	switch opt {
	case fdriver.FromStorage:
		i.RLock()
		if i.qe == nil {
			i.RUnlock()
			return nil, errors.New("this instance is write only")
		}
		val, vaultVersion, err := i.qe.GetStateMetadata(ctx, namespace, key)
		if err != nil {
			i.RUnlock()
			return nil, err
		}
		i.RUnlock()

		version, in := i.rws.ReadSet.Get(namespace, key)
		i.logger.Debugf("got states: [%v] - [%v]", version, vaultVersion)
		if in {
			if !i.versionComparator.Equal(version, vaultVersion) {
				return nil, errors.Errorf("invalid metadata read: previous value returned at version [%v], current value at version [%v]", version, vaultVersion)
			}
		} else {
			i.rws.ReadSet.Add(namespace, key, vaultVersion)
		}

		return val, nil

	case fdriver.FromIntermediate:
		return i.rws.MetaWriteSet.Get(namespace, key), nil

	case fdriver.FromBoth:
		val, err := i.GetStateMetadata(ctx, namespace, key, fdriver.FromIntermediate)
		if err != nil || val != nil || i.rws.WriteSet.In(namespace, key) {
			return val, err
		}

		return i.GetStateMetadata(ctx, namespace, key, fdriver.FromStorage)

	default:
		return nil, errors.Errorf("invalid get option %+v", opts)
	}
}

func (i *Interceptor) GetState(ctx context.Context, namespace fdriver.Namespace, key fdriver.PKey, opts ...fdriver.GetStateOpt) ([]byte, error) {
	if i.IsClosed() {
		return nil, errors.New("this instance was closed")
	}

	if len(opts) > 1 {
		return nil, errors.Errorf("a single getoption is supported, %d provided", len(opts))
	}

	opt := fdriver.FromStorage
	if len(opts) == 1 {
		opt = opts[0]
	}

	switch opt {
	case fdriver.FromStorage:
		i.RLock()
		if i.qe == nil {
			i.RUnlock()
			return nil, errors.New("this instance is write only")
		}
		vv, err := i.qe.GetState(ctx, namespace, key)
		if err != nil {
			i.RUnlock()
			return nil, err
		}
		i.RUnlock()
		var vaultVersion fdriver.Version
		if vv != nil {
			vaultVersion = vv.Version
		}
		version, in := i.rws.ReadSet.Get(namespace, key)
		if in {
			if !i.versionComparator.Equal(version, vaultVersion) {
				return nil, errors.Errorf("invalid read [%s:%s]: previous value returned at version [%v], current value at version [%v]", namespace, key, version, vaultVersion)
			}
		} else {
			i.rws.ReadSet.Add(namespace, key, vaultVersion)
		}
		if vv == nil {
			return []byte(nil), nil
		}
		return vv.Raw, nil

	case fdriver.FromIntermediate:
		return i.rws.WriteSet.Get(namespace, key), nil

	case fdriver.FromBoth:
		val, err := i.GetState(ctx, namespace, key, fdriver.FromIntermediate)
		if err != nil || val != nil || i.rws.WriteSet.In(namespace, key) {
			return val, err
		}

		return i.GetState(ctx, namespace, key, fdriver.FromStorage)

	default:
		return nil, errors.Errorf("invalid get option %+v", opts)
	}
}

// GetDirectState reads the value straight from storage, bypassing the read set.
// A key that is absent from storage yields a nil value and no error, matching
// GetState's FromStorage option.
func (i *Interceptor) GetDirectState(ctx context.Context, namespace fdriver.Namespace, key string) ([]byte, error) {
	if i.IsClosed() {
		return nil, errors.New("this instance was closed")
	}

	i.RLock()
	if i.qe == nil {
		i.RUnlock()
		return nil, errors.New("this instance is write only")
	}
	vv, err := i.qe.GetState(ctx, namespace, key)
	if err != nil {
		i.RUnlock()
		return nil, err
	}
	i.RUnlock()

	if vv == nil {
		return []byte(nil), nil
	}
	return vv.Raw, nil
}

func (i *Interceptor) AppendRWSet(raw []byte, nss ...string) error {
	if i.IsClosed() {
		return errors.New("this instance was closed")
	}

	return i.marshaller.Append(&i.rws, raw, nss...)
}

func (i *Interceptor) Bytes() ([]byte, error) {
	return i.marshaller.Marshal(i.txID, &i.rws)
}

func (i *Interceptor) Equals(other any, nss ...string) error {
	switch o := other.(type) {
	case *Interceptor:
		if err := i.rws.Reads.Equals(o.rws.Reads, nss...); err != nil {
			return errors.Wrap(err, "reads do not match")
		}
		if err := i.rws.Writes.Equals(o.rws.Writes, nss...); err != nil {
			return errors.Wrap(err, "writes do not match")
		}
		if err := i.rws.MetaWrites.Equals(o.rws.MetaWrites, nss...); err != nil {
			return errors.Wrap(err, "meta writes do not match")
		}
	case *Inspector:
		if err := i.rws.Reads.Equals(o.Rws.Reads, nss...); err != nil {
			return errors.Wrap(err, "reads do not match")
		}
		if err := i.rws.Writes.Equals(o.Rws.Writes, nss...); err != nil {
			return errors.Wrap(err, "writes do not match")
		}
		if err := i.rws.MetaWrites.Equals(o.Rws.MetaWrites, nss...); err != nil {
			return errors.Wrap(err, "meta writes do not match")
		}
	default:
		return errors.Errorf("cannot compare to a value of type [%T]", other)
	}
	return nil
}

func (i *Interceptor) Done() {
	i.logger.Debugf("Done with [%s], closed [%v]", i.txID, i.IsClosed())
	i.Lock()
	defer i.Unlock()
	if !i.closed {
		i.closed = true
		if i.qe != nil {
			if err := i.qe.Done(); err != nil {
				i.logger.Warnf("Failed to close qe: [%v]", err)
			}
		}
	}
}

func (i *Interceptor) Reopen(qe VersionedQueryExecutor) error {
	i.logger.Debugf("Reopen with [%s], closed [%v]", i.txID, i.IsClosed())
	if !i.IsClosed() {
		return errors.New("already open")
	}
	i.Lock()
	defer i.Unlock()
	i.qe = qe
	i.closed = false
	return nil
}

func (i *Interceptor) IsClosed() bool {
	i.RLock()
	defer i.RUnlock()
	return i.closed
}

func (i *Interceptor) RWs() *fdriver.ReadWriteSet {
	return &i.rws
}
