//go:build ignore

/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// generate writes the storage fixtures of one FSC release: it opens every FSC
// store type through that release's drivers, writes the rows in fixtureRows,
// and saves the SQLite file and the Postgres layout and rows. generate.sh runs
// it against the release; see README.md.
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"unicode/utf8"

	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/sqlstore/postgres"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/sqlstore/sqlite"
	idpostgres "github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/identitystore/postgres"
	idsqlite "github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/identitystore/sqlite"
	ipostgres "github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/sqlstore/postgres"
	isqlite "github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/sqlstore/sqlite"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	vpostgres "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/postgres"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/postgres/postgrestest"
	vsqlite "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/sqlite"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/storagetest"
)

// Network and channel of the vault, the table-name parameters a Fabric node
// passes for one channel.
const network, channel = "net", "ch"

// vaultKeys includes U+0000 and U+10FFFF, so the fixtures check that both
// round-trip through the BYTEA pkey column of every release.
var vaultKeys = []string{"plain", "\x00Token\x00alice\x00", "end" + string(utf8.MaxRune)}

func main() {
	if len(os.Args) != 2 {
		fail(errors.New("usage: generate <output dir>"))
	}
	out := os.Args[1]
	ctx := context.Background()

	sqlitePath := filepath.Join(out, "fsc.sqlite")
	_ = os.Remove(sqlitePath)
	cp := vsqlite.NewConfigReader(storagetest.Persistences(vsqlite.Config{DataSource: "file:" + sqlitePath}))
	dbp := vsqlite.NewDBProvider()
	fail(write(ctx,
		func() (stores, error) {
			var s stores
			var err error
			if s.kvs, err = vsqlite.NewPersistence(ctx, cp, dbp, "", isqlite.NewKeyValueStore); err != nil {
				return s, err
			}
			if s.bind, err = vsqlite.NewPersistence(ctx, cp, dbp, "", idsqlite.NewBindingStore, "default"); err != nil {
				return s, err
			}
			if s.sign, err = vsqlite.NewPersistence(ctx, cp, dbp, "", idsqlite.NewSignerInfoStore, "default"); err != nil {
				return s, err
			}
			if s.aud, err = vsqlite.NewPersistence(ctx, cp, dbp, "", idsqlite.NewAuditInfoStore, "default"); err != nil {
				return s, err
			}
			if s.etx, err = vsqlite.NewPersistence(ctx, cp, dbp, "", sqlite.NewEndorseTxStore, "default"); err != nil {
				return s, err
			}
			if s.meta, err = vsqlite.NewPersistence(ctx, cp, dbp, "", sqlite.NewMetadataStore, "default"); err != nil {
				return s, err
			}
			if s.env, err = vsqlite.NewPersistence(ctx, cp, dbp, "", sqlite.NewEnvelopeStore, "default"); err != nil {
				return s, err
			}
			s.vault, err = vsqlite.NewPersistence(ctx, cp, dbp, "", sqlite.NewVaultStore, network, channel)
			return s, err
		}))
	db, err := sql.Open("sqlite", "file:"+sqlitePath)
	fail(err)
	// Move the WAL into the main file and leave a self-contained file.
	for _, stmt := range []string{"PRAGMA wal_checkpoint(TRUNCATE)", "PRAGMA journal_mode=DELETE", "VACUUM"} {
		_, err = db.ExecContext(ctx, stmt)
		fail(err)
	}
	fail(db.Close())

	terminate, ds, err := postgrestest.StartPostgres(ctx, postgrestest.ConfigFromEnv(), nil)
	fail(err)
	defer terminate()
	pcp := vpostgres.NewConfigReader(storagetest.Persistences(vpostgres.Config{DataSource: ds}))
	pdbp := vpostgres.NewDBProvider()
	fail(write(ctx,
		func() (stores, error) {
			var s stores
			var err error
			if s.kvs, err = vpostgres.NewPersistence(ctx, pcp, pdbp, "", ipostgres.NewKeyValueStore); err != nil {
				return s, err
			}
			if s.bind, err = vpostgres.NewPersistence(ctx, pcp, pdbp, "", idpostgres.NewBindingStore, "default"); err != nil {
				return s, err
			}
			if s.sign, err = vpostgres.NewPersistence(ctx, pcp, pdbp, "", idpostgres.NewSignerInfoStore, "default"); err != nil {
				return s, err
			}
			if s.aud, err = vpostgres.NewPersistence(ctx, pcp, pdbp, "", idpostgres.NewAuditInfoStore, "default"); err != nil {
				return s, err
			}
			if s.etx, err = vpostgres.NewPersistence(ctx, pcp, pdbp, "", postgres.NewEndorseTxStore, "default"); err != nil {
				return s, err
			}
			if s.meta, err = vpostgres.NewPersistence(ctx, pcp, pdbp, "", postgres.NewMetadataStore, "default"); err != nil {
				return s, err
			}
			if s.env, err = vpostgres.NewPersistence(ctx, pcp, pdbp, "", postgres.NewEnvelopeStore, "default"); err != nil {
				return s, err
			}
			s.vault, err = vpostgres.NewPersistence(ctx, pcp, pdbp, "", postgres.NewVaultStore, network, channel)
			return s, err
		}))
	pg, err := sql.Open("pgx", ds)
	fail(err)
	dump, err := dumpPostgres(ctx, pg)
	fail(err)
	raw, err := json.MarshalIndent(dump, "", "  ")
	fail(err)
	fail(os.WriteFile(filepath.Join(out, "fsc.postgres.json"), append(raw, '\n'), 0o644))
}

