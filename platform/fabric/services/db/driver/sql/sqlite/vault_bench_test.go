/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlite

import (
	"fmt"
	"path/filepath"
	"testing"

	driver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver/ledger"
)

// BenchmarkVaultStoreLargeTx stores one transaction with 6000 writes per iteration,
// the size at which the placeholder style of the state upserts dominates the commit.
func BenchmarkVaultStoreLargeTx(b *testing.B) {
	store := openSQLiteVault(b, "file:"+filepath.Join(b.TempDir(), "vault.db"), false)
	const n = 6000
	kv := make(map[driver.PKey]driver.VaultValue, n)
	for i := range n {
		kv[fmt.Sprintf("k%06d", i)] = driver.VaultValue{Raw: []byte("v"), Version: []byte("1")}
	}
	ctx := b.Context()
	i := 0
	for b.Loop() {
		i++
		if err := store.Store(ctx, driver.TxWrites{TxID: fmt.Sprintf("tx%d", i), Writes: driver.Writes{"ns": kv}}); err != nil {
			b.Fatal(err)
		}
	}
}
