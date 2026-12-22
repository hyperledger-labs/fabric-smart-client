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
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/migrate/migratetest"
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
	dump, err := migratetest.DumpPostgres(ctx, pg)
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
		PutData(context.Context, string, []byte) error
	}
	meta interface {
		PutData(context.Context, string, []byte) error
	}
	env interface {
		PutData(context.Context, string, []byte) error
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
	if err := s.etx.PutData(ctx, "etx-key", []byte("etx")); err != nil {
		return err
	}
	if err := s.meta.PutData(ctx, "meta-key", []byte("meta")); err != nil {
		return err
	}
	if err := s.env.PutData(ctx, "env-key", []byte("env")); err != nil {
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

func fail(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