// stores holds one store of every FSC store type.
type stores struct {
	kvs interface {
		SetState(context.Context, string, string, []byte) error
	}
	bind interface {
		PutBindings(context.Context, view.Identity, ...view.Identity) error
	}
	sign interface {
		PutSigner(context.Context, view.Identity) error
	}
	aud interface {
		PutAuditInfo(context.Context, view.Identity, []byte) error
	}
	etx interface {
		PutEndorseTx(context.Context, string, []byte) error
	}
	meta interface {
		PutMetadata(context.Context, string, []byte) error
	}
	env interface {
		PutEnvelope(context.Context, string, []byte) error
	}
	vault interface{ Close() error } // written by storeVault
}

// write opens the stores and writes the fixture rows the test reads back.
func write(ctx context.Context, open func() (stores, error)) error {
	s, err := open()
	if err != nil {
		return err
	}
	for _, ns := range []string{"ns-a", "ns-b"} {
		if err := s.kvs.SetState(ctx, ns, "k1", []byte("kvs-"+ns)); err != nil {
			return err
		}
	}
	if err := s.bind.PutBindings(ctx, view.Identity("long-term"), view.Identity("ephemeral")); err != nil {
		return err
	}
	if err := s.sign.PutSigner(ctx, view.Identity("signer")); err != nil {
		return err
	}
	if err := s.aud.PutAuditInfo(ctx, view.Identity("audited"), []byte("audit-info")); err != nil {
		return err
	}
	if err := s.etx.PutEndorseTx(ctx, "etx-key", []byte("etx")); err != nil {
		return err
	}
	if err := s.meta.PutMetadata(ctx, "meta-key", []byte("meta")); err != nil {
		return err
	}
	if err := s.env.PutEnvelope(ctx, "env-key", []byte("env")); err != nil {
		return err
	}
	if err := storeVault(ctx, s.vault, "tx1", "ns", vaultKeys); err != nil {
		return err
	}
	// Every store shares one pool per data source; closing the vault closes it.
	return s.vault.Close()
}

