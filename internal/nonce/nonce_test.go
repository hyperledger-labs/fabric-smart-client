/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package nonce

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRandom(t *testing.T) {
	t.Parallel()
	n1, err := Random()
	require.NoError(t, err)
	require.Len(t, n1, Size)
	n2, err := Random()
	require.NoError(t, err)
	require.NotEqual(t, n1, n2)
}
