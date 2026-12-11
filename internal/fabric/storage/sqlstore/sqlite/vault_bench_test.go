/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlite

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	fstore "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

// BenchmarkVaultStoreLargeTx stores one transaction with 6000 writes per iteration,
// the size at which the placeholder style of the state upserts dominates the commit.
func BenchmarkVaultStoreLargeTx(b *testing.B) {
	// The info logs of opening the store would split the result line. The level is
	// not restored: go test runs the benchmarks after the tests, and restoring it
	// logs at info too.
	require.NoError(b, logging.Init(logging.Config{LogSpec: "warning"}))
	store := openSQLiteVault(b, "file:"+filepath.Join(b.TempDir(), "vault.db"), false)
	const n = 6000
	kv := make(map[vstore.PKey]driver.VaultValue, n)
	for i := range n {
		kv[fmt.Sprintf("k%06d", i)] = driver.VaultValue{Raw: []byte("v"), Version: []byte("1")}
	}
	ctx := b.Context()
	i := 0
	for b.Loop() {
		i++
		if err := store.Store(ctx, fstore.TxWrites{TxID: fmt.Sprintf("tx%d", i), Writes: fstore.VaultWrites{"ns": kv}}); err != nil {
			b.Fatal(err)
		}
	}
}
