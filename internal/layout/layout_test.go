/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package layout checks the shape of the root module: which of its packages are public, and
// which layer may import which. docs/dev/architecture.md describes both rules.
package layout

import (
	"bufio"
	"bytes"
	"flag"
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
)

var update = flag.Bool("update", false, "rewrite testdata/public.txt and testdata/registered-services.txt, and drop the lines of testdata/layering-exceptions.txt and testdata/test-imports-exceptions.txt that no longer hold")

const (
	publicFile     = "testdata/public.txt"
	exceptionsFile = "testdata/layering-exceptions.txt"
)

const publicHeader = `# The public packages of the root module: every package outside an internal/
# directory, except main packages and test helpers (a last path element mock,
# mocks, fake, fakes, testing, testpb or testdata, or the parent's name followed
# by "test", as in sdk/sdktest). A package on this list is part of the
# module's API. Regenerate with: go test ./internal/layout -update
`

const exceptionsHeader = `# Imports that break the layering pkg <- view <- fabric <- chaguar <- node,
# as "importer -> imported" module-relative package paths, test imports included.
# This list may only shrink: go test ./internal/layout -update drops the lines
# that no longer hold and never adds one.
`

// Layers, lowest first. A package may import packages of its own layer and of the layers
// below it.
const (
	layerPkg = iota
	layerView
	layerFabric
	layerChaguar
	layerNode
)

var layerNames = []string{"pkg", "view", "fabric", "chaguar", "node"}

// platformLayers maps the directory under platform/, or under internal/, to its layer.
var platformLayers = map[string]int{
	"view":    layerView,
	"fabric":  layerFabric,
	"chaguar": layerChaguar,
}

// topLayers maps the top-level directories outside platform/ and internal/ to their layer.
var topLayers = map[string]int{
	"pkg":     layerPkg,
	"node":    layerNode,
	"scripts": layerNode,
}

// layer returns the layer of the package at the module-relative path rel. A package under
// internal/view, internal/fabric or internal/chaguar has the layer of its platform
// (internal/fabric/x is in the fabric layer), internal/node and internal/layout are in the
// node layer, and any other package under internal/ is in the pkg layer.
func layer(rel string) (int, error) {
	elems := strings.Split(rel, "/")
	switch elems[0] {
	case "internal":
		if len(elems) > 1 {
			if l, ok := platformLayers[elems[1]]; ok {
				return l, nil
			}
			// internal/layout checks every layer, so it sits above them all.
			if elems[1] == "node" || elems[1] == "layout" {
				return layerNode, nil
			}
		}
		return layerPkg, nil
	case "platform":
		if len(elems) > 1 {
			if l, ok := platformLayers[elems[1]]; ok {
				return l, nil
			}
		}
	default:
		if l, ok := topLayers[elems[0]]; ok {
			return l, nil
		}
	}
	return 0, errors.Errorf("package [%s] is in no layer: give its directory one in internal/layout", rel)
}

// pkgInfo is what the test needs from a package directory.
type pkgInfo struct {
	// name is the package name of the non-test files, empty for a directory of test files only.
	name string
	// imports holds the module-relative paths of the root-module packages the package imports,
	// test imports included.
	imports map[string]struct{}
}

// moduleRoot returns the directory and the path of the module this test belongs to.
func moduleRoot(t *testing.T) (dir, modPath string) {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("..", ".."))
	require.NoError(t, err)
	raw, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	require.NoError(t, err)
	for line := range strings.SplitSeq(string(raw), "\n") {
		if mod, ok := strings.CutPrefix(strings.TrimSpace(line), "module "); ok {
			return dir, strings.TrimSpace(mod)
		}
	}
	require.FailNow(t, "no module line in go.mod", dir)
	return "", ""
}

