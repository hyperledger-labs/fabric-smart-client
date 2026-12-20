/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fabric

import (
	"bytes"
	"maps"
	"slices"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/rwset"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

// ReadWriteSet is the parsed read-write set of a transaction: per namespace, the keys it
// reads with the versions it read them at, the keys it writes with their values, both in the
// order the transaction recorded them, and the metadata it writes. It is read-only: the
// values its methods return are copies. Its zero value is an empty set.
type ReadWriteSet struct {
	rws rwset.ReadWriteSet
}

// Namespaces returns, sorted, every namespace the set reads, writes or writes metadata in.
func (s ReadWriteSet) Namespaces() []string {
	nss := map[string]struct{}{}
	for ns := range s.rws.Reads {
		nss[ns] = struct{}{}
	}
	for ns := range s.rws.Writes {
		nss[ns] = struct{}{}
	}
	for ns := range s.rws.MetaWrites {
		nss[ns] = struct{}{}
	}
	return slices.Sorted(maps.Keys(nss))
}

// NumReads returns the number of keys the set reads in ns.
func (s ReadWriteSet) NumReads(ns string) int {
	return len(s.rws.OrderedReads[ns])
}

// GetReadKeyAt returns the i-th key the set reads in ns, in read order. It returns an error
// if i is not in [0, NumReads(ns)).
func (s ReadWriteSet) GetReadKeyAt(ns string, i int) (string, error) {
	key, ok := s.rws.ReadSet.GetAt(ns, i)
	if !ok {
		return "", errors.Errorf("no read at index [%d] of namespace [%s]", i, ns)
	}
	return key, nil
}

// GetReadVersion returns the version the set read key at in ns. It returns an error if the
// set does not read key in ns.
func (s ReadWriteSet) GetReadVersion(ns, key string) (driver.RawVersion, error) {
	version, ok := s.rws.ReadSet.Get(ns, key)
	if !ok {
		return nil, errors.Errorf("no read of key [%s] in namespace [%s]", key, ns)
	}
	return bytes.Clone(version), nil
}

// NumWrites returns the number of keys the set writes in ns.
func (s ReadWriteSet) NumWrites(ns string) int {
	return len(s.rws.OrderedWrites[ns])
}

// GetWriteAt returns the i-th key the set writes in ns, in write order, and the value it
// writes; an empty value deletes the key. It returns an error if i is not in
// [0, NumWrites(ns)).
func (s ReadWriteSet) GetWriteAt(ns string, i int) (key string, value []byte, err error) {
	key, ok := s.rws.WriteSet.GetAt(ns, i)
	if !ok {
		return "", nil, errors.Errorf("no write at index [%d] of namespace [%s]", i, ns)
	}
	return key, bytes.Clone(s.rws.WriteSet.Get(ns, key)), nil
}

// GetWrite returns the value the set writes for key in ns; an empty value deletes the key.
// It returns an error if the set does not write key in ns.
func (s ReadWriteSet) GetWrite(ns, key string) ([]byte, error) {
	if !s.rws.WriteSet.In(ns, key) {
		return nil, errors.Errorf("no write of key [%s] in namespace [%s]", key, ns)
	}
	return bytes.Clone(s.rws.WriteSet.Get(ns, key)), nil
}

// GetStateMetadata returns the metadata the set writes for key in ns. It returns an error if
// the set writes no metadata for key in ns.
func (s ReadWriteSet) GetStateMetadata(ns, key string) (map[string][]byte, error) {
	if !s.rws.MetaWriteSet.In(ns, key) {
		return nil, errors.Errorf("no metadata write of key [%s] in namespace [%s]", key, ns)
	}
	meta := s.rws.MetaWriteSet.Get(ns, key)
	out := make(map[string][]byte, len(meta))
	for k, v := range meta {
		out[k] = bytes.Clone(v)
	}
	return out, nil
}
