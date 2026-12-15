/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package replacer_test

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/replacer"
)

func TestReplace(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		s            string
		replacements map[string]string
		expected     string
	}{
		{name: "no replacements", s: "a.b.c", expected: "a.b.c"},
		{name: "a key that does not match", s: "a.b.c", replacements: map[string]string{"x": "y"}, expected: "a.b.c"},
		{name: "every occurrence", s: "a.b.a", replacements: map[string]string{"a": "x"}, expected: "x.b.x"},
		{
			name:         "the longest of overlapping keys wins",
			s:            "a.b.c.d",
			replacements: map[string]string{"a.b": "short", "a.b.c": "long"},
			expected:     "long.d",
		},
		{
			name:         "a match that starts earlier wins over a longer one that starts later",
			s:            "x.a.b.c",
			replacements: map[string]string{"x.a": "S", "a.b.c": "L"},
			expected:     "S.b.c",
		},
		{
			name:         "a replaced part is not scanned again",
			s:            "a.b",
			replacements: map[string]string{"a": "b", "b": "c"},
			expected:     "b.c",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// A map ranges in a different order on each call, so repeat to catch a
			// result that depends on it.
			for range 100 {
				assert.Equal(t, tc.expected, replacer.Replace(tc.s, tc.replacements))
			}
		})
	}
}

func TestRegistry(t *testing.T) {
	t.Parallel()

	initial := map[string]string{"a": "x"}
	r := replacer.New(initial)
	initial["b"] = "leak"
	assert.Equal(t, "xb", replacer.Replace("ab", r.Snapshot()), "New copies initial")

	r.Register("ab", "y")
	assert.Equal(t, "y", replacer.Replace("ab", r.Snapshot()))
	assert.PanicsWithValue(t, "replacer already exists", func() { r.Register("ab", "z") })
	assert.Equal(t, "y", replacer.Replace("ab", r.Snapshot()), "the first registration stands")

	s := r.Snapshot()
	s["q"] = "leak"
	assert.NotContains(t, r.Snapshot(), "q", "Snapshot returns a copy")
}

func TestRegistryConcurrent(t *testing.T) {
	t.Parallel()

	r := replacer.New(nil)
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() { r.Register(string(rune('a'+i)), "_") })
		wg.Go(func() { _ = r.Snapshot() })
	}
	wg.Wait()
	assert.Equal(t, "____________________", replacer.Replace("abcdefghijklmnopqrst", r.Snapshot()))
}
