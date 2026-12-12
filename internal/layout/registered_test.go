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
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const registeredFile = "testdata/registered-services.txt"

const registeredHeader = `# The services the platform SDKs add to the service registry with
# sdk.Register[T], as "<package> <type>", the type as the call writes it.
# Views look these up through their context, so the list is part of the API:
# dropping a line breaks every view that gets that service.
# Regenerate with: go test ./internal/layout -update
`

// registerPkg is the module-relative path of the package that defines Register.
const registerPkg = "platform/view/sdk"

// registeredServices returns one "<package> <type>" line per sdk.Register[T] call in
// the non-test files under platform/, sorted and without duplicates. It finds calls written
// as <name>.Register[T], where name is the file's name for the package, and the calls
// written as Register[T] inside that package; a dot import or a generic wrapper that passes
// its own type parameter is not found.
func registeredServices(t *testing.T) []string {
	t.Helper()
	var lines []string
	for _, r := range registrations(t) {
		lines = append(lines, r.line)
	}
	slices.Sort(lines)
	return slices.Compact(lines)
}

// registration is one sdk.Register[T] call: its "<package> <type>" line and the import path
// of the package that declares T.
type registration struct{ line, typePkg string }

// registrations returns the sdk.Register[T] calls registeredServices describes.
func registrations(t *testing.T) []registration {
	t.Helper()
	root, modPath := moduleRoot(t)
	def, err := parser.ParseFile(token.NewFileSet(), filepath.Join(root, registerPkg, "dighelpers.go"), nil, parser.PackageClauseOnly)
	require.NoError(t, err)
	var regs []registration
	walkGoFiles(t, root, filepath.Join(root, "platform"), 0, func(rel, _ string, f *ast.File, test bool, _ *token.FileSet) error {
		inDef := rel == registerPkg
		name := importName(f, modPath+"/"+registerPkg, def.Name.Name)
		if test || (name == "" && !inDef) {
			return nil
		}
		ast.Inspect(f, func(n ast.Node) bool {
			idx, ok := n.(*ast.IndexExpr)
			if !ok {
				return true
			}
			switch x := idx.X.(type) {
			case *ast.SelectorExpr:
				if pkg, ok := x.X.(*ast.Ident); ok && x.Sel.Name == "Register" && pkg.Name == name {
					regs = append(regs, registration{rel + " " + types.ExprString(idx.Index), typePkg(f, modPath+"/"+rel, idx.Index)})
				}
			case *ast.Ident:
				if inDef && x.Name == "Register" {
					regs = append(regs, registration{rel + " " + types.ExprString(idx.Index), typePkg(f, modPath+"/"+rel, idx.Index)})
				}
			}
			return true
		})
		return nil
	})
	return regs
}

// typePkg returns the import path of the package that declares the type expression e in
// the file f of the package at pkgPath, matching a qualifier to the file's import name or
// the last element of the import path.
func typePkg(f *ast.File, pkgPath string, e ast.Expr) string {
	if star, ok := e.(*ast.StarExpr); ok {
		e = star.X
	}
	sel, ok := e.(*ast.SelectorExpr)
	if !ok {
		return pkgPath
	}
	q, _ := sel.X.(*ast.Ident)
	for _, imp := range f.Imports {
		p, _ := strconv.Unquote(imp.Path.Value)
		if (imp.Name != nil && q != nil && imp.Name.Name == q.Name) || (imp.Name == nil && q != nil && path.Base(p) == q.Name) {
			return p
		}
	}
	return ""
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

// Views look up registered services by type, so a registered type a view cannot name is
// not part of the API: every registered type is exported and declared in a public package.
func TestRegisteredServicesArePublic(t *testing.T) {
	t.Parallel()
	for _, r := range registrations(t) {
		typ := r.line[strings.LastIndex(r.line, " ")+1:]
		name := strings.TrimPrefix(typ[strings.LastIndex(typ, ".")+1:], "*")
		require.NotEmpty(t, r.typePkg, "%s: cannot resolve the package of the type", r.line)
		require.False(t, internal(r.typePkg), "%s: the type is declared in an internal package", r.line)
		require.True(t, ast.IsExported(name), "%s: the type is not exported", r.line)
	}
}
