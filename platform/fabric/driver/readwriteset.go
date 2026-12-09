/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"bytes"
	"maps"
	"slices"
	"sort"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/storage/keys"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

type ReadWriteSet struct {
	ReadSet
	WriteSet
	MetaWriteSet
}

type MetaWrites = driver.Metadata

type KeyedMetaWrites map[string]MetaWrites

func (r KeyedMetaWrites) Equals(o KeyedMetaWrites) error {
	return entriesEqual(r, o, func(a, b MetaWrites) error { return entriesEqual(a, b, valuesEqual) })
}

type NamespaceKeyedMetaWrites map[driver.Namespace]KeyedMetaWrites

func (r NamespaceKeyedMetaWrites) Equals(o NamespaceKeyedMetaWrites, nss ...string) error {
	return entriesEqual(r, o, KeyedMetaWrites.Equals, nss...)
}

type MetaWriteSet struct {
	MetaWrites NamespaceKeyedMetaWrites
}

func (w *MetaWriteSet) Add(ns, key string, meta map[string][]byte) error {
	if err := keys.ValidateNs(ns); err != nil {
		return err
	}

	nsMap, in := w.MetaWrites[ns]
	if !in {
		nsMap = KeyedMetaWrites{}
		w.MetaWrites[ns] = nsMap
	}

	metadata := map[string][]byte{}
	for k, v := range meta {
		metadata[k] = append([]byte(nil), v...)
	}

	nsMap[key] = metadata

	return nil
}

func (w *MetaWriteSet) Get(ns, key string) map[string][]byte {
	return w.MetaWrites[ns][key]
}

func (w *MetaWriteSet) In(ns, key string) bool {
	_, in := w.MetaWrites[ns][key]
	return in
}

func (w *MetaWriteSet) Clear(ns string) {
	w.MetaWrites[ns] = KeyedMetaWrites{}
}

type NamespaceWrites map[driver.PKey]driver.RawValue

func (r NamespaceWrites) Keys() []string {
	return slices.AppendSeq(make([]string, 0, len(r)), maps.Keys(r))
}

func (r NamespaceWrites) Equals(o NamespaceWrites) error {
	return entriesEqual(r, o, valuesEqual)
}

type Writes map[driver.Namespace]NamespaceWrites

func (r Writes) Equals(o Writes, nss ...string) error {
	return entriesEqual(r, o, NamespaceWrites.Equals, nss...)
}

type WriteSet struct {
	Writes        Writes
	OrderedWrites map[string][]string
}

func (w *WriteSet) Add(ns, key string, value []byte) error {
	if err := keys.ValidateNs(ns); err != nil {
		return err
	}

	nsMap, in := w.Writes[ns]
	if !in {
		nsMap = map[string][]byte{}

		w.Writes[ns] = nsMap
		w.OrderedWrites[ns] = make([]string, 0, 8)
	}

	_, exists := nsMap[key]
	nsMap[key] = append([]byte(nil), value...)
	if !exists {
		w.OrderedWrites[ns] = append(w.OrderedWrites[ns], key)
	}

	return nil
}

func (w *WriteSet) Get(ns, key string) []byte {
	return w.Writes[ns][key]
}

func (w *WriteSet) GetAt(ns string, i int) (key string, in bool) {
	slice := w.OrderedWrites[ns]
	if i < 0 || i > len(slice)-1 {
		return "", false
	}

	return slice[i], true
}

func (w *WriteSet) In(ns, key string) bool {
	_, in := w.Writes[ns][key]
	return in
}

func (w *WriteSet) Clear(ns string) {
	w.Writes[ns] = map[string][]byte{}
	w.OrderedWrites[ns] = []string{}
}

type Version = driver.RawVersion

type NamespaceReads map[string]Version

func (r NamespaceReads) Equals(o NamespaceReads) error {
	return entriesEqual(r, o, valuesEqual)
}

type Reads map[driver.Namespace]NamespaceReads

func (r Reads) Equals(o Reads, nss ...driver.Namespace) error {
	return entriesEqual(r, o, NamespaceReads.Equals, nss...)
}

type ReadSet struct {
	Reads        Reads
	OrderedReads map[string][]string
}

func (r *ReadSet) Add(ns driver.Namespace, key string, version Version) {
	nsMap, in := r.Reads[ns]
	if !in {
		nsMap = make(map[driver.Namespace]Version)

		r.Reads[ns] = nsMap
		r.OrderedReads[ns] = make([]string, 0, 8)
	}

	_, exists := nsMap[key]
	nsMap[key] = version
	if !exists {
		r.OrderedReads[ns] = append(r.OrderedReads[ns], key)
	}
}

func (r *ReadSet) Get(ns driver.Namespace, key string) (Version, bool) {
	entry, in := r.Reads[ns][key]
	return entry, in
}

func (r *ReadSet) GetAt(ns driver.Namespace, i int) (string, bool) {
	slice := r.OrderedReads[ns]
	if i < 0 || i > len(slice)-1 {
		return "", false
	}

	return slice[i], true
}

func (r *ReadSet) Clear(ns driver.Namespace) {
	r.Reads[ns] = map[string]Version{}
	r.OrderedReads[ns] = []string{}
}

// entriesEqual returns an error describing the first difference between r and
// o, restricted to the keys in nss when given: a key held by one map only, or a
// key whose values compare differently, with the compare error wrapped in the
// key. The error names keys, never values.
func entriesEqual[T any](r, o map[string]T, compare func(T, T) error, nss ...driver.Namespace) error {
	rKeys := getKeys(r, nss...)
	sort.Strings(rKeys)
	for _, key := range rKeys {
		oValue, ok := o[key]
		if !ok {
			return errors.Errorf("entry [%s] missing in the other set", key)
		}
		if err := compare(r[key], oValue); err != nil {
			return errors.WithMessagef(err, "entry [%s]", key)
		}
	}
	// Every key of r is in o, so o holds more keys exactly when the counts differ.
	oKeys := getKeys(o, nss...)
	if len(oKeys) != len(rKeys) {
		sort.Strings(oKeys)
		for _, key := range oKeys {
			if _, ok := r[key]; !ok {
				return errors.Errorf("entry [%s] missing in this set", key)
			}
		}
	}
	return nil
}

// valuesEqual compares two raw values and describes a difference by length
// only. A hash would not hide a short value such as an amount or a version:
// hashing the likely candidates finds it.
func valuesEqual(a, b []byte) error {
	if bytes.Equal(a, b) {
		return nil
	}
	return errors.Errorf("values differ [len=%d]!=[len=%d]", len(a), len(b))
}

func getKeys[V any](m map[driver.Namespace]V, nss ...driver.Namespace) []string {
	metaWriteNamespaces := slices.AppendSeq(make([]string, 0, len(m)), maps.Keys(m))
	if len(nss) == 0 {
		return metaWriteNamespaces
	}
	var res []string
	for _, ns := range metaWriteNamespaces {
		if slices.Contains(nss, ns) {
			res = append(res, ns)
		}
	}
	return res
}

// EmptyRWSet returns a read-write set with no reads, writes or metadata writes.
func EmptyRWSet() ReadWriteSet {
	return ReadWriteSet{
		OrderedReads:  map[string][]string{},
		Reads:         Reads{},
		OrderedWrites: map[string][]string{},
		Writes:        Writes{},
		MetaWrites:    NamespaceKeyedMetaWrites{},
	}
}