// scan reads every package of the module at root, whatever its build constraints, so the
// result is the same on every platform.
func scan(t *testing.T) map[string]*pkgInfo {
	t.Helper()
	root, modPath := moduleRoot(t)
	pkgs := map[string]*pkgInfo{}
	walkGoFiles(t, root, root, parser.ImportsOnly, func(rel, _ string, f *ast.File, test bool, _ *token.FileSet) error {
		info := pkgs[rel]
		if info == nil {
			info = &pkgInfo{imports: map[string]struct{}{}}
			pkgs[rel] = info
		}
		if !test {
			info.name = f.Name.Name
		}
		for _, imp := range f.Imports {
			ip, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				return err
			}
			if ip == modPath {
				info.imports["."] = struct{}{}
			} else if dep, ok := strings.CutPrefix(ip, modPath+"/"); ok {
				info.imports[dep] = struct{}{}
			}
		}
		return nil
	})
	require.NotEmpty(t, pkgs)
	return pkgs
}

// walkGoFiles parses with mode every Go file of the module at root below dir and calls fn
// with the module-relative directory of the file, its name, the file, whether it is a test
// file, and the FileSet the file was parsed with (shared across the walk, so a caller can
// turn any node's Pos into a file:line with fset.Position). Nested modules, testdata and
// directories the go command ignores are skipped, as are files marked //go:build ignore.
func walkGoFiles(t *testing.T, root, dir string, mode parser.Mode, fn func(rel, name string, f *ast.File, test bool, fset *token.FileSet) error) {
	t.Helper()
	fset := token.NewFileSet()
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if p == dir {
				return nil
			}
			if name == "testdata" || name == "vendor" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
				return filepath.SkipDir
			}
			if _, err := os.Stat(filepath.Join(p, "go.mod")); err == nil {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
			return nil
		}
		f, err := parser.ParseFile(fset, p, nil, mode|parser.ParseComments)
		if err != nil {
			return err
		}
		if ignored(f.Comments) {
			return nil
		}
		relDir, err := filepath.Rel(root, filepath.Dir(p))
		if err != nil {
			return err
		}
		return fn(filepath.ToSlash(relDir), name, f, strings.HasSuffix(name, "_test.go"), fset)
	})
	require.NoError(t, err)
}

// ignored tells whether a file's build constraint is //go:build ignore, the marker of a file
// that is never part of its package.
func ignored(groups []*ast.CommentGroup) bool {
	for _, g := range groups {
		for _, c := range g.List {
			if !constraint.IsGoBuild(c.Text) {
				continue
			}
			expr, err := constraint.Parse(c.Text)
			if err != nil {
				return false
			}
			tag, ok := expr.(*constraint.TagExpr)
			return ok && tag.Tag == "ignore"
		}
	}
	return false
}

// internal tells whether the package at rel is importable only from inside the module.
func internal(rel string) bool {
	return slices.Contains(strings.Split(rel, "/"), "internal")
}

// testHelper tells whether the package at rel is a mock, a fake or a test helper, which are
// importable but outside the compatibility promise: its last path element is mock, mocks,
// fake, fakes, testing, testpb or testdata, or the parent's name followed by "test".
func testHelper(rel string) bool {
	switch base := path.Base(rel); base {
	case "mock", "mocks", "fake", "fakes", "testing", "testpb", "testdata":
		return true
	default:
		return base == path.Base(path.Dir(rel))+"test"
	}
}

// readLines returns the lines of a testdata file, without blank lines and comments.
func readLines(t *testing.T, file string) []string {
	t.Helper()
	f, err := os.Open(file)
	require.NoError(t, err)
	defer func() { require.NoError(t, f.Close()) }()
	var lines []string
	s := bufio.NewScanner(f)
	for s.Scan() {
		line := strings.TrimSpace(s.Text())
		if line != "" && !strings.HasPrefix(line, "#") {
			lines = append(lines, line)
		}
	}
	require.NoError(t, s.Err())
	require.True(t, slices.IsSorted(lines), "%s is not sorted: run go test ./internal/layout -update", file)
	require.Len(t, slices.Compact(slices.Clone(lines)), len(lines), "%s has duplicate lines", file)
	return lines
}

