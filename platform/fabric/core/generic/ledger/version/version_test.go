/*
Copyright IBM Corp. 2016 All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package version

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestVersionSerialization(t *testing.T) {
	t.Parallel()
	h1 := NewHeight(10, 100)
	b := h1.ToBytes()
	h2, n, err := NewHeightFromBytes(b)
	require.NoError(t, err)
	require.Equal(t, h1, h2)
	require.Len(t, b, n)

	_, n, err = NewHeightFromBytes(nil)
	require.Error(t, err)
	require.Equal(t, -1, n)
}

func TestVersionComparison(t *testing.T) {
	t.Parallel()
	require.Equal(t, 1, NewHeight(10, 100).Compare(NewHeight(9, 1000)))
	require.Equal(t, 1, NewHeight(10, 100).Compare(NewHeight(10, 90)))
	require.Equal(t, -1, NewHeight(10, 100).Compare(NewHeight(11, 1)))
	require.Equal(t, 0, NewHeight(10, 100).Compare(NewHeight(10, 100)))

	require.True(t, AreSame(NewHeight(10, 100), NewHeight(10, 100)))
	require.True(t, AreSame(nil, nil))
	require.False(t, AreSame(NewHeight(10, 100), nil))
}

func TestVersionExtraBytes(t *testing.T) {
	t.Parallel()
	extraBytes := []byte("junk")
	h1 := NewHeight(10, 100)
	b := h1.ToBytes()
	b1 := append(append([]byte{}, b...), extraBytes...)
	h2, n, err := NewHeightFromBytes(b1)
	require.NoError(t, err)
	require.Equal(t, h1, h2)
	require.Len(t, b, n)
	require.Equal(t, extraBytes, b1[n:])
}

func TestVersionString(t *testing.T) {
	t.Parallel()
	h1 := NewHeight(10, 100)
	require.Equal(t, fmt.Sprintf("{BlockNum: %d, TxNum: %d}", 10, 100), h1.String())

	var h2 *Height
	require.Equal(t, "<nil>", h2.String())
}
