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
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// driverImportExceptions are the service packages a driver/ package may import, by the
// driver package: the gRPC connection config and the comm preamble messages.
var driverImportExceptions = map[string]string{
	"platform/fabric/driver":             "platform/view/services/grpcconn",
	"platform/view/services/comm/driver": "platform/view/services/comm/preamble/preamblepb",
}

// driverImportAllowed tells whether a driver/ package may import the module package dep: a
// package under pkg/, a platform API package (platform/<name>), another driver/ package, or
// the package driverImportExceptions names for it.
func driverImportAllowed(rel, dep string) bool {
	parts := strings.Split(dep, "/")
	switch {
	case parts[0] == "pkg",
		len(parts) == 2 && parts[0] == "platform",
		path.Base(dep) == "driver" && !internal(dep):
		return true
	}
	return driverImportExceptions[rel] == dep
}

// TestDriverImports fails when the non-test code of a public driver/ package imports a
// service or an internal package: a driver contract names only API types
// (docs/dev/architecture.md, What goes in which package).
func TestDriverImports(t *testing.T) {
	t.Parallel()
	root, modPath := moduleRoot(t)
	var got []string
	walkGoFiles(t, root, root, parser.ImportsOnly, func(rel, _ string, f *ast.File, test bool, _ *token.FileSet) error {
		if test || path.Base(rel) != "driver" || internal(rel) {
			return nil
		}
		for _, imp := range f.Imports {
			ip, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				return err
			}
			if dep, ok := strings.CutPrefix(ip, modPath+"/"); ok && !driverImportAllowed(rel, dep) {
				got = append(got, rel+" -> "+dep)
			}
		}
		return nil
	})
	slices.Sort(got)
	require.Empty(t, slices.Compact(got), "driver/ packages import services or internal packages")
}

func TestDriverImportAllowed(t *testing.T) {
	t.Parallel()

	require.True(t, driverImportAllowed("platform/view/services/comm/driver", "platform/view/services/comm/preamble/preamblepb"))
	require.False(t, driverImportAllowed("platform/view/driver", "platform/view/services/viewservice/viewservicepb"))
	require.False(t, driverImportAllowed("platform/view/driver", "platform/view/services/grpcconn"))
}
