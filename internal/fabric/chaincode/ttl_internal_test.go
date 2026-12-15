/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package chaincode

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	fdrivermock "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/mock"
)

// The discovery result cache keeps results for the channel's discovery TTL, whatever its
// discovery timeout, which bounds only the request.
func TestNewChaincode_ResultCacheUsesTTL(t *testing.T) {
	t.Parallel()
	for name, timeout := range map[string]time.Duration{"no timeout": 0, "long timeout": time.Hour} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				cs := &fdrivermock.ConfigService{}
				cs.NetworkNameReturns("net")
				cc := &fdrivermock.ChannelConfig{}
				cc.IDReturns("ch")
				cc.DiscoveryTimeoutReturns(timeout)
				cc.DiscoveryDefaultTTLReturns(time.Second)
				c := NewChaincode(t.Context(), "cc", cs, cc, nil, nil, nil, nil, nil, nil)

				c.discoveryResultsCache.Put("key", nil)
				time.Sleep(500 * time.Millisecond)
				synctest.Wait()
				_, ok := c.discoveryResultsCache.Get("key")
				require.True(t, ok, "a result is kept within its TTL")

				time.Sleep(2 * time.Second)
				synctest.Wait()
				_, ok = c.discoveryResultsCache.Get("key")
				require.False(t, ok, "a result is evicted after its TTL")
			})
		})
	}
}
