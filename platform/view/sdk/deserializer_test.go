/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/sig/sigtest"
)

func TestSDKDeserializesX509(t *testing.T) {
	t.Parallel()

	certPEM, _ := sigtest.NewKeyPair(t, sigtest.ECDSA)
	_, err := newSigDeserializer().DeserializeVerifier(certPEM)
	require.NoError(t, err)
}
