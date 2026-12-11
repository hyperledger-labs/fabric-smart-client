/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package layout

import (
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const testImportsFile = "testdata/test-imports-exceptions.txt"

const testImportsHeader = `# Imports of test code (testing, testify, the Docker client, FSC test helpers) by the
# non-test files of a package that is not a test helper, as "package -> imported" paths,
# FSC packages module-relative. This list may only shrink: go test ./internal/layout -update
# drops the lines that no longer hold and never adds one.
`

// isTestCode tells whether the package at import path imp is meant only for tests: the
// standard testing package, testify, the Docker client the Postgres test helpers use, or an
// FSC test helper (see testHelper).
func isTestCode(modPath, imp string) bool {
	if rel, ok := strings.CutPrefix(imp, modPath+"/"); ok {
		return testHelper(rel)
	}
	return imp == "testing" || strings.HasPrefix(imp, "github.com/stretchr/testify") || strings.HasPrefix(imp, "github.com/moby/")
}

// TestProductionCodeImportsNoTestCode fails when a non-test file of a package that is not a
// test helper imports test code (isTestCode): that code then ships in every binary that links
// the package. Under internal/, a file named *test_utils.go holds test helpers by convention
// (docs/dev/testing.md) and is not checked. A public package has no such exemption, because
// what it exports is API: its test helpers belong in a test-helper package.
// testdata/test-imports-exceptions.txt lists the public cases left.
//
//nolint:paralleltest // with -update, writes testdata/test-imports-exceptions.txt
func TestProductionCodeImportsNoTestCode(t *testing.T) {
	root, modPath := moduleRoot(t)
	var got []string
	walkGoFiles(t, root, root, parser.ImportsOnly, func(rel, name string, f *ast.File, test bool, _ *token.FileSet) error {
		if test || testHelper(rel) || (internal(rel) && strings.HasSuffix(name, "test_utils.go")) {
			return nil
		}
		for _, imp := range f.Imports {
			ip, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				return err
			}
			if isTestCode(modPath, ip) {
				got = append(got, rel+" -> "+strings.TrimPrefix(ip, modPath+"/"))
			}
		}
		return nil
	})
	slices.Sort(got)
	got = slices.Compact(got)

	added, stale := diff(readLines(t, testImportsFile), got)
	require.Empty(t, added, "production code imports test code: move the import into a _test.go file or the code into a test-helper package (see testHelper)")
	if len(stale) == 0 {
		return
	}
	if *update {
		writeLines(t, testImportsFile, testImportsHeader, got)
		return
	}
	require.Empty(t, stale, "test-import exceptions that no longer hold: drop them with go test ./internal/layout -update")
}
