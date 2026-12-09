/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// stepsDirs hold the golden steps files, <dialect>-<store>.steps, of every FSC store.
var stepsDirs = []string{
	"internal/view/services/storage/driver/sql/testdata/steps",
	"internal/fabric/services/db/driver/sql/testdata/steps",
}

// TestReportsEveryGoldenStore runs refnode's main as `refnode version --json` and checks that
// it reports the store of every golden steps file: the release data comes from that report.
func TestReportsEveryGoldenStore(t *testing.T) { //nolint:paralleltest // swaps os.Args and os.Stdout
	out, err := os.Create(filepath.Join(t.TempDir(), "report.json"))
	require.NoError(t, err)
	args, stdout := os.Args, os.Stdout
	t.Cleanup(func() { os.Args, os.Stdout = args, stdout })
	os.Args, os.Stdout = []string{"refnode", "version", "--json"}, out

	main()
	os.Stdout = stdout
	require.NoError(t, out.Close())

	raw, err := os.ReadFile(out.Name())
	require.NoError(t, err)
	var r struct {
		Stores []struct {
			Type    string `json:"type"`
			Dialect string `json:"dialect"`
		} `json:"stores"`
	}
	require.NoError(t, json.Unmarshal(raw, &r))
	reported := map[string]bool{}
	for _, s := range r.Stores {
		reported[s.Dialect+"-"+s.Type] = true
	}
	for _, d := range stepsDirs {
		files, err := filepath.Glob(filepath.Join("..", "..", "..", filepath.FromSlash(d), "*.steps"))
		require.NoError(t, err)
		require.NotEmpty(t, files, d)
		for _, f := range files {
			name := strings.TrimSuffix(filepath.Base(f), ".steps")
			require.True(t, reported[name], "refnode does not report the store of %s", f)
		}
	}
}
