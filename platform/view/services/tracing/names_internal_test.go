/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package tracing

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics"
)

// A package moved from platform/ to internal/{view,fabric,chaguar} keeps the names it had: the namespace
// drops the internal prefix as it drops the platform prefix.
func TestInternalPackageKeepsTracerNamespace(t *testing.T) {
	t.Parallel()
	ns, _ := metrics.Namespace("github.com/hyperledger-labs/fabric-smart-client/internal/fabric/committer", replacersSnapshot())
	require.Equal(t, "fsc_fabric", ns)

	// A package right below internal/X has the namespace of X.
	ns, _ = metrics.Namespace("github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/foo", replacersSnapshot())
	require.Equal(t, "fsc_chaguar", ns)

	// Other internal/ trees have no platform/ counterpart, so they keep the full path.
	ns, _ = metrics.Namespace("github.com/hyperledger-labs/fabric-smart-client/internal/cache", replacersSnapshot())
	require.NotEqual(t, "fsc_utils", ns)
}
