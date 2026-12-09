/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package main

import (
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestModulesRequireLatestRelease checks that every go.mod of the repository requires each FSC
// module at the latest release with data in the tree, a release candidate included, as make
// release-prepare sets it: a released module then names a version of FSC that resolves without
// its replace lines.
func TestModulesRequireLatestRelease(t *testing.T) {
	t.Parallel()
	root := filepath.Join("..", "..")
	data, err := filepath.Glob(filepath.Join(root, filepath.FromSlash(releasesDir), "v*.json"))
	require.NoError(t, err)
	var latest semver
	for _, f := range data {
		if v, ok := parseRelease(strings.TrimSuffix(filepath.Base(f), ".json")); ok && v.compare(latest) > 0 {
			latest = v
		}
	}
	require.NotZero(t, latest, "no release data in %s", releasesDir)

	const fsc = "github.com/hyperledger-labs/fabric-smart-client"
	files, err := git(root, "ls-files", "go.mod", "*/go.mod")
	require.NoError(t, err)
	for f := range strings.FieldsSeq(files) {
		out, err := exec.Command("go", "mod", "edit", "-json", filepath.Join(root, f)).Output()
		require.NoError(t, err, f)
		var mod struct {
			Require []struct{ Path, Version string }
		}
		require.NoError(t, json.Unmarshal(out, &mod), f)
		for _, r := range mod.Require {
			if r.Path == fsc || strings.HasPrefix(r.Path, fsc+"/") {
				require.Equal(t, latest.String(), r.Version,
					"%s requires %s; run ./scripts/release.sh requires %s", f, r.Path, latest)
			}
		}
	}
}
