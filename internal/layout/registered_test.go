/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package layout

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

const registeredFile = "testdata/registered-services.txt"

const registeredHeader = `# The services the platform SDKs add to the service registry with
# digutils.Register[T], as "<package> <type>", the type as the call writes it.
# Views look these up through their context, so the list is part of the API:
# dropping a line breaks every view that gets that service.
# Regenerate with: go test ./internal/layout -update
`

// registerPkg is the module-relative path of the package that defines Register.
const registerPkg = "platform/common/utils/dig"

// registeredServices returns one "<package> <type>" line per digutils.Register[T] call in
// the non-test files under platform/, sorted and without duplicates. It finds calls written
// as <name>.Register[T], where name is the file's name for the package; a dot import, a call
// from inside that package, or a generic wrapper that passes its own type parameter is not
// found.
func registeredServices(t *testing.T) []string {
	t.Helper()
	root, modPath := moduleRoot(t)
	def, err := parser.ParseFile(token.NewFileSet(), filepath.Join(root, registerPkg, "dig.go"), nil, parser.PackageClauseOnly)
	require.NoError(t, err)
	var lines []string
	walkGoFiles(t, root, filepath.Join(root, "platform"), 0, func(rel string, f *ast.File, test bool) error {
		name := importName(f, modPath+"/"+registerPkg, def.Name.Name)
		if test || name == "" {
			return nil
		}
		ast.Inspect(f, func(n ast.Node) bool {
			idx, ok := n.(*ast.IndexExpr)
			if !ok {
				return true
			}
			sel, ok := idx.X.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "Register" {
				return true
			}
			if x, ok := sel.X.(*ast.Ident); ok && x.Name == name {
				lines = append(lines, rel+" "+types.ExprString(idx.Index))
			}
			return true
		})
		return nil
	})
	slices.Sort(lines)
	return slices.Compact(lines)
}

// importName returns the name under which f imports importPath, whose package is named
// pkgName, or "" if f does not import it.
func importName(f *ast.File, importPath, pkgName string) string {
	for _, imp := range f.Imports {
		if p, err := strconv.Unquote(imp.Path.Value); err != nil || p != importPath {
			continue
		}
		if imp.Name != nil {
			return imp.Name.Name
		}
		return pkgName
	}
	return ""
}

// The services the platform SDKs register are the ones in testdata/registered-services.txt.
// Views depend on them, so a change to the list shows in review.
//
//nolint:paralleltest // with -update, writes testdata/registered-services.txt
func TestRegisteredServices(t *testing.T) {
	got := registeredServices(t)
	require.NotEmpty(t, got)

	if *update {
		writeLines(t, registeredFile, registeredHeader, got)
		return
	}
	added, removed := diff(readLines(t, registeredFile), got)
	require.Empty(t, added, "new registered services: add them with go test ./internal/layout -update")
	require.Empty(t, removed, "registered services removed, which breaks the views that get them: confirm with go test ./internal/layout -update")
}
