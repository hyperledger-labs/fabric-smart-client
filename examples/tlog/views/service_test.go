/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package views

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/mod/sumdb/note"

	"github.com/hyperledger-labs/fabric-smart-client/examples/tlog/translog"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/view"
)

func TestParseSize(t *testing.T) {
	t.Parallel()

	n, err := parseSize(nil)
	require.NoError(t, err)
	require.Zero(t, n)

	n, err = parseSize([]byte("9223372036854775807")) // math.MaxInt64
	require.NoError(t, err)
	require.Equal(t, uint64(1<<63-1), n)

	_, err = parseSize([]byte("9223372036854775808")) // math.MaxInt64 + 1
	require.ErrorContains(t, err, "exceeds the int64 range")

	_, err = parseSize([]byte("-1"))
	require.ErrorContains(t, err, "invalid log size")
}

func TestSetupOnce(t *testing.T) {
	t.Parallel()

	newSigner := func() note.Signer {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		require.NoError(t, err)
		signer, err := translog.NewSigner(key)
		require.NoError(t, err)
		return signer
	}
	first, second := newSigner(), newSigner()
	peers := []view.Identity{view.Identity("org2"), view.Identity("org3")}

	ls := &LogService{}
	require.NoError(t, ls.setup(first, nil, peers))
	require.ErrorContains(t, ls.setup(second, nil, []view.Identity{view.Identity("other")}), "log node already initialized")

	signer, _, gotPeers, err := ls.keys()
	require.NoError(t, err)
	require.Equal(t, first.KeyHash(), signer.KeyHash())
	require.Equal(t, peers, gotPeers)
}