// storeVault writes keys into namespace ns as transaction txID with the vault's
// Store, through reflection: Store takes (ctx, txIDs, writes, metaWrites) up to
// v0.29 and (ctx, ...TxWrites) from v0.30, and the package that defines Writes
// moved in v0.32. generate.go must build against every release, so it takes the
// Writes type, a map[Namespace]map[PKey]VaultValue, from Store's signature.
func storeVault(ctx context.Context, vault any, txID, ns string, keys []string) error {
	store := reflect.ValueOf(vault).MethodByName("Store")
	t := store.Type()
	var tx reflect.Value
	var writesType reflect.Type
	if t.IsVariadic() {
		tx = reflect.New(t.In(1).Elem()).Elem()
		writesType = tx.FieldByName("Writes").Type()
	} else {
		writesType = t.In(2)
	}
	nsWrites := reflect.MakeMap(writesType.Elem())
	for _, k := range keys {
		v := reflect.New(writesType.Elem().Elem()).Elem()
		v.FieldByName("Raw").SetBytes([]byte("val-" + strings.ToValidUTF8(k, "?")))
		v.FieldByName("Version").SetBytes([]byte("v1"))
		nsWrites.SetMapIndex(reflect.ValueOf(k), v)
	}
	writes := reflect.MakeMap(writesType)
	writes.SetMapIndex(reflect.ValueOf(ns), nsWrites)

	args := []reflect.Value{reflect.ValueOf(ctx)}
	if t.IsVariadic() {
		tx.FieldByName("TxID").SetString(txID)
		tx.FieldByName("Writes").Set(writes)
		args = append(args, tx)
	} else {
		args = append(args, reflect.ValueOf([]string{txID}), writes, reflect.Zero(t.In(3)))
	}
	err, _ := store.Call(args)[0].Interface().(error)
	return err
}

// pgTable is the layout and the rows of one Postgres table. Values are hex
// encoded; a nil value is SQL NULL.
type pgTable struct {
	Columns     []pgColumn  `json:"columns"`
	Constraints []string    `json:"constraints"`
	Indexes     []string    `json:"indexes"`
	Rows        [][]*string `json:"rows"`
}

type pgColumn struct {
	Name    string  `json:"name"`
	Type    string  `json:"type"`
	NotNull bool    `json:"notNull"`
	Default *string `json:"default"`
}

// dumpPostgres returns every table of the public schema, keyed by name.
func dumpPostgres(ctx context.Context, db *sql.DB) (map[string]*pgTable, error) {
	tables := map[string]*pgTable{}
	rows, err := db.QueryContext(ctx, `
		SELECT c.relname, a.attname, format_type(a.atttypid, a.atttypmod), a.attnotnull, pg_get_expr(d.adbin, d.adrelid)
		FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped
		LEFT JOIN pg_attrdef d ON d.adrelid = c.oid AND d.adnum = a.attnum
		WHERE n.nspname = 'public' AND c.relkind = 'r'
		ORDER BY c.relname, a.attnum`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var table string
		var col pgColumn
		if err := rows.Scan(&table, &col.Name, &col.Type, &col.NotNull, &col.Default); err != nil {
			return nil, err
		}
		if tables[table] == nil {
			tables[table] = &pgTable{}
		}
		tables[table].Columns = append(tables[table].Columns, col)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	for name, t := range tables {
		if t.Constraints, err = queryStrings(ctx, db, "SELECT pg_get_constraintdef(oid) FROM pg_constraint WHERE conrelid = $1::regclass ORDER BY contype, conname", name); err != nil {
			return nil, err
		}
		if t.Indexes, err = queryStrings(ctx, db, "SELECT indexdef FROM pg_indexes WHERE schemaname = 'public' AND tablename = $1 AND indexname NOT IN (SELECT conname FROM pg_constraint) ORDER BY indexname", name); err != nil {
			return nil, err
		}
		cols := make([]string, len(t.Columns))
		for i, c := range t.Columns {
			cols[i] = "encode(convert_to(" + c.Name + "::text, 'UTF8'), 'hex')"
			if strings.HasPrefix(c.Type, "bytea") {
				cols[i] = "encode(" + c.Name + ", 'hex')"
			}
		}
		order := make([]string, len(cols))
		for i := range cols {
			order[i] = fmt.Sprint(i + 1)
		}
		r, err := db.QueryContext(ctx, "SELECT "+strings.Join(cols, ", ")+" FROM "+name+" ORDER BY "+strings.Join(order, ", ")) //nolint:gosec // generator, fixed table names
		if err != nil {
			return nil, err
		}
		for r.Next() {
			vals := make([]*string, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := r.Scan(ptrs...); err != nil {
				return nil, err
			}
			t.Rows = append(t.Rows, vals)
		}
		if err := r.Close(); err != nil {
			return nil, err
		}
	}
	return tables, nil
}

func queryStrings(ctx context.Context, db *sql.DB, q, arg string) ([]string, error) {
	rows, err := db.QueryContext(ctx, q, arg)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func fail(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
