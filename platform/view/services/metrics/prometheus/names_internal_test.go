/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package prometheus

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A package moved from platform/ to internal/{view,fabric,chaguar} keeps the names it had: the namespace
// drops the internal prefix as it drops the platform prefix.
func TestInternalPackageKeepsMetricNamespace(t *testing.T) {
	t.Parallel()
	ns, sub := parseFullPkgName("github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/committer", copyReplacers())
	require.Equal(t, "fsc_fabric_core_generic", ns)
	require.Equal(t, "committer", sub)

	// A package right below internal/X has the namespace of X.
	ns, sub = parseFullPkgName("github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/foo", copyReplacers())
	require.Equal(t, "fsc_chaguar", ns)
	require.Equal(t, "foo", sub)

	// Other internal/ trees have no platform/ counterpart, so they keep the full path.
	ns, _ = parseFullPkgName("github.com/hyperledger-labs/fabric-smart-client/internal/utils/cache", copyReplacers())
	require.NotEqual(t, "fsc_utils", ns)
}

// Go's main package has no path separator in its fully qualified function name
// ("main.main"), so a binary that creates a metric directly from main reaches
// getPackageName with a slash-free frame. Called straight from a test function,
// getPackageName resolves to runtime.goexit, which is slash-free for the same
// reason.
func TestGetPackageNameWithoutPathSeparator(t *testing.T) {
	t.Parallel()

	name := getPackageName()
	require.NotEmpty(t, name)
	require.NotContains(t, name, "/")
}

// TestReplacers_ReturnsCopy checks a caller cannot change the registered replacers
// through the returned map.
func TestReplacers_ReturnsCopy(t *testing.T) {
	t.Parallel()

	snapshot := copyReplacers()
	snapshot["injected-key"] = "injected-value"

	assert.NotContains(t, copyReplacers(), "injected-key")
}
