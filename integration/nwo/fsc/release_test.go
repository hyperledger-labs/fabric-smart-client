/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fsc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/dig"

	nwonode "github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc/node"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc/support/libp2p"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc/testdata/initiator"
	chaguarsdk "github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/sdk"
	fabricsdk "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/sdk"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	viewsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
)

// TestTemplatesTakeTheModulePath checks that both node templates import FSC
// packages from the module path they are rendered with, so a /v2 tree generates
// /v2 imports, and that the current tree renders with its own module path.
func TestTemplatesTakeTheModulePath(t *testing.T) {
	t.Parallel()
	require.Equal(t, fscModule, treeModule())

	n := nwonode.NewNode("test")
	n.RegisterViewFactory("initiator", &initiator.Factory{})
	replica := nwonode.NewReplica(&nwonode.Peer{Name: "test", Organization: "fsc", Node: n}, "test.0")
	p := &Platform{}
	for _, text := range []string{nwonode.DefaultTemplate, nwonode.TemplateWithoutCLI} {
		var out strings.Builder
		require.NoError(t, p.renderMain(&out, replica, text, "example.com/fsc/v2", false))
		assert.Contains(t, out.String(), `fscnode "example.com/fsc/v2/node"`)
		assert.Contains(t, out.String(), `viewregistry "example.com/fsc/v2/platform/view/services/viewservice"`)
		// The views keep their own import paths; only the template's imports move.
		assert.NotContains(t, out.String(), `"`+fscModule+`/node`)
		assert.NotContains(t, out.String(), `"`+fscModule+`/platform/`)
	}
}

// TestReleaseGoMod checks that a release build pins every FSC module the
// generated main depends on, by version and by checkout directory.
func TestReleaseGoMod(t *testing.T) {
	t.Parallel()

	byVersion := map[string]string{}
	for _, m := range releaseModules {
		byVersion[m] = "v0.28.0"
	}
	byDir, err := releaseTargets("/src/fsc")
	require.NoError(t, err)

	assert.Equal(t, `module fscrelease

require (
	github.com/hyperledger-labs/fabric-smart-client v0.28.0
	github.com/hyperledger-labs/fabric-smart-client/integration v0.28.0
)

replace (
	github.com/hyperledger-labs/fabric-smart-client => github.com/hyperledger-labs/fabric-smart-client v0.28.0
	github.com/hyperledger-labs/fabric-smart-client/integration => github.com/hyperledger-labs/fabric-smart-client/integration v0.28.0
	github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/state/cc/query => github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/state/cc/query v0.28.0
	github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/host/libp2p => github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/host/libp2p v0.28.0
)
`, releaseGoMod(byVersion))

	assert.Contains(t, releaseGoMod(byDir), "\tgithub.com/hyperledger-labs/fabric-smart-client v0.0.0-00010101000000-000000000000\n")
	assert.Contains(t, releaseGoMod(byDir), "\tgithub.com/hyperledger-labs/fabric-smart-client/integration => /src/fsc/integration\n")
	assert.Contains(t, releaseGoMod(byDir), "\tgithub.com/hyperledger-labs/fabric-smart-client => /src/fsc\n")
}

// TestCheckRelease checks that a release names a module version or an absolute
// checkout path, never a relative path, which would resolve against the suite's
// directory.
func TestCheckRelease(t *testing.T) {
	t.Parallel()

	for _, ok := range []string{"v0.28.0", "457266241", "/src/fsc"} {
		require.NoError(t, checkRelease(ok), ok)
	}
	for _, bad := range []string{"../fsc", "./fsc", "src/fsc"} {
		require.ErrorContains(t, checkRelease(bad), "absolute path", bad)
	}
}

// A release without node/cli gets the main of the API it has; a custom template is kept.
func TestNodeTemplateAt(t *testing.T) {
	t.Parallel()
	withCLI, withoutCLI := t.TempDir(), t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(withCLI, "node", "cli"), 0o755))

	got, err := nodeTemplateAt(withCLI, &Templates{})
	require.NoError(t, err)
	require.Equal(t, nwonode.DefaultTemplate, got)

	got, err = nodeTemplateAt(withoutCLI, &Templates{})
	require.NoError(t, err)
	require.Equal(t, nwonode.TemplateWithoutCLI, got)
	require.Contains(t, got, "n.Execute(func() error {")

	got, err = nodeTemplateAt(withoutCLI, &Templates{Node: "custom"})
	require.NoError(t, err)
	require.Equal(t, "custom", got)
}

// A release that has the moved packages at their old paths builds a main that imports them
// there; a release with the current paths keeps the imports of the current tree.
func TestSDKImportsAt(t *testing.T) {
	t.Parallel()
	src := []byte(`import (
	sdk "` + fscModule + `/platform/view/sdk"
	sdk1 "` + fscModule + `/platform/fabric/sdk"
	viewregistry "` + fscModule + `/platform/view/services/viewservice"
	views "` + fscModule + `/integration/fabric/mixedversion/views"
)`)
	old, current := t.TempDir(), t.TempDir()
	for _, m := range movedPackages {
		require.NoError(t, os.MkdirAll(filepath.Join(old, m.old), 0o755))
		require.NoError(t, os.MkdirAll(filepath.Join(current, m.current), 0o755))
	}

	got, err := sdkImportsAt(old, src)
	require.NoError(t, err)
	assert.Equal(t, strings.NewReplacer(
		"/platform/view/sdk\"", "/platform/view/sdk/dig\"",
		"/platform/fabric/sdk\"", "/platform/fabric/sdk/dig\"",
		"/platform/view/services/viewservice\"", "/platform/view/services/view\"",
	).Replace(string(src)), string(got))

	got, err = sdkImportsAt(current, src)
	require.NoError(t, err)
	assert.Equal(t, string(src), string(got))
}

