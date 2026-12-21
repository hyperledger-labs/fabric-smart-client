/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sigconfig_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/config/configtest"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/sigconfig"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/sig"
)

func TestCacheSizeFromConfig(t *testing.T) {
	t.Parallel()

	size, err := sigconfig.CacheSizeFromConfig(configtest.ServiceFrom(t, "fsc:\n  id: n\n"))
	require.NoError(t, err)
	require.Equal(t, sigconfig.CacheSize(sig.DefaultCacheSize), size)

	size, err = sigconfig.CacheSizeFromConfig(configtest.ServiceFrom(t, "fsc:\n  sig:\n    cache:\n      size: 42\n"))
	require.NoError(t, err)
	require.Equal(t, sigconfig.CacheSize(42), size)

	for _, v := range []string{"0", "-1"} {
		_, err = sigconfig.CacheSizeFromConfig(configtest.ServiceFrom(t, "fsc:\n  sig:\n    cache:\n      size: "+v+"\n"))
		require.ErrorContains(t, err, "invalid fsc.sig.cache.size")
	}
}
