/*
Copyright IBM Corp All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCreateCompositeKey(t *testing.T) {
	t.Parallel()
	key, err := CreateCompositeKey("myType", []string{"attr1", "attr2"})
	require.NoError(t, err)
	require.NotEmpty(t, key)
}

func TestCreateCompositeKey_InvalidUTF8(t *testing.T) {
	t.Parallel()
	_, err := CreateCompositeKey("myType", []string{string([]byte{0xFF, 0xFE})})
	require.Error(t, err)
}

func TestCreateCompositeKey_ForbiddenMinRune(t *testing.T) {
	t.Parallel()
	_, err := CreateCompositeKey("myType", []string{string(rune(0))})
	require.Error(t, err)
}

func TestCreateCompositeKey_ForbiddenMaxRune(t *testing.T) {
	t.Parallel()
	_, err := CreateCompositeKey("myType", []string{string(rune(0x10FFFF))})
	require.Error(t, err)
}

func TestCreateRangeKeysForPartialCompositeKey(t *testing.T) {
	t.Parallel()
	start, end, err := CreateRangeKeysForPartialCompositeKey("ot", []string{"1"})
	require.NoError(t, err)
	require.Equal(t, "\x00ot\x001\x00", start)
	require.Equal(t, start+"\U0010FFFF", end)

	inside := mustKey(t, "ot", "1", "zzz")
	outside := mustKey(t, "ot", "2")
	require.True(t, start <= inside && inside < end)
	require.False(t, start <= outside && outside < end)

	_, _, err = CreateRangeKeysForPartialCompositeKey("ot\x00", nil)
	require.ErrorContains(t, err, "U+0000")
}

func TestSplitCompositeKey(t *testing.T) {
	t.Parallel()
	objectType, attrs, err := SplitCompositeKey(mustKey(t, "ot", "1", "2"))
	require.NoError(t, err)
	require.Equal(t, "ot", objectType)
	require.Equal(t, []string{"1", "2"}, attrs)

	objectType, attrs, err = SplitCompositeKey(mustKey(t, "ot"))
	require.NoError(t, err)
	require.Equal(t, "ot", objectType)
	require.Empty(t, attrs)

	for _, k := range []string{"", "plain", "\x00", "\x00ot"} {
		_, _, err = SplitCompositeKey(k)
		require.ErrorContains(t, err, "not a composite key", "key %q", k)
		require.Equal(t, k != "" && k[0] == 0, IsCompositeKey(k), "key %q", k)
	}
}

func mustKey(t *testing.T, objectType string, attributes ...string) string {
	t.Helper()
	k, err := CreateCompositeKey(objectType, attributes)
	require.NoError(t, err)
	return k
}
