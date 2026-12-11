/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package txopts_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/txopts"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

func TestCompile(t *testing.T) {
	t.Parallel()

	t.Run("default type", func(t *testing.T) {
		t.Parallel()
		opts, err := txopts.Compile([]fabric.TransactionOption{
			fabric.WithCreator([]byte("creator")),
			fabric.WithChannel("mychannel"),
			fabric.WithNonce([]byte("nonce")),
			fabric.WithTxID("txid1"),
		})
		require.NoError(t, err)
		require.Equal(t, view.Identity("creator"), opts.Creator)
		require.Equal(t, "mychannel", opts.Channel)
		require.Equal(t, []byte("nonce"), opts.Nonce)
		require.Equal(t, "txid1", opts.TxID)
		require.Equal(t, driver.EndorserTransaction, opts.TransactionType)
	})

	t.Run("override type", func(t *testing.T) {
		t.Parallel()
		opts, err := txopts.Compile([]fabric.TransactionOption{
			fabric.WithTransactionType(driver.TransactionType(99)),
		})
		require.NoError(t, err)
		require.Equal(t, driver.TransactionType(99), opts.TransactionType)
	})
}