// modulesNode returns a node whose generated main composes mods.
func modulesNode(mods ...driver.Module) *nwonode.Node {
	return nwonode.NewNode("n").AddModules(mods...)
}

// A release before v0.32 has no Compose: its main builds the module list as that release's
// constructor chain, the topmost platform module's NewSDK and the libp2p support around it,
// and imports only the packages the chain names.
func TestLegacyModules(t *testing.T) {
	t.Parallel()
	const fsc = "github.com/hyperledger-labs/fabric-smart-client"
	for name, tc := range map[string]struct {
		node    *nwonode.Node
		sdk     string
		imports []string
	}{
		"view": {modulesNode(&viewsdk.Module{}), "sdk.NewSDK(n)", []string{fsc + "/platform/view/sdk"}},
		"fabric with libp2p": {
			modulesNode(&viewsdk.Module{}, &fabricsdk.Module{}, libp2p.Module{}),
			"libp2p.NewFrom(sdk1.NewSDK(n))",
			[]string{fsc + "/integration/nwo/fsc/support/libp2p", fsc + "/platform/fabric/sdk"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			n, err := legacyNode(tc.node)
			require.NoError(t, err)
			assert.Equal(t, []nwonode.SDKEntry{{Type: tc.sdk}}, n.SDKs)
			assert.Equal(t, tc.imports, n.Imports)
			assert.Len(t, tc.node.SDKs, 1, "the node itself is unchanged")
			assert.Contains(t, tc.node.SDKs[0].Type, "Compose(")
		})
	}
}

func TestLegacyModulesRejects(t *testing.T) {
	t.Parallel()
	_, err := legacyNode(modulesNode(&fabricsdk.Module{}))
	require.ErrorContains(t, err, "node [n]: module [github.com/hyperledger-labs/fabric-smart-client/platform/fabric/sdk.Module] has no constructor at a release before v0.32")
	_, err = legacyNode(modulesNode(&viewsdk.Module{}, libp2p.Module{}, &fabricsdk.Module{}))
	require.ErrorContains(t, err, "module [github.com/hyperledger-labs/fabric-smart-client/platform/fabric/sdk.Module] has no constructor")
	_, err = legacyNode(modulesNode(&viewsdk.Module{}, &fabricsdk.Module{}, &chaguarsdk.Module{}))
	require.ErrorContains(t, err, "module [github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/sdk.Module] has no constructor", "no previous release before v0.32 runs Chaguar nodes")
	_, err = legacyNode(modulesNode(&viewsdk.Module{}, &legacyTestModule{}))
	require.ErrorContains(t, err, "module [github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc.legacyTestModule] has no constructor")
}

// A node without modules renders as it is.
func TestLegacyNodeWithoutModules(t *testing.T) {
	t.Parallel()
	n := nwonode.NewNode("n").AddSDK(&DummySDK{})
	got, err := legacyNode(n)
	require.NoError(t, err)
	assert.Same(t, n, got)
}

// The default template builds the node with node.New, and at a release before v0.32 with the
// constructor that release has.
func TestDefaultTemplateNodeConstructor(t *testing.T) {
	t.Parallel()
	replica := nwonode.NewReplica(&nwonode.Peer{Name: "test", Organization: "fsc", Node: nwonode.NewNode("test")}, "test.0")
	p := &Platform{}
	var current, legacy strings.Builder
	require.NoError(t, p.renderMain(&current, replica, nwonode.DefaultTemplate, fscModule, false))
	require.NoError(t, p.renderMain(&legacy, replica, nwonode.DefaultTemplate, fscModule, true))
	assert.Contains(t, current.String(), `n, err := fscnode.New("")`)
	assert.Contains(t, legacy.String(), `n := fscnode.NewFromConfPath("")`)
}

type legacyTestModule struct{}

func (*legacyTestModule) Install(*dig.Container, driver.ConfigService) error { return nil }

// A v0.31 main (DefaultTemplate) and a v0.27 main (TemplateWithoutCLI) of a node with modules
// install the constructor chain and import no package the chain leaves unused.
func TestLegacyMains(t *testing.T) {
	t.Parallel()
	n, err := legacyNode(modulesNode(&viewsdk.Module{}, &fabricsdk.Module{}, libp2p.Module{}))
	require.NoError(t, err)
	replica := nwonode.NewReplica(&nwonode.Peer{Name: "n", Organization: "fsc", Node: n}, "n.0")
	for _, text := range []string{nwonode.DefaultTemplate, nwonode.TemplateWithoutCLI} {
		var out strings.Builder
		require.NoError(t, (&Platform{}).renderMain(&out, replica, text, fscModule, true))
		assert.Contains(t, out.String(), "n.InstallSDK(libp2p.NewFrom(sdk1.NewSDK(n)))")
		assert.NotContains(t, out.String(), "Compose")
		assert.NotContains(t, out.String(), `"`+fscModule+`/platform/view/sdk"`)
	}
}
