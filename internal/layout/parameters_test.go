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
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const parametersFile = "testdata/parameter-exceptions.txt"

const parametersHeader = `# The exported functions and methods of public packages whose parameters break the
# Parameters rule of docs/dev/conventions.md, as "<package>.<name>: <reason>". The list
# may only shrink: go test ./internal/layout -update drops the lines that no longer hold.
`

// allowedPairs are the adjacent same-type parameters the Parameters rule allows, as the
// lowercased names of the first and second parameter.
var allowedPairs = [][2][]string{
	{{"namespace", "ns"}, {"key"}},
	{{"network"}, {"channel"}},
	{{"channel"}, {"namespace", "ns"}},
	{{"chaincode"}, {"function", "fn"}},
	{{"message", "msg", "raw", "payload"}, {"signature", "sig", "sigma"}},
	{{"cert", "certpath", "identitycert"}, {"key", "sk", "skpath", "identitykey"}},
	{{"s"}, {"replacewith"}},
	{{"identity", "id", "longterm"}, {"ephemeral"}},
	{{"start"}, {"end"}},
	{{"blocknum"}, {"txnum"}},
	{{"identity", "id", "raw", "peer"}, {"info", "auditinfo", "bytes"}},
}

func allowedPair(a, b string) bool {
	a, b = strings.ToLower(a), strings.ToLower(b)
	return slices.ContainsFunc(allowedPairs, func(p [2][]string) bool {
		return slices.Contains(p[0], a) && slices.Contains(p[1], b)
	})
}

// sameType tells whether a value of each type can be passed for the other, so that the two
// parameters can be swapped.
func sameType(a, b types.Type) bool {
	return types.AssignableTo(a, b) && types.AssignableTo(b, a)
}

// parameterIssues returns, as "<name>: <reason>", what breaks the Parameters rule in sig of
// the function or method name.
func parameterIssues(name string, sig *types.Signature) []string {
	params := sig.Params()
	var issues []string
	short := name[strings.LastIndex(name, ".")+1:]
	for p := range params.Variables() {
		if b, ok := p.Type().(*types.Basic); ok && b.Kind() == types.Bool &&
			(params.Len() != 1 || !strings.HasPrefix(short, "Set")) {
			issues = append(issues, name+": bool "+p.Name())
		}
	}
	for i := 0; i < params.Len(); {
		j := i + 1
		for j < params.Len() && sameType(params.At(i).Type(), params.At(j).Type()) {
			j++
		}
		switch {
		case j-i >= 3:
			issues = append(issues, name+": "+strconv.Itoa(j-i)+" adjacent "+params.At(i).Type().String())
		case j-i == 2 && !allowedPair(params.At(i).Name(), params.At(i+1).Name()):
			issues = append(issues, name+": "+params.At(i).Name()+", "+params.At(i+1).Name())
		}
		i = j
	}
	return issues
}

// publicParameterIssues returns the parameter issues of the exported functions, and of the
// exported methods of exported types, of every public package of the root module and of the
// libp2p host module, which is released with it.
func publicParameterIssues(t *testing.T) []string {
	t.Helper()
	dir, modPath := moduleRoot(t)
	var issues []string
	for _, m := range []string{".", "platform/view/services/comm/host/libp2p"} {
		cmd := exec.CommandContext(t.Context(), "go", "list", "-export", "-deps", "-f", "{{.ImportPath}} {{.Export}} {{if .Module}}{{.Module.Path}}{{end}}", "./...")
		cmd.Dir = filepath.Join(dir, m)
		out, err := cmd.Output()
		require.NoError(t, err, m)
		exports := map[string]string{}
		var pkgs []string
		mod := modPath
		if m != "." {
			mod = modPath + "/" + m
		}
		for l := range strings.Lines(string(out)) {
			f := strings.Fields(l)
			if len(f) < 2 {
				continue
			}
			exports[f[0]] = f[1]
			if rel, ok := strings.CutPrefix(f[0], modPath+"/"); ok && len(f) == 3 && f[2] == mod && !internal(rel) && !testHelper(rel) {
				pkgs = append(pkgs, rel)
			}
		}
		imp := importer.ForCompiler(token.NewFileSet(), "gc", func(path string) (io.ReadCloser, error) {
			return os.Open(exports[path])
		})
		for _, p := range pkgs {
			pkg, err := imp.Import(modPath + "/" + p)
			require.NoError(t, err, p)
			issues = append(issues, packageParameterIssues(p, pkg)...)
		}
	}
	slices.Sort(issues)
	return slices.Compact(issues)
}

// packageParameterIssues returns the parameter issues of the exported functions of pkg, at
// module-relative path p, and of the exported methods of its exported types.
func packageParameterIssues(p string, pkg *types.Package) []string {
	var issues []string
	for _, n := range pkg.Scope().Names() {
		obj := pkg.Scope().Lookup(n)
		if !obj.Exported() {
			continue
		}
		switch o := obj.(type) {
		case *types.Func:
			issues = append(issues, parameterIssues(p+"."+n, o.Signature())...)
		case *types.TypeName:
			ms := types.NewMethodSet(types.NewPointer(o.Type()))
			if types.IsInterface(o.Type()) {
				ms = types.NewMethodSet(o.Type())
			}
			for m := range ms.Methods() {
				f := m.Obj().(*types.Func)
				if f.Exported() && f.Pkg() == pkg {
					issues = append(issues, parameterIssues(p+"."+n+"."+f.Name(), f.Signature())...)
				}
			}
		}
	}
	return issues
}

// TestPublicParameters fails when an exported function or method of a public package breaks
// the Parameters rule of docs/dev/conventions.md, except the cases that
// testdata/parameter-exceptions.txt lists. The list may only shrink.
//
//nolint:paralleltest // with -update, writes testdata/parameter-exceptions.txt
func TestPublicParameters(t *testing.T) {
	got := publicParameterIssues(t)
	added, stale := diff(readLines(t, parametersFile), got)
	require.Empty(t, added, "parameters against docs/dev/conventions.md (Parameters): use a struct with named fields, or a named type for a bool")
	if len(stale) == 0 {
		return
	}
	if *update {
		writeLines(t, parametersFile, parametersHeader, got)
		return
	}
	require.Empty(t, stale, "parameter exceptions that no longer hold: drop them with go test ./internal/layout -update")
}
