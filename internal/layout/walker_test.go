/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package layout

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// leaksOf type-checks src as a public package that may import an internal package x
// declaring type X, and returns the names of its exported identifiers that leak X.
func leaksOf(t *testing.T, src string) []string {
	t.Helper()
	const modPath = "example.com/m"
	fset := token.NewFileSet()
	xf, err := parser.ParseFile(fset, "x.go", "package x\ntype X struct{}\n", 0)
	require.NoError(t, err)
	x, err := (&types.Config{}).Check(modPath+"/internal/x", fset, []*ast.File{xf}, nil)
	require.NoError(t, err)
	pf, err := parser.ParseFile(fset, "p.go", src, 0)
	require.NoError(t, err)
	imp := importerFunc(func(path string) (*types.Package, error) {
		if path == x.Path() {
			return x, nil
		}
		return importer.Default().Import(path)
	})
	pkg, err := (&types.Config{Importer: imp}).Check(modPath+"/platform/p", fset, []*ast.File{pf}, nil)
	require.NoError(t, err)
	var names []string
	for _, l := range apiLeaks(pkg, modPath) {
		name, _, _ := strings.Cut(strings.TrimPrefix(l, "platform/p."), ":")
		names = append(names, name)
	}
	return names
}

type importerFunc func(path string) (*types.Package, error)

func (f importerFunc) Import(path string) (*types.Package, error) { return f(path) }

func TestWalkerFindsLeaks(t *testing.T) {
	t.Parallel()
	got := leaksOf(t, `package p
import "example.com/m/internal/x"
func F() x.X { return x.X{} }
type G[T interface{ *x.X }] struct{}
type hidden struct{ Promoted x.X }
type P struct{ hidden }
type M struct{}
func (M) Get() *x.X { return nil }
type A = x.X
type OK struct{ private x.X }
func (OK) get() x.X { return x.X{} }
type impl struct{}
func (impl) Get() x.X { return x.X{} }
func R() impl { return impl{} }
type E struct{ impl }
func C[T interface{ *x.X }]() {}
`)
	require.ElementsMatch(t, []string{"A", "C", "E", "F", "G", "M", "P", "R"}, got)
}
