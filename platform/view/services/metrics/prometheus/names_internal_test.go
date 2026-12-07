/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package prometheus

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// A package moved from platform/ to internal/{view,fabric,fabricx} keeps the names it had: the namespace
// drops the internal prefix as it drops the platform prefix.
func TestInternalPackageKeepsMetricNamespace(t *testing.T) {
	t.Parallel()
	ns, sub := parseFullPkgName("github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/committer", Replacers())
	require.Equal(t, "fsc_fabric_core_generic", ns)
	require.Equal(t, "committer", sub)

	// The generic vault and committer under base/ have the names of the Fabric packages they serve.
	ns, _ = parseFullPkgName("github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/base/vault", Replacers())
	require.Equal(t, "fsc_fabric_core_generic", ns)

	// A package right below internal/X has the namespace of X.
	ns, sub = parseFullPkgName("github.com/hyperledger-labs/fabric-smart-client/internal/fabricx/foo", Replacers())
	require.Equal(t, "fsc_fabricx", ns)
	require.Equal(t, "foo", sub)

	// Other internal/ trees have no platform/ counterpart, so they keep the full path.
	ns, _ = parseFullPkgName("github.com/hyperledger-labs/fabric-smart-client/internal/utils/cache", Replacers())
	require.NotEqual(t, "fsc_utils", ns)
}