func writeLines(t *testing.T, file, header string, lines []string) {
	t.Helper()
	var b bytes.Buffer
	b.WriteString(header)
	for _, l := range lines {
		b.WriteString(l)
		b.WriteByte('\n')
	}
	require.NoError(t, os.WriteFile(file, b.Bytes(), 0o644))
}

// diff returns the lines of got missing from want, and the lines of want missing from got.
func diff(want, got []string) (added, removed []string) {
	for _, l := range got {
		if _, found := slices.BinarySearch(want, l); !found {
			added = append(added, l)
		}
	}
	for _, l := range want {
		if _, found := slices.BinarySearch(got, l); !found {
			removed = append(removed, l)
		}
	}
	return added, removed
}

// The public packages of the root module are the ones in testdata/public.txt. A change to the
// list is a change to the module's API, so it shows in review.
//
//nolint:paralleltest // with -update, writes testdata/public.txt
func TestPublicPackages(t *testing.T) {
	var got []string
	for rel, info := range scan(t) {
		if info.name != "" && info.name != "main" && !internal(rel) && !testHelper(rel) {
			got = append(got, rel)
		}
	}
	slices.Sort(got)

	if *update {
		writeLines(t, publicFile, publicHeader, got)
		return
	}
	added, removed := diff(readLines(t, publicFile), got)
	require.Empty(t, added, "new public packages: move them under internal/, or add them with go test ./internal/layout -update")
	require.Empty(t, removed, "public packages removed: confirm with go test ./internal/layout -update")
}

// No package imports a package of a higher layer, except the imports listed in
// testdata/layering-exceptions.txt. The list may only shrink.
//
//nolint:paralleltest // with -update, writes testdata/layering-exceptions.txt
func TestLayering(t *testing.T) {
	pkgs := scan(t)
	var got []string
	for _, rel := range slices.Sorted(maps.Keys(pkgs)) {
		from, err := layer(rel)
		require.NoError(t, err)
		for dep := range pkgs[rel].imports {
			to, err := layer(dep)
			require.NoError(t, err)
			if to > from {
				got = append(got, rel+" -> "+dep)
			}
		}
	}
	slices.Sort(got)

	want := readLines(t, exceptionsFile)
	added, stale := diff(want, got)
	if len(added) > 0 {
		var msg strings.Builder
		for _, l := range added {
			from, to := splitEdge(l)
			fromLayer, _ := layer(from)
			toLayer, _ := layer(to)
			fmt.Fprintf(&msg, "\n  %s (%s imports %s)", l, layerNames[fromLayer], layerNames[toLayer])
		}
		require.Fail(t, "imports against the layering pkg <- view <- fabric <- chaguar <- node; "+
			"move the code to the lower layer or invert the dependency:"+msg.String())
	}
	if len(stale) == 0 {
		return
	}
	if *update {
		writeLines(t, exceptionsFile, exceptionsHeader, got)
		return
	}
	require.Empty(t, stale, "layering exceptions that no longer hold: drop them with go test ./internal/layout -update")
}

func splitEdge(l string) (from, to string) {
	from, to, _ = strings.Cut(l, " -> ")
	return from, to
}

// TestPkgImportsNoInternal fails when a package under pkg/ imports a package under the
// module's internal/, test imports included: code under pkg/ is meant to be usable on its
// own, as in a module of its own (docs/dev/conventions.md).
func TestPkgImportsNoInternal(t *testing.T) {
	t.Parallel()
	var got []string
	for rel, info := range scan(t) {
		if rel != "pkg" && !strings.HasPrefix(rel, "pkg/") {
			continue
		}
		for dep := range info.imports {
			if dep == "internal" || strings.HasPrefix(dep, "internal/") {
				got = append(got, rel+" -> "+dep)
			}
		}
	}
	slices.Sort(got)
	require.Empty(t, got, "packages under pkg/ import internal/: move the imported code under pkg/")
}
