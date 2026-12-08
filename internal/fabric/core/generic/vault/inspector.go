/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package vault

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	driver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

type Inspector struct {
	Rws driver.ReadWriteSet
}

func (*Inspector) IsValid(context.Context) error {
	return nil
}

func (*Inspector) IsClosed() bool {
	return false
}

func (*Inspector) SetState(context.Context, driver.Namespace, driver.PKey, driver.RawValue) error {
	panic("programming error: the rwset inspector is read-only")
}

func (*Inspector) AddReadAt(_ context.Context, _ driver.Namespace, _ string, _ driver.Version) error {
	panic("programming error: the rwset inspector is read-only")
}

func (i *Inspector) GetState(_ context.Context, namespace driver.Namespace, key driver.PKey, _ ...driver.GetStateOpt) (driver.RawValue, error) {
	return i.Rws.WriteSet.Get(namespace, key), nil
}

func (*Inspector) GetDirectState(context.Context, driver.Namespace, driver.PKey) ([]byte, error) {
	panic("programming error: no access to query executor")
}

func (*Inspector) DeleteState(context.Context, driver.Namespace, driver.PKey) error {
	panic("programming error: the rwset inspector is read-only")
}

func (i *Inspector) GetStateMetadata(_ context.Context, namespace driver.Namespace, key driver.PKey, _ ...driver.GetStateOpt) (driver.Metadata, error) {
	return i.Rws.MetaWriteSet.Get(namespace, key), nil
}

func (*Inspector) SetStateMetadata(context.Context, driver.Namespace, driver.PKey, driver.Metadata) error {
	panic("programming error: the rwset inspector is read-only")
}

func (*Inspector) SetStateMetadatas(_ context.Context, _ driver.Namespace, _ map[driver.PKey]driver.VaultMetadataValue) map[driver.PKey]error {
	panic("programming error: the rwset inspector is read-only")
}

func (i *Inspector) GetReadKeyAt(ns driver.Namespace, pos int) (driver.PKey, error) {
	key, in := i.Rws.ReadSet.GetAt(ns, pos)
	if !in {
		return "", errors.Errorf("no read at position %d for namespace %s", pos, ns)
	}
	return key, nil
}

func (i *Inspector) GetReadVersion(ns driver.Namespace, key driver.PKey) (driver.RawVersion, error) {
	version, in := i.Rws.ReadSet.Get(ns, key)
	if !in {
		return nil, errors.Errorf("no read of key %s for namespace %s", key, ns)
	}
	return version, nil
}

func (i *Inspector) GetReadAt(ctx context.Context, ns driver.Namespace, pos int) (driver.PKey, driver.RawValue, error) {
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

func (i *Inspector) GetWriteAt(ns driver.Namespace, pos int) (driver.PKey, driver.RawValue, error) {
	key, in := i.Rws.WriteSet.GetAt(ns, pos)
	if !in {
		return "", nil, errors.Errorf("no write at position %d for namespace %s", pos, ns)
	}

	return key, i.Rws.WriteSet.Get(ns, key), nil
}

func (i *Inspector) NumReads(ns driver.Namespace) int {
	return len(i.Rws.Reads[ns])
}

func (i *Inspector) NumWrites(ns driver.Namespace) int {
	return len(i.Rws.Writes[ns])
}

func (i *Inspector) Namespaces() []driver.Namespace {
	mergedMaps := map[driver.Namespace]struct{}{}

	for ns := range i.Rws.Reads {
		mergedMaps[ns] = struct{}{}
	}
	for ns := range i.Rws.Writes {
		mergedMaps[ns] = struct{}{}
	}

	namespaces := make([]driver.Namespace, 0, len(mergedMaps))
	for ns := range mergedMaps {
		namespaces = append(namespaces, ns)
	}

	return namespaces
}

func (*Inspector) AppendRWSet(driver.RawValue, ...driver.Namespace) error {
	panic("programming error: the rwset inspector is read-only")
}

func (*Inspector) Bytes() ([]byte, error) {
	panic("programming error: unexpected call")
}

func (*Inspector) Equals(_ any, _ ...driver.Namespace) error {
	panic("programming error: unexpected call")
}

func (*Inspector) Done() {
}

func (*Inspector) Clear(driver.Namespace) error {
	panic("programming error: unexpected call")
}
