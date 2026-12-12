/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package schema

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/sqlstore/postgres"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/sqlstore/sqlite"
	idpostgres "github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/identitystore/postgres"
	idsqlite "github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/identitystore/sqlite"
	ipostgres "github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/sqlstore/postgres"
	isqlite "github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/sqlstore/sqlite"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/migrate"
)

// TestTableNames pins the table name of every view and Fabric store in both
// dialects, without and with a prefix and params. A changed name orphans the
// tables of a running node.
func TestTableNames(t *testing.T) {
	t.Parallel()

	type ctor = func(*sqlstore.RWDB, sqlstore.TableName) (migrate.Versioned, error)
	stores := map[string]map[string]ctor{
		"sqlite": {
			"kvs": func(d *sqlstore.RWDB, n sqlstore.TableName) (migrate.Versioned, error) {
				return isqlite.NewKeyValueStore(d, n)
			},
			"bind": func(d *sqlstore.RWDB, n sqlstore.TableName) (migrate.Versioned, error) {
				return idsqlite.NewBindingStore(d, n)
			},
			"sign": func(d *sqlstore.RWDB, n sqlstore.TableName) (migrate.Versioned, error) {
				return idsqlite.NewSignerInfoStore(d, n)
			},
			"aud": func(d *sqlstore.RWDB, n sqlstore.TableName) (migrate.Versioned, error) {
				return idsqlite.NewAuditInfoStore(d, n)
			},
			"etx": func(d *sqlstore.RWDB, n sqlstore.TableName) (migrate.Versioned, error) {
				return sqlite.NewEndorseTxStore(d, n)
			},
			"meta": func(d *sqlstore.RWDB, n sqlstore.TableName) (migrate.Versioned, error) {
				return sqlite.NewMetadataStore(d, n)
			},
			"env": func(d *sqlstore.RWDB, n sqlstore.TableName) (migrate.Versioned, error) {
				return sqlite.NewEnvelopeStore(d, n)
			},
			"vault": func(d *sqlstore.RWDB, n sqlstore.TableName) (migrate.Versioned, error) {
				return sqlite.NewVaultStore(d, n)
			},
		},
		"postgres": {
			"kvs": func(d *sqlstore.RWDB, n sqlstore.TableName) (migrate.Versioned, error) {
				return ipostgres.NewKeyValueStore(d, n)
			},
			"bind": func(d *sqlstore.RWDB, n sqlstore.TableName) (migrate.Versioned, error) {
				return idpostgres.NewBindingStore(d, n)
			},
			"sign": func(d *sqlstore.RWDB, n sqlstore.TableName) (migrate.Versioned, error) {
				return idpostgres.NewSignerInfoStore(d, n)
			},
			"aud": func(d *sqlstore.RWDB, n sqlstore.TableName) (migrate.Versioned, error) {
				return idpostgres.NewAuditInfoStore(d, n)
			},
			"etx": func(d *sqlstore.RWDB, n sqlstore.TableName) (migrate.Versioned, error) {
				return postgres.NewEndorseTxStore(d, n)
			},
			"meta": func(d *sqlstore.RWDB, n sqlstore.TableName) (migrate.Versioned, error) {
				return postgres.NewMetadataStore(d, n)
			},
			"env": func(d *sqlstore.RWDB, n sqlstore.TableName) (migrate.Versioned, error) {
				return postgres.NewEnvelopeStore(d, n)
			},
			"vault": func(d *sqlstore.RWDB, n sqlstore.TableName) (migrate.Versioned, error) {
				return postgres.NewVaultStore(d, n)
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
		table, err := sqlstore.NewTableName(tc.prefix, tc.params...)
		require.NoError(t, err)
		for dialect, ctors := range stores {
			for store, newStore := range ctors {
				s, err := newStore(&sqlstore.RWDB{}, table)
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
