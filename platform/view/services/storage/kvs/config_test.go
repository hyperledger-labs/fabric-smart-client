/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package kvs

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/config/configtest"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/memory"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/multiplexed"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/sqlite"
)

func TestNewFromConfig(t *testing.T) {
	t.Parallel()

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		cs := configtest.ServiceFrom(t, `
fsc:
  kvs:
    cache:
      size: 100
`)
		namedDriver := memory.NewNamedDriver(sqlite.NewDBProvider())
		muxDriver := multiplexed.NewDriver(cs, namedDriver)

		kvsInst, err := NewFromConfig(t.Context(), cs, muxDriver)
		require.NoError(t, err)
		assert.NotNil(t, kvsInst)
	})

	t.Run("invalid cache size error", func(t *testing.T) {
		t.Parallel()
		cs := configtest.ServiceFrom(t, `
fsc:
  kvs:
    cache:
      size: -5
`)
		namedDriver := memory.NewNamedDriver(sqlite.NewDBProvider())
		muxDriver := multiplexed.NewDriver(cs, namedDriver)

		_, err := NewFromConfig(t.Context(), cs, muxDriver)
		require.ErrorContains(t, err, "invalid cache size configuration")
	})
}
