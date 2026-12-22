//go:build ignore

/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// dump starts a Postgres container, runs a release's fixture writer against it,
// and writes the resulting database layout and rows to <output dir>/fsc.postgres.json
// using HEAD's migratetest.DumpPostgres. generate.sh runs it; see README.md.
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/migrate/migratetest"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/postgres/postgrestest"
)

func main() {
	if len(os.Args) < 4 {
		fail(errors.New("usage: dump <output dir> <writer dir> <writer cmd> [args...]"))
	}
	fail(run(context.Background(), os.Args[1], os.Args[2], os.Args[3], os.Args[4:]))
}

// run starts Postgres, runs the writer in writerDir with the data source as its last
// argument, and writes the dump of the database to out/fsc.postgres.json. It removes
// the container on every return.
func run(ctx context.Context, out, writerDir, writer string, args []string) error {
	terminate, ds, err := postgrestest.StartPostgres(ctx, postgrestest.ConfigFromEnv(), nil)
	if err != nil {
		return err
	}
	defer terminate()

	cmd := exec.CommandContext(ctx, writer, append(args, ds)...) //nolint:gosec // invoked by generate.sh with fixed go run arguments
	cmd.Dir = writerDir
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return errors.Wrap(err, "running the fixture writer")
	}

	pg, err := sql.Open("pgx", ds)
	if err != nil {
		return err
	}
	defer func() { _ = pg.Close() }()
	dump, err := migratetest.DumpPostgres(ctx, pg)
	if err != nil {
		return errors.Wrap(err, "dumping Postgres")
	}
	raw, err := json.MarshalIndent(dump, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(out, "fsc.postgres.json"), append(raw, '\n'), 0o644) //nolint:gosec // fixture file committed to git
}

func fail(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
