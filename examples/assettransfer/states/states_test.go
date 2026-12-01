/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package states

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestLinearIDsKeepStatesApart checks that an asset and its two agreements,
// which share the asset ID, get different keys.
func TestLinearIDsKeepStatesApart(t *testing.T) {
	t.Parallel()
	keys := map[string]bool{}
	for _, s := range []interface{ GetLinearID() (string, error) }{
		&Asset{ID: "1234"},
		&AgreementToSell{ID: "1234"},
		&AgreementToBuy{ID: "1234"},
	} {
		key, err := s.GetLinearID()
		require.NoError(t, err)
		keys[key] = true
	}
	require.Len(t, keys, 3)
}
