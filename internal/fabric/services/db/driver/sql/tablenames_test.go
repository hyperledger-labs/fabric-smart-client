/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sql

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	fpostgres "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/services/db/driver/sql/postgres"
	fsqlite "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/services/db/driver/sql/sqlite"
	drivercommon "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/common"
	sqlcommon "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/common"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/common/migrate"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/postgres"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/sqlite"
)

// TestTableNames pins the table name of every view and Fabric store in both
// dialects, without and with a prefix and params. A changed name orphans the
// tables of a running node.
func TestTableNames(t *testing.T) {
	t.Parallel()

	type ctor = func(*drivercommon.RWDB, sqlcommon.TableName) (migrate.Versioned, error)
	stores := map[string]map[string]ctor{
		"sqlite": {
			"kvs": func(d *drivercommon.RWDB, n sqlcommon.TableName) (migrate.Versioned, error) {
				return sqlite.NewKeyValueStore(d, n)
			},
			"bind": func(d *drivercommon.RWDB, n sqlcommon.TableName) (migrate.Versioned, error) {
				return sqlite.NewBindingStore(d, n)
			},
			"sign": func(d *drivercommon.RWDB, n sqlcommon.TableName) (migrate.Versioned, error) {
				return sqlite.NewSignerInfoStore(d, n)
			},
			"aud": func(d *drivercommon.RWDB, n sqlcommon.TableName) (migrate.Versioned, error) {
				return sqlite.NewAuditInfoStore(d, n)
			},
			"etx": func(d *drivercommon.RWDB, n sqlcommon.TableName) (migrate.Versioned, error) {
				return fsqlite.NewEndorseTxStore(d, n)
			},
			"meta": func(d *drivercommon.RWDB, n sqlcommon.TableName) (migrate.Versioned, error) {
				return fsqlite.NewMetadataStore(d, n)
			},
			"env": func(d *drivercommon.RWDB, n sqlcommon.TableName) (migrate.Versioned, error) {
				return fsqlite.NewEnvelopeStore(d, n)
			},
			"vault": func(d *drivercommon.RWDB, n sqlcommon.TableName) (migrate.Versioned, error) {
				return fsqlite.NewVaultStore(d, n)
			},
		},
		"postgres": {
			"kvs": func(d *drivercommon.RWDB, n sqlcommon.TableName) (migrate.Versioned, error) {
				return postgres.NewKeyValueStore(d, n)
			},
			"bind": func(d *drivercommon.RWDB, n sqlcommon.TableName) (migrate.Versioned, error) {
				return postgres.NewBindingStore(d, n)
			},
			"sign": func(d *drivercommon.RWDB, n sqlcommon.TableName) (migrate.Versioned, error) {
				return postgres.NewSignerInfoStore(d, n)
			},
			"aud": func(d *drivercommon.RWDB, n sqlcommon.TableName) (migrate.Versioned, error) {
				return postgres.NewAuditInfoStore(d, n)
			},
			"etx": func(d *drivercommon.RWDB, n sqlcommon.TableName) (migrate.Versioned, error) {
				return fpostgres.NewEndorseTxStore(d, n)
			},
			"meta": func(d *drivercommon.RWDB, n sqlcommon.TableName) (migrate.Versioned, error) {
				return fpostgres.NewMetadataStore(d, n)
			},
			"env": func(d *drivercommon.RWDB, n sqlcommon.TableName) (migrate.Versioned, error) {
				return fpostgres.NewEnvelopeStore(d, n)
			},
			"vault": func(d *drivercommon.RWDB, n sqlcommon.TableName) (migrate.Versioned, error) {
				return fpostgres.NewVaultStore(d, n)
			},
		},
	}
	// The vault's StoreName is its state table; its status table is checked in its steps.
	for _, tc := range []struct {
		prefix string
		params []string
		names  map[string]string
		status string
	}{
		{"", nil, map[string]string{
			"kvs": "fsc_kvs", "bind": "fsc_bind", "sign": "fsc_sign", "aud": "fsc_aud",
			"etx": "fsc_etx", "meta": "fsc_meta", "env": "fsc_env", "vault": "fsc_vstate",
		}, "fsc_vstatus"},
		{"p", []string{"a", "b"}, map[string]string{
			"kvs": "p_a__b_kvs", "bind": "p_a__b_bind", "sign": "p_a__b_sign", "aud": "p_a__b_aud",
			"etx": "p_a__b_etx", "meta": "p_a__b_meta", "env": "p_a__b_env", "vault": "p_a__b_vstate",
		}, "p_a__b_vstatus"},
	} {
		table, err := sqlcommon.NewTableName(tc.prefix, tc.params...)
		require.NoError(t, err)
		for dialect, ctors := range stores {
			for store, newStore := range ctors {
				s, err := newStore(&drivercommon.RWDB{}, table)
				require.NoError(t, err)
				require.Equal(t, tc.names[store], s.StoreName(), "%s %s prefix [%s]", dialect, store, tc.prefix)
				if store == "vault" {
					var sql strings.Builder
					for _, step := range s.Steps() {
						sql.WriteString(strings.Join(step.SQL, "\n"))
					}
					require.Contains(t, sql.String(), tc.status, "%s vault prefix [%s]", dialect, tc.prefix)
				}
			}
		}
	}
}
