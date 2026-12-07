/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package layout

import (
	"go/importer"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestPublicAPIExposesNoInternalType fails when an exported identifier of a public package
// names a type of an internal package: users of the public package could not name that type.
func TestPublicAPIExposesNoInternalType(t *testing.T) {
	t.Parallel()
	dir, modPath := moduleRoot(t)
	cmd := exec.CommandContext(t.Context(), "go", "list", "-export", "-deps", "-f", "{{.ImportPath}} {{.Export}}", "./...")
	cmd.Dir = dir
	out, err := cmd.Output()
	require.NoError(t, err)
	exports := map[string]string{}
	for l := range strings.Lines(string(out)) {
		if p, f, ok := strings.Cut(strings.TrimSpace(l), " "); ok {
			exports[p] = f
		}
	}
	imp := importer.ForCompiler(token.NewFileSet(), "gc", func(path string) (io.ReadCloser, error) {
		return os.Open(exports[path])
	})

	var leaks []string
	for _, p := range readLines(t, publicFile) {
		if exports[modPath+"/"+p] == "" {
			continue // only test files, so no API
		}
		pkg, err := imp.Import(modPath + "/" + p)
		require.NoError(t, err, p)
		leaks = append(leaks, apiLeaks(pkg, modPath)...)
	}
	slices.Sort(leaks)
	require.Empty(t, slices.Compact(leaks), "public API names internal types")
}

// apiLeaks returns, as "package.Name: internal type", every exported identifier of pkg
// whose API names a type of an internal package of the module at modPath.
func apiLeaks(pkg *types.Package, modPath string) []string {
	var leaks []string
	rel := strings.TrimPrefix(pkg.Path(), modPath+"/")
	for _, name := range pkg.Scope().Names() {
		obj := pkg.Scope().Lookup(name)
		if !obj.Exported() {
			continue
		}
		w := &walker{pkg: pkg, modPath: modPath, seen: map[types.Type]bool{}}
		w.visitObject(obj)
		for _, l := range w.leaks {
			leaks = append(leaks, rel+"."+name+": "+l)
		}
	}
	return leaks
}

// walker collects the internal types that an exported object's API names.
type walker struct {
	pkg     *types.Package
	modPath string
	seen    map[types.Type]bool
	leaks   []string
}

// visitObject visits the type of an exported object.
func (w *walker) visitObject(obj types.Object) {
	w.visit(obj.Type())
}

func (w *walker) visit(t types.Type) {
	if t == nil || w.seen[t] {
		return
	}
	w.seen[t] = true
	switch t := t.(type) {
	case *types.Alias:
		w.visit(types.Unalias(t))
	case *types.Named:
		if p := t.Obj().Pkg(); p != nil {
			if rel, ok := strings.CutPrefix(p.Path(), w.modPath+"/"); ok && internal(rel) {
				w.leaks = append(w.leaks, p.Path()+"."+t.Obj().Name())
				return
			}
		}
		for a := range t.TypeArgs().Types() {
			w.visit(a)
		}
		// A type of another public package is checked with that package.
		if t.Obj().Pkg() == w.pkg {
			for tp := range t.TypeParams().TypeParams() {
				w.visit(tp.Constraint())
			}
			w.visit(t.Underlying())
			// Exported methods, including those promoted from embedded fields, are API even
			// when t itself is unexported and only reached through an exported identifier.
			ms := types.NewMethodSet(types.NewPointer(t))
			for sel := range ms.Methods() {
				if sel.Obj().Exported() {
					w.visit(sel.Type())
				}
			}
		}
	case *types.Pointer:
		w.visit(t.Elem())
	case *types.Slice:
		w.visit(t.Elem())
	case *types.Array:
		w.visit(t.Elem())
	case *types.Chan:
		w.visit(t.Elem())
	case *types.Map:
		w.visit(t.Key())
		w.visit(t.Elem())
	case *types.Signature:
		for tp := range t.TypeParams().TypeParams() {
			w.visit(tp.Constraint())
		}
		for v := range t.Params().Variables() {
			w.visit(v.Type())
		}
		for v := range t.Results().Variables() {
			w.visit(v.Type())
		}
	case *types.Struct:
		for f := range t.Fields() {
			// An unexported embedded struct promotes its exported fields.
			if f.Exported() || f.Embedded() {
				w.visit(f.Type())
			}
		}
	case *types.Interface:
		for m := range t.ExplicitMethods() {
			if m.Exported() {
				w.visit(m.Type())
			}
		}
		for e := range t.EmbeddedTypes() {
			w.visit(e)
		}
	case *types.TypeParam:
		w.visit(t.Constraint())
	case *types.Union:
		for term := range t.Terms() {
			w.visit(term.Type())
		}
	}
}
