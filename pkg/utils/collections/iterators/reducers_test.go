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

func TestToSet(t *testing.T) {
	t.Parallel()

	set, err := iterators.Reduce(iterators.Slice(ptrs(1, 2, 2, 3, 1)), iterators.ToSet[int]())
	require.NoError(t, err)
	require.Equal(t, 3, set.Length(), "duplicates collapse")
	require.True(t, set.Contains(1))
	require.True(t, set.Contains(2))
	require.True(t, set.Contains(3))
}

func TestToSetEmpty(t *testing.T) {
	t.Parallel()

	set, err := iterators.Reduce(iterators.Slice([]*int{}), iterators.ToSet[int]())
	require.NoError(t, err)
	require.Zero(t, set.Length())
}
