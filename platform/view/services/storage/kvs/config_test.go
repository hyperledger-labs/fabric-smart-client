/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package kvs

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/config/configtest"
	mem "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/memory"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/multiplexed"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/sqlite"
)

func TestNewFromConfig(t *testing.T) {
	t.Parallel()

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		p := configtest.ProviderFrom(t, `
fsc:
  kvs:
    cache:
      size: 100
`)
		namedDriver := mem.NewNamedDriver(sqlite.NewDbProvider())
		muxDriver := multiplexed.NewDriver(p, namedDriver)

		kvsInst, err := NewFromConfig(p, muxDriver)
		require.NoError(t, err)
		assert.NotNil(t, kvsInst)
	})

	t.Run("invalid cache size error", func(t *testing.T) {
		t.Parallel()
		p := configtest.ProviderFrom(t, `
fsc:
  kvs:
    cache:
      size: -5
`)
		namedDriver := mem.NewNamedDriver(sqlite.NewDbProvider())
		muxDriver := multiplexed.NewDriver(p, namedDriver)

		_, err := NewFromConfig(p, muxDriver)
		require.ErrorContains(t, err, "invalid cache size configuration")
	})
}
