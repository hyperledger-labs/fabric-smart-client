/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package vault

import (
	"context"
	"maps"
	"slices"

	fstore "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

type Inspector struct {
	Rws driver.ReadWriteSet
}

func (*Inspector) IsClosed() bool {
	return false
}

func (*Inspector) SetState(context.Context, vstore.Namespace, vstore.PKey, vstore.RawValue) error {
	panic("programming error: the rwset inspector is read-only")
}

func (*Inspector) AddReadAt(_ context.Context, _ vstore.Namespace, _ string, _ driver.RawVersion) error {
	panic("programming error: the rwset inspector is read-only")
}

func (i *Inspector) GetState(_ context.Context, namespace vstore.Namespace, key vstore.PKey, _ ...driver.GetStateOpt) (vstore.RawValue, error) {
	return i.Rws.WriteSet.Get(namespace, key), nil
}

func (*Inspector) GetDirectState(context.Context, vstore.Namespace, vstore.PKey) ([]byte, error) {
	panic("programming error: no access to query executor")
}

func (*Inspector) DeleteState(context.Context, vstore.Namespace, vstore.PKey) error {
	panic("programming error: the rwset inspector is read-only")
}

func (i *Inspector) GetStateMetadata(_ context.Context, namespace vstore.Namespace, key vstore.PKey, _ ...driver.GetStateOpt) (vstore.Metadata, error) {
	return i.Rws.MetaWriteSet.Get(namespace, key), nil
}

func (*Inspector) SetStateMetadata(context.Context, vstore.Namespace, vstore.PKey, vstore.Metadata) error {
	panic("programming error: the rwset inspector is read-only")
}

func (*Inspector) SetStateMetadatas(_ context.Context, _ vstore.Namespace, _ map[vstore.PKey]fstore.VaultMetadataValue) map[vstore.PKey]error {
	panic("programming error: the rwset inspector is read-only")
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

func (i *Inspector) GetReadAt(ctx context.Context, ns vstore.Namespace, pos int) (vstore.PKey, vstore.RawValue, error) {
	key, in := i.Rws.ReadSet.GetAt(ns, pos)
	if !in {
		return "", nil, errors.Errorf("no read at position %d for namespace %s", pos, ns)
	}

	val, err := i.GetState(ctx, ns, key)
	if err != nil {
		return "", nil, err
	}

	return key, val, nil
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

	return slices.Collect(maps.Keys(mergedMaps))
}

func (*Inspector) Bytes() ([]byte, error) {
	panic("programming error: unexpected call")
}

func (*Inspector) Equals(_ any, _ ...vstore.Namespace) error {
	panic("programming error: unexpected call")
}

func (*Inspector) Done() {
}
