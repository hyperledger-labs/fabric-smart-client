/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package canonical

import (
	"encoding/pem"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCertFromPem(t *testing.T) {
	t.Parallel()

	t.Run("nil input returns error", func(t *testing.T) {
		t.Parallel()
		_, err := certFromPem(nil)
		require.ErrorContains(t, err, "nil idBytes")
	})

	t.Run("invalid pem bytes returns error", func(t *testing.T) {
		t.Parallel()
		_, err := certFromPem([]byte("bad pem bytes"))
		require.ErrorContains(t, err, "could not decode pem bytes")
	})

	t.Run("non certificate pem returns parse error", func(t *testing.T) {
		t.Parallel()
		_, err := certFromPem(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte("junk")}))
		require.ErrorContains(t, err, "failed to parse x509 cert")
	})
}
