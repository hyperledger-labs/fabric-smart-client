/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package metrics_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics"
)

// TestNamespace checks the default replacements: the module path and the platform/
// level drop, a package under internal/{view,fabric,chaguar} gets the namespace of its
// platform, and NamespaceReplacers returns independent copies.
func TestNamespace(t *testing.T) {
	t.Parallel()

	const mod = "github.com/hyperledger-labs/fabric-smart-client/"
	tests := []struct {
		pkgPath, namespace, subsystem string
	}{
		{mod + "platform/view/services/comm", "fsc_view_services", "comm"},
		{mod + "internal/view/services/comm", "fsc_view_services", "comm"},
		{mod + "internal/fabric/committer", "fsc_fabric", "committer"},
		{mod + "internal/chaguar/foo", "fsc_chaguar", "foo"},
		// Other internal/ trees keep their path below the module.
		{mod + "internal/cache", "github.com_hyperledger-labs_fabric-smart-client_internal", "cache"},
	}
	for _, tc := range tests {
		// A map ranges in a different order on each call, so repeat to catch a
		// result that depends on it.
		for range 100 {
			ns, ss := metrics.Namespace(tc.pkgPath, metrics.NamespaceReplacers())
			assert.Equal(t, []string{tc.namespace, tc.subsystem}, []string{ns, ss}, tc.pkgPath)
		}
	}

	ns, ss := metrics.Namespace(mod+"platform/view", metrics.NamespaceReplacers(), "x", "y")
	assert.Equal(t, []string{"fsc_view_x", "y"}, []string{ns, ss}, "params are appended")

	r := metrics.NamespaceReplacers()
	r["x"] = "y"
	assert.NotContains(t, metrics.NamespaceReplacers(), "x")
}
