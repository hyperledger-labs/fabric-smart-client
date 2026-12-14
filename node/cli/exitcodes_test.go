/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package cli

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Every exported Exit* constant of the package has its own value, so a script that tests $?
// can tell any two outcomes apart, whichever command it ran.
func TestExitCodesAreDistinct(t *testing.T) {
	t.Parallel()
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)
	fset := token.NewFileSet()
	byValue := map[int64]string{}
	found := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		require.NoError(t, err)
		for _, decl := range f.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok || gd.Tok != token.CONST {
				continue
			}
			for _, spec := range gd.Specs {
				vs := spec.(*ast.ValueSpec)
				for i, id := range vs.Names {
					if !strings.HasPrefix(id.Name, "Exit") || !id.IsExported() || i >= len(vs.Values) {
						continue
					}
					lit, ok := vs.Values[i].(*ast.BasicLit)
					require.True(t, ok, "%s is not a literal", id.Name)
					v, err := strconv.ParseInt(lit.Value, 0, 64)
					require.NoError(t, err)
					if other, dup := byValue[v]; dup {
						t.Errorf("%s and %s are both %d", other, id.Name, v)
					}
					byValue[v] = id.Name
					found++
				}
			}
		}
	}
	require.GreaterOrEqual(t, found, 7, "the exit codes were not found")
}
