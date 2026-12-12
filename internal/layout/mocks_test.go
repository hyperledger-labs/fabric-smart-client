/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package layout

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestNoPublicMocks checks that no package of the root module or of a released module is a
// public mock or fake: generated mocks and hand-written fakes are not API, so they live
// under an internal/ directory (docs/dev/mocks.md).
func TestNoPublicMocks(t *testing.T) {
	t.Parallel()
	root, _ := moduleRoot(t)
	var public []string
	for _, m := range append([]string{"."}, releasedModules...) {
		walkGoFiles(t, root, filepath.Join(root, m), parser.PackageClauseOnly, func(rel, _ string, _ *ast.File, _ bool, _ *token.FileSet) error {
			switch path.Base(rel) {
			case "mock", "mocks", "fake", "fakes":
				if !internal(rel) && !slices.Contains(public, rel) {
					public = append(public, rel)
				}
			}
			return nil
		})
	}
	require.Empty(t, public, "move these mocks and fakes under an internal/ directory")
}
