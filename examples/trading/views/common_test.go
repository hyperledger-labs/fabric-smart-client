/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package views

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/state"
)

func TestLookup(t *testing.T) {
	t.Parallel()

	t.Run("missing key", func(t *testing.T) {
		t.Parallel()
		found, err := statePresence(errors.Wrapf(state.ErrNotFound, "id [%s]", "LOT-1"))
		require.NoError(t, err)
		require.False(t, found)
	})

	t.Run("failed read", func(t *testing.T) {
		t.Parallel()
		found, err := statePresence(errors.New("vault down"))
		require.ErrorContains(t, err, "vault down")
		require.False(t, found)
	})

	t.Run("malformed value", func(t *testing.T) {
		t.Parallel()
		found, err := statePresence(errors.New("invalid character"))
		require.ErrorContains(t, err, "invalid character")
		require.False(t, found)
	})

	t.Run("found", func(t *testing.T) {
		t.Parallel()
		found, err := statePresence(nil)
		require.NoError(t, err)
		require.True(t, found)
	})
}
