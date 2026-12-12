/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package layout

import (
	"go/ast"
	"go/token"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const optOutFile = "testdata/opt-out-interfaces.txt"

// optOutMarker is the sentence whose presence in the doc of an exported interface lets FSC add
// methods to it in a minor release (docs/dev/conventions.md, Exported interfaces).
const optOutMarker = "Implemented by FSC only; methods may be added in minor releases."

const optOutHeader = `# The exported interfaces of the public packages whose doc says
# "` + optOutMarker + `",
# as "<package> <interface>". scripts/release apidiff accepts methods added to
# these interfaces; every other exported interface never gains a method.
# Regenerate with: go test ./internal/layout -update
`

// optOutInterfaces returns one "<package> <interface>" line per exported interface of a public
// package of the root module or of a released module whose doc holds optOutMarker, sorted.
func optOutInterfaces(t *testing.T) []string {
	t.Helper()
	root, _ := moduleRoot(t)
	var lines []string
	for _, m := range append([]string{"."}, releasedModules...) {
		walkGoFiles(t, root, filepath.Join(root, m), 0, func(rel, _ string, f *ast.File, test bool, _ *token.FileSet) error {
			if test || internal(rel) || testHelper(rel) {
				return nil
			}
			for _, d := range f.Decls {
				g, ok := d.(*ast.GenDecl)
				if !ok || g.Tok != token.TYPE {
					continue
				}
				for _, s := range g.Specs {
					ts := s.(*ast.TypeSpec)
					doc := ts.Doc
					if doc == nil && len(g.Specs) == 1 {
						doc = g.Doc
					}
					if _, ok := ts.Type.(*ast.InterfaceType); ok && ts.Name.IsExported() && doc != nil &&
						strings.Contains(strings.Join(strings.Fields(doc.Text()), " "), optOutMarker) {
						lines = append(lines, rel+" "+ts.Name.Name)
					}
				}
			}
			return nil
		})
	}
	slices.Sort(lines)
	return lines
}

// The interfaces that may gain methods are the ones in testdata/opt-out-interfaces.txt, so
// marking an interface, or dropping the mark, shows in review.
//
//nolint:paralleltest // with -update, writes testdata/opt-out-interfaces.txt
func TestOptOutInterfaces(t *testing.T) {
	got := optOutInterfaces(t)
	if *update {
		writeLines(t, optOutFile, optOutHeader, got)
		return
	}
	added, removed := diff(readLines(t, optOutFile), got)
	require.Empty(t, added, "newly marked interfaces: add them with go test ./internal/layout -update")
	require.Empty(t, removed, "interfaces no longer marked: confirm with go test ./internal/layout -update")
}
