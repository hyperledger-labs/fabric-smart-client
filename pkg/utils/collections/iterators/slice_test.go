/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package iterators_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/collections/iterators"
)

func TestSlice(t *testing.T) {
	t.Parallel()

	it := iterators.Slice([]int{10, 20})

	first, err := it.Next()
	require.NoError(t, err)
	require.Equal(t, 10, first)

	second, err := it.Next()
	require.NoError(t, err)
	require.Equal(t, 20, second)

	past, err := it.Next()
	require.NoError(t, err)
	require.Zero(t, past, "past the end yields the zero value")
}

func TestSliceEmpty(t *testing.T) {
	t.Parallel()

	v, err := iterators.Slice([]int{}).Next()
	require.NoError(t, err)
	require.Zero(t, v)
}

func TestSliceCloseReleasesItems(t *testing.T) {
	t.Parallel()

	it := iterators.Slice([]int{1, 2})
	it.Close()

	v, err := it.Next()
	require.NoError(t, err)
	require.Zero(t, v, "a closed slice iterator yields nothing further")
}
