/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package rwset

import (
	"bytes"
	"maps"
	"slices"
	"sort"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

// ReadWriteSet is the reads, writes and metadata writes of a transaction, per namespace.
type ReadWriteSet struct {
	ReadSet
	WriteSet
	MetaWriteSet
}

// KeyedMetaWrites maps each key of a namespace to the metadata written for it.
type KeyedMetaWrites map[string]vstore.Metadata

// Equals returns nil if w and o hold the same keys and metadata, and otherwise an
// error naming the first key that differs.
func (w KeyedMetaWrites) Equals(o KeyedMetaWrites) error {
	return entriesEqual(w, o, func(a, b vstore.Metadata) error { return entriesEqual(a, b, valuesEqual) })
}

// NamespaceKeyedMetaWrites maps each namespace to its [KeyedMetaWrites].
type NamespaceKeyedMetaWrites map[vstore.Namespace]KeyedMetaWrites

// Equals returns nil if w and o hold the same metadata writes in the namespaces nss,
// or in all namespaces if nss is empty, and otherwise an error naming the first difference.
func (w NamespaceKeyedMetaWrites) Equals(o NamespaceKeyedMetaWrites, nss ...string) error {
	return entriesEqual(w, o, KeyedMetaWrites.Equals, nss...)
}

// MetaWriteSet is the metadata writes of a transaction.
type MetaWriteSet struct {
	MetaWrites NamespaceKeyedMetaWrites
}

// Add sets a copy of meta as the metadata written for key in ns, replacing any
// earlier one. It fails if ns is not a valid namespace.
func (w *MetaWriteSet) Add(ns, key string, meta map[string][]byte) error {
	if err := vstore.ValidateNs(ns); err != nil {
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

// Get returns the metadata written for key in ns, or nil if there is none.
func (w *MetaWriteSet) Get(ns, key string) map[string][]byte {
	return w.MetaWrites[ns][key]
}

// In reports whether metadata is written for key in ns.
func (w *MetaWriteSet) In(ns, key string) bool {
	_, in := w.MetaWrites[ns][key]
	return in
}

// Clear removes the metadata writes of ns.
func (w *MetaWriteSet) Clear(ns string) {
	w.MetaWrites[ns] = KeyedMetaWrites{}
}

// NamespaceWrites maps each key of a namespace to the value written for it.
type NamespaceWrites map[vstore.PKey]vstore.RawValue

// Keys returns the written keys in no particular order.
func (w NamespaceWrites) Keys() []string {
	return slices.AppendSeq(make([]string, 0, len(w)), maps.Keys(w))
}

// Equals returns nil if w and o hold the same keys and values, and otherwise an
// error naming the first key that differs.
func (w NamespaceWrites) Equals(o NamespaceWrites) error {
	return entriesEqual(w, o, valuesEqual)
}

// Writes maps each namespace to its [NamespaceWrites].
type Writes map[vstore.Namespace]NamespaceWrites

// Equals returns nil if w and o hold the same writes in the namespaces nss, or in
// all namespaces if nss is empty, and otherwise an error naming the first difference.
func (w Writes) Equals(o Writes, nss ...string) error {
	return entriesEqual(w, o, NamespaceWrites.Equals, nss...)
}

// WriteSet is the writes of a transaction, with the order in which each namespace's
// keys were first written.
type WriteSet struct {
	Writes        Writes
	OrderedWrites map[string][]string
}

// Add sets a copy of value as the value written for key in ns, replacing any earlier
// one. It fails if ns is not a valid namespace.
func (w *WriteSet) Add(ns, key string, value []byte) error {
	if err := vstore.ValidateNs(ns); err != nil {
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

// Get returns the value written for key in ns, or nil if there is none or the write
// deletes key; [WriteSet.In] tells the two apart.
func (w *WriteSet) Get(ns, key string) []byte {
	return w.Writes[ns][key]
}

// GetAt returns the i-th key written in ns, in the order of first write, and false if
// i is out of range.
func (w *WriteSet) GetAt(ns string, i int) (key string, in bool) {
	slice := w.OrderedWrites[ns]
	if i < 0 || i > len(slice)-1 {
		return "", false
	}

	return slice[i], true
}

// In reports whether key is written in ns.
func (w *WriteSet) In(ns, key string) bool {
	_, in := w.Writes[ns][key]
	return in
}

// Clear removes the writes of ns.
func (w *WriteSet) Clear(ns string) {
	w.Writes[ns] = map[string][]byte{}
	w.OrderedWrites[ns] = []string{}
}

// NamespaceReads maps each key read in a namespace to the version read.
type NamespaceReads map[string]driver.RawVersion

// Equals returns nil if r and o hold the same keys and versions, and otherwise an
// error naming the first key that differs.
func (r NamespaceReads) Equals(o NamespaceReads) error {
	return entriesEqual(r, o, valuesEqual)
}

// Reads maps each namespace to its [NamespaceReads].
type Reads map[vstore.Namespace]NamespaceReads

// Equals returns nil if r and o hold the same reads in the namespaces nss, or in all
// namespaces if nss is empty, and otherwise an error naming the first difference.
func (r Reads) Equals(o Reads, nss ...vstore.Namespace) error {
	return entriesEqual(r, o, NamespaceReads.Equals, nss...)
}

// ReadSet is the reads of a transaction, with the order in which each namespace's keys
// were first read.
type ReadSet struct {
	Reads        Reads
	OrderedReads map[string][]string
}

// Add records that key was read in ns at version, replacing any earlier version.
func (r *ReadSet) Add(ns vstore.Namespace, key string, version driver.RawVersion) {
	nsMap, in := r.Reads[ns]
	if !in {
		nsMap = make(map[vstore.Namespace]driver.RawVersion)

		r.Reads[ns] = nsMap
		r.OrderedReads[ns] = make([]string, 0, 8)
	}

	_, exists := nsMap[key]
	nsMap[key] = version
	if !exists {
		r.OrderedReads[ns] = append(r.OrderedReads[ns], key)
	}
}

// Get returns the version read for key in ns, and false if key was not read.
func (r *ReadSet) Get(ns vstore.Namespace, key string) (driver.RawVersion, bool) {
	entry, in := r.Reads[ns][key]
	return entry, in
}

// GetAt returns the i-th key read in ns, in the order of first read, and false if i is
// out of range.
func (r *ReadSet) GetAt(ns vstore.Namespace, i int) (string, bool) {
	slice := r.OrderedReads[ns]
	if i < 0 || i > len(slice)-1 {
		return "", false
	}

	return slice[i], true
}

// Clear removes the reads of ns.
func (r *ReadSet) Clear(ns vstore.Namespace) {
	r.Reads[ns] = map[string]driver.RawVersion{}
	r.OrderedReads[ns] = []string{}
}

// entriesEqual returns an error describing the first difference between r and
// o, restricted to the keys in nss when given: a key held by one map only, or a
// key whose values compare differently, with the compare error wrapped in the
// key. The error names keys, never values.
func entriesEqual[T any](r, o map[string]T, compare func(T, T) error, nss ...vstore.Namespace) error {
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

func getKeys[V any](m map[vstore.Namespace]V, nss ...vstore.Namespace) []string {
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
