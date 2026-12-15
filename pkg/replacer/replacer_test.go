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

	m := map[string]string{"a.b": "x", "a.b.c": "y", "c": "z"}
	assert.Equal(t, "y.d", replacer.Replace("a.b.c.d", m), "longest match wins")
	assert.Equal(t, "x.d.z", replacer.Replace("a.b.d.c", m), "every occurrence is replaced")
	assert.Equal(t, "q.r", replacer.Replace("q.r", m), "no match leaves the name")
	assert.Equal(t, "q.r", replacer.Replace("q.r", nil))
}

func TestRegistry(t *testing.T) {
	t.Parallel()

	initial := map[string]string{"a": "x"}
	r := replacer.New(initial)
	initial["b"] = "leak"
	assert.Equal(t, "xb", r.Replace("ab"), "New copies initial")

	r.Register("ab", "y")
	assert.Equal(t, "y", r.Replace("ab"))
	assert.PanicsWithValue(t, "replacer already exists", func() { r.Register("ab", "z") })
	assert.Equal(t, "y", r.Replace("ab"), "the first registration stands")

	s := r.Snapshot()
	s["q"] = "leak"
	assert.NotContains(t, r.Snapshot(), "q", "Snapshot returns a copy")

	assert.Equal(t, "y", replacer.New(nil).Replace("y"))
}

func TestRegistryConcurrent(t *testing.T) {
	t.Parallel()

	r := replacer.New(nil)
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() { r.Register(string(rune('a'+i)), "_") })
		wg.Go(func() { _ = r.Replace("abcdefghijklmnopqrst") })
	}
	wg.Wait()
	assert.Equal(t, "____________________", r.Replace("abcdefghijklmnopqrst"))
}
