/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package replacer holds the longest-match name replacement that logger names, metric
// namespaces and tracer namespaces share, and a registry of such replacements.
package replacer

import (
	"maps"
	"slices"
	"strings"
	"sync"
)

// Replace returns s with every occurrence of a key of replacements replaced by its
// value. It scans s once from left to right and does not scan a replaced part again;
// where several keys match at the same position, the longest one wins. The result does
// not depend on the iteration order of replacements.
func Replace(s string, replacements map[string]string) string {
	keys := slices.SortedFunc(maps.Keys(replacements), func(a, b string) int { return len(b) - len(a) })
	oldnew := make([]string, 0, 2*len(keys))
	for _, k := range keys {
		oldnew = append(oldnew, k, replacements[k])
	}
	return strings.NewReplacer(oldnew...).Replace(s)
}

// Registry is a set of replacements that is safe for concurrent use. Its zero value is
// not usable; create one with [New].
type Registry struct {
	mu sync.RWMutex
	m  map[string]string
}

// New returns a Registry that starts with a copy of initial, which may be nil.
func New(initial map[string]string) *Registry {
	m := maps.Clone(initial)
	if m == nil {
		m = map[string]string{}
	}
	return &Registry{m: m}
}

// Register adds the replacement of s with replaceWith. It panics with "replacer already
// exists" if s is already registered; the first registration stands.
func (r *Registry) Register(s, replaceWith string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.m[s]; ok {
		panic("replacer already exists")
	}
	r.m[s] = replaceWith
}

// Snapshot returns a copy of the registered replacements; the caller may change it
// without affecting r.
func (r *Registry) Snapshot() map[string]string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return maps.Clone(r.m)
}

// Replace is [Replace] with the replacements registered in r.
func (r *Registry) Replace(s string) string {
	return Replace(s, r.Snapshot())
}
