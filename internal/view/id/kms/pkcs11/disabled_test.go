//go:build !pkcs11

/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package pkcs11

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/sig/sigtest"
)

func TestLoadNotBuilt(t *testing.T) {
	t.Parallel()

	cfg, _, _ := writeCert(t, sigtest.ECDSA)

	_, err := driverWith(cfg).Load(t.Context(), cfg)
	require.ErrorIs(t, err, errNotBuilt)
}
