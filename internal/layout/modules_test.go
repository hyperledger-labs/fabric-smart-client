/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package layout

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// releasedModules are the modules released with the root module whose code an application
// links. An application may pair them with another version of the root module, so their
// non-test code imports no root internal/ package. The integration and examples modules
// make no such promise.
var releasedModules = []string{
	"platform/view/services/comm/host/libp2p",
	"platform/fabric/services/state/cc/query",
}

func TestReleasedModulesImportNoInternal(t *testing.T) {
	t.Parallel()
	dir, modPath := moduleRoot(t)
	for _, m := range releasedModules {
		cmd := exec.CommandContext(t.Context(), "go", "list", "-f", "{{.ImportPath}} {{join .Imports \" \"}}", "./...")
		cmd.Dir = filepath.Join(dir, m)
		out, err := cmd.Output()
		require.NoError(t, err, m)
		var bad []string
		for l := range strings.Lines(string(out)) {
			f := strings.Fields(l)
			for _, imp := range f[1:] {
				if rel, ok := strings.CutPrefix(imp, modPath+"/"); ok && internal(rel) {
					bad = append(bad, f[0]+" -> "+imp)
				}
			}
		}
		require.Empty(t, bad, "module %s imports root internal packages", m)
	}
}
