/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package vault

import (
	"context"
	"maps"
	"slices"
	"sync"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/rwset"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

type VersionedQueryExecutor interface {
	GetStateMetadata(ctx context.Context, namespace, key string) (vstore.Metadata, driver.RawVersion, error)
	GetState(ctx context.Context, namespace, key string) (*driver.VaultRead, error)
	Done() error
}

type VersionComparator interface {
	Equal(v1, v2 driver.RawVersion) bool
}

type Interceptor struct {
	logger            logging.Logger
	qe                VersionedQueryExecutor
	vaultStore        TxStatusStore
	rws               rwset.ReadWriteSet
	marshaller        Marshaller
	versionComparator VersionComparator
	closed            bool
	txID              driver.TxID
	sync.RWMutex
}

func NewInterceptor(
	logger logging.Logger,
	rwSet rwset.ReadWriteSet,
	qe VersionedQueryExecutor,
	vaultStore TxStatusStore,
	txID driver.TxID,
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
		marshaller:        marshaller,
		versionComparator: versionComparator,
	}
}

func (i *Interceptor) AddReadAt(_ context.Context, ns vstore.Namespace, key string, version driver.RawVersion) error {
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

func (i *Interceptor) GetReadVersion(ns vstore.Namespace, key vstore.PKey) (driver.RawVersion, error) {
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

	val, err := i.GetState(ctx, ns, key, driver.FromStorage)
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
	for ns := range i.rws.MetaWrites {
		mergedMaps[ns] = struct{}{}
	}

	return slices.Collect(maps.Keys(mergedMaps))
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

func (i *Interceptor) SetStateMetadatas(ctx context.Context, ns vstore.Namespace, kvs map[vstore.PKey]vstore.Metadata) map[vstore.PKey]error {
	errs := make(map[vstore.PKey]error)
	for pkey, value := range kvs {
		if err := i.SetStateMetadata(ctx, ns, pkey, value); err != nil {
			errs[pkey] = err
		}
	}
	return errs
}

func (i *Interceptor) GetStateMetadata(ctx context.Context, namespace, key string, opts ...driver.GetStateOpt) (map[string][]byte, error) {
	if i.IsClosed() {
		return nil, errors.New("this instance was closed")
	}

	if len(opts) > 1 {
		return nil, errors.Errorf("a single getoption is supported, %d provided", len(opts))
	}

	opt := driver.FromStorage
	if len(opts) == 1 {
		opt = opts[0]
	}

	switch opt {
	case driver.FromStorage:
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

	case driver.FromIntermediate:
		return i.rws.MetaWriteSet.Get(namespace, key), nil

	case driver.FromBoth:
		// As Fabric commits it: none for a key the RWSet deletes, as a delete drops the
		// key's metadata even if the RWSet also writes it; the metadata the RWSet writes;
		// and otherwise the committed metadata, which a write of only the value keeps.
		if i.rws.WriteSet.In(namespace, key) && len(i.rws.WriteSet.Get(namespace, key)) == 0 {
			return nil, nil
		}
		if i.rws.MetaWriteSet.In(namespace, key) {
			return i.rws.MetaWriteSet.Get(namespace, key), nil
		}
		return i.GetStateMetadata(ctx, namespace, key, driver.FromStorage)

	default:
		return nil, errors.Errorf("invalid get option %+v", opts)
	}
}

func (i *Interceptor) GetState(ctx context.Context, namespace vstore.Namespace, key vstore.PKey, opts ...driver.GetStateOpt) ([]byte, error) {
	if i.IsClosed() {
		return nil, errors.New("this instance was closed")
	}

	if len(opts) > 1 {
		return nil, errors.Errorf("a single getoption is supported, %d provided", len(opts))
	}

	opt := driver.FromStorage
	if len(opts) == 1 {
		opt = opts[0]
	}

	switch opt {
	case driver.FromStorage:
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
		var vaultVersion driver.RawVersion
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

	case driver.FromIntermediate:
		return i.rws.WriteSet.Get(namespace, key), nil

	case driver.FromBoth:
		val, err := i.GetState(ctx, namespace, key, driver.FromIntermediate)
		if err != nil || val != nil || i.rws.WriteSet.In(namespace, key) {
			return val, err
		}

		return i.GetState(ctx, namespace, key, driver.FromStorage)

	default:
		return nil, errors.Errorf("invalid get option %+v", opts)
	}
}

// GetDirectState reads the value straight from storage, bypassing the read set.
// A key that is absent from storage yields a nil value and no error, matching
// GetState's FromStorage option.
func (i *Interceptor) GetDirectState(ctx context.Context, namespace vstore.Namespace, key string) ([]byte, error) {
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

func (i *Interceptor) Bytes() ([]byte, error) {
	return i.marshaller.Marshal(i.txID, &i.rws)
}

func (i *Interceptor) Equals(other any, nss ...string) error {
	return equalRWSets(&i.rws, other, nss)
}

// equalRWSets returns nil if other, an *Interceptor or *Inspector, has the same
// reads, writes and metadata writes as rws in the namespaces nss, or in all
// namespaces if nss is empty.
func equalRWSets(rws *rwset.ReadWriteSet, other any, nss []string) error {
	var o *rwset.ReadWriteSet
	switch other := other.(type) {
	case *Interceptor:
		o = &other.rws
	case *Inspector:
		o = &other.Rws
	default:
		return errors.Errorf("cannot compare to a value of type [%T]", other)
	}
	if err := rws.Reads.Equals(o.Reads, nss...); err != nil {
		return errors.Wrap(err, "reads do not match")
	}
	if err := rws.Writes.Equals(o.Writes, nss...); err != nil {
		return errors.Wrap(err, "writes do not match")
	}
	if err := rws.MetaWrites.Equals(o.MetaWrites, nss...); err != nil {
		return errors.Wrap(err, "meta writes do not match")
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

func (i *Interceptor) RWs() *rwset.ReadWriteSet {
	return &i.rws
}
