/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

func TestValidateNamespace(t *testing.T) {
	t.Parallel()
	require.NoError(t, driver.ValidateNs("_token"))
	require.EqualError(t, driver.ValidateNs("+lifecycle"), "namespace '+lifecycle' is invalid")
}

func TestValidateNs_EdgeCases(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		ns      string
		wantErr bool
	}{
		// Valid namespaces
		{"simple", "simple", false},
		{"with underscore", "with_underscore", false},
		{"with dash", "with-dash", false},
		{"with dot", "with.dot", false},
		{"mixed case", "MixedCase", false},
		{"numeric", "numeric123", false},
		{"underscore prefix", "_underscore_prefix", false},
		{"single char", "a", false},
		{"max length", strings.Repeat("a", 128), false},

		// Invalid namespaces - representative samples
		{"empty", "", true},
		{"too long", strings.Repeat("a", 129), true},
		{"with plus", "+lifecycle", true},
		{"with space", "with space", true},
		{"with exclamation", "with!", true},
		{"with at", "with@", true},
		{"with hash", "with#", true},
		{"with dollar", "with$", true},
		{"with slash", "with/", true},
		{"with tilde", "with~", true},
		{"with equals", "with=", true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := driver.ValidateNs(tc.ns)
			if tc.wantErr {
				require.Error(t, err)
				require.Contains(t, err.Error(), "is invalid")
			} else {
				require.NoError(t, err)
			}
		})
	}
}
