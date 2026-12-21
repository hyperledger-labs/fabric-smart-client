/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"testing"

	"github.com/stretchr/testify/require"

	viewsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
)

// The libp2p host reads the identity key from fsc.identity.key.file, so it refuses a key the
// KMS driver keeps elsewhere.
func TestHostProviderRefusesIdentityKey(t *testing.T) {
	t.Parallel()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	_, err = hostProvider().Provider.New(viewsdk.HostDeps{IdentityKey: key})
	require.ErrorContains(t, err, "the libp2p host needs the fsc.identity key in fsc.identity.key.file")
}
