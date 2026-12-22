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
	out, writerDir := os.Args[1], os.Args[2]
	writerArgs := append(os.Args[4:], "")
	ctx := context.Background()

	terminate, ds, err := postgrestest.StartPostgres(ctx, postgrestest.ConfigFromEnv(), nil)
	fail(err)
	defer terminate()

	writerArgs[len(writerArgs)-1] = ds
	cmd := exec.CommandContext(ctx, os.Args[3], writerArgs...) //nolint:gosec // invoked by generate.sh with fixed go run arguments
	cmd.Dir = writerDir
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	fail(cmd.Run())

	pg, err := sql.Open("pgx", ds)
	fail(err)
	defer func() { _ = pg.Close() }()

	dump, err := migratetest.DumpPostgres(ctx, pg)
	fail(err)
	raw, err := json.MarshalIndent(dump, "", "  ")
	fail(err)
	fail(os.WriteFile(filepath.Join(out, "fsc.postgres.json"), append(raw, '\n'), 0o644)) //nolint:gosec // fixture file committed to git
}

func fail(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
