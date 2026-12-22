/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package vault

import (
	"context"
	"maps"
	"slices"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/rwset"
	fstore "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

// errReadOnly is the error of every write to an Inspector.
var errReadOnly = errors.New("an inspected rwset is read-only")

// Inspector is the read-only RWSet of Vault.InspectRWSet. Its GetState and
// GetStateMetadata read the write set, whatever the option.
type Inspector struct {
	Rws rwset.ReadWriteSet
}

func (*Inspector) IsClosed() bool {
	return false
}

func (*Inspector) SetState(context.Context, vstore.Namespace, vstore.PKey, vstore.RawValue) error {
	return errReadOnly
}

func (*Inspector) AddReadAt(_ context.Context, _ vstore.Namespace, _ string, _ driver.RawVersion) error {
	return errReadOnly
}

func (i *Inspector) GetState(_ context.Context, namespace vstore.Namespace, key vstore.PKey, opts ...driver.GetStateOpt) (vstore.RawValue, error) {
	if err := checkStateOpts(opts); err != nil {
		return nil, err
	}
	return i.Rws.WriteSet.Get(namespace, key), nil
}

// checkStateOpts returns an error for more than one option or an unknown one.
func checkStateOpts(opts []driver.GetStateOpt) error {
	if len(opts) > 1 {
		return errors.Errorf("a single getoption is supported, %d provided", len(opts))
	}
	if len(opts) == 1 && opts[0] != driver.FromStorage && opts[0] != driver.FromIntermediate && opts[0] != driver.FromBoth {
		return errors.Errorf("invalid get option %+v", opts)
	}
	return nil
}

func (*Inspector) GetDirectState(context.Context, vstore.Namespace, vstore.PKey) ([]byte, error) {
	return nil, errors.New("an inspected rwset has no ledger")
}

func (*Inspector) DeleteState(context.Context, vstore.Namespace, vstore.PKey) error {
	return errReadOnly
}

func (i *Inspector) GetStateMetadata(_ context.Context, namespace vstore.Namespace, key vstore.PKey, opts ...driver.GetStateOpt) (vstore.Metadata, error) {
	if err := checkStateOpts(opts); err != nil {
		return nil, err
	}
	return i.Rws.MetaWriteSet.Get(namespace, key), nil
}

func (*Inspector) SetStateMetadata(context.Context, vstore.Namespace, vstore.PKey, vstore.Metadata) error {
	return errReadOnly
}

func (*Inspector) SetStateMetadatas(_ context.Context, _ vstore.Namespace, kvs map[vstore.PKey]fstore.VaultMetadataValue) map[vstore.PKey]error {
	errs := make(map[vstore.PKey]error, len(kvs))
	for key := range kvs {
		errs[key] = errReadOnly
	}
	return errs
}

func (i *Inspector) GetReadKeyAt(ns vstore.Namespace, pos int) (vstore.PKey, error) {
	key, in := i.Rws.ReadSet.GetAt(ns, pos)
	if !in {
		return "", errors.Errorf("no read at position %d for namespace %s", pos, ns)
	}
	return key, nil
}

func (i *Inspector) GetReadVersion(ns vstore.Namespace, key vstore.PKey) (driver.RawVersion, error) {
	version, in := i.Rws.ReadSet.Get(ns, key)
	if !in {
		return nil, errors.Errorf("no read of key %s for namespace %s", key, ns)
	}
	return version, nil
}

// GetReadAt returns an error: an inspected rwset has no ledger to load the read from.
// GetReadKeyAt and GetReadVersion return the read itself.
func (*Inspector) GetReadAt(_ context.Context, ns vstore.Namespace, pos int) (vstore.PKey, vstore.RawValue, error) {
	return "", nil, errors.Errorf("cannot load read at position %d for namespace %s: an inspected rwset has no ledger", pos, ns)
}

func (i *Inspector) GetWriteAt(ns vstore.Namespace, pos int) (vstore.PKey, vstore.RawValue, error) {
	key, in := i.Rws.WriteSet.GetAt(ns, pos)
	if !in {
		return "", nil, errors.Errorf("no write at position %d for namespace %s", pos, ns)
	}

	return key, i.Rws.WriteSet.Get(ns, key), nil
}

func (i *Inspector) NumReads(ns vstore.Namespace) int {
	return len(i.Rws.Reads[ns])
}

func (i *Inspector) NumWrites(ns vstore.Namespace) int {
	return len(i.Rws.Writes[ns])
}

func (i *Inspector) Namespaces() []vstore.Namespace {
	mergedMaps := map[vstore.Namespace]struct{}{}

	for ns := range i.Rws.Reads {
		mergedMaps[ns] = struct{}{}
	}
	for ns := range i.Rws.Writes {
		mergedMaps[ns] = struct{}{}
	}
	for ns := range i.Rws.MetaWrites {
		mergedMaps[ns] = struct{}{}
	}

	return slices.Collect(maps.Keys(mergedMaps))
}

// Bytes returns an error: an inspected rwset has no transaction ID to
// serialize it with.
func (*Inspector) Bytes() ([]byte, error) {
	return nil, errors.New("cannot serialize an inspected rwset")
}

func (i *Inspector) Equals(other any, nss ...vstore.Namespace) error {
	return equalRWSets(&i.Rws, other, nss)
}

func (*Inspector) Done() {
}
