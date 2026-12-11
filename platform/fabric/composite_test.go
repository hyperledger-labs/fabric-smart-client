/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fabric

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/kvs"
)

func TestCreateRangeKeysForPartialCompositeKey(t *testing.T) {
	t.Parallel()

	t.Run("valid partial key range", func(t *testing.T) {
		t.Parallel()
		start, end, err := CreateRangeKeysForPartialCompositeKey("asset", []string{"type", "id"})
		require.NoError(t, err)
		require.Equal(t, "\x00asset\x00type\x00id\x00", start)
		require.Equal(t, start+"\U0010FFFF", end)
	})

	t.Run("invalid partial key range", func(t *testing.T) {
		t.Parallel()
		_, _, err := CreateRangeKeysForPartialCompositeKey("asset\x00", []string{"id"})
		require.Error(t, err)
		require.Contains(t, err.Error(), "U+0000")
	})
}

func TestSplitCompositeKey(t *testing.T) {
	t.Parallel()

	t.Run("split key with attributes", func(t *testing.T) {
		t.Parallel()
		key, err := kvs.CreateCompositeKey("asset", []string{"type", "id"})
		require.NoError(t, err)

		objectType, attrs, err := SplitCompositeKey(key)
		require.NoError(t, err)
		require.Equal(t, "asset", objectType)
		require.Equal(t, []string{"type", "id"}, attrs)
	})

	t.Run("split key without attributes", func(t *testing.T) {
		t.Parallel()
		key, err := kvs.CreateCompositeKey("config", nil)
		require.NoError(t, err)

		objectType, attrs, err := SplitCompositeKey(key)
		require.NoError(t, err)
		require.Equal(t, "config", objectType)
		require.Nil(t, attrs)
	})

	t.Run("plain key", func(t *testing.T) {
		t.Parallel()
		objectType, attrs, err := SplitCompositeKey("plain-key")
		require.NoError(t, err)
		require.Equal(t, "plain-key", objectType)
		require.Nil(t, attrs)
	})
}
