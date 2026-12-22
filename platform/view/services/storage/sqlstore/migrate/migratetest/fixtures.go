/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package migratetest

import (
	"bufio"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// releaseDirRe matches the name of a release's fixture directory.
var releaseDirRe = regexp.MustCompile(`^v\d+\.\d+\.\d+$`)

// Dump is the layout and the rows of the tables of a Postgres database's public
// schema, keyed by table name. It is the JSON form of a Postgres fixture.
type Dump map[string]*Table

// Table is the layout and the rows of one table. Values in Rows are hex encoded;
// a nil value is SQL NULL. Triggers are the table's triggers and Functions the
// functions they call; both are left out of the JSON when there are none.
type Table struct {
	Columns     []Column    `json:"columns"`
	Constraints []string    `json:"constraints"`
	Indexes     []string    `json:"indexes"`
	Functions   []string    `json:"functions,omitempty"`
	Triggers    []string    `json:"triggers,omitempty"`
	Rows        [][]*string `json:"rows"`
}

// Column is one column of a Table. An identity column is recorded without its
// identity, as a plain column.
type Column struct {
	Name    string  `json:"name"`
	Type    string  `json:"type"`
	NotNull bool    `json:"notNull"`
	Default *string `json:"default"`
}

// DumpPostgres returns the layout and the rows of every table of the public schema
// of db, with each table's triggers and the functions they call.
func DumpPostgres(ctx context.Context, db *sql.DB) (Dump, error) {
	tables, err := queryColumns(ctx, db)
	if err != nil {
		return nil, err
	}
	for name, t := range tables {
		if t.Constraints, err = queryStrings(ctx, db, "SELECT pg_get_constraintdef(oid) FROM pg_constraint WHERE conrelid = $1::regclass AND contype <> 't' ORDER BY contype, conname", name); err != nil {
			return nil, err
		}
		if t.Indexes, err = queryStrings(ctx, db, "SELECT indexdef FROM pg_indexes WHERE schemaname = 'public' AND tablename = $1 AND indexname NOT IN (SELECT conname FROM pg_constraint) ORDER BY indexname", name); err != nil {
			return nil, err
		}
		if t.Functions, err = queryStrings(ctx, db, "SELECT DISTINCT pg_get_functiondef(p.oid) FROM pg_trigger tg JOIN pg_proc p ON p.oid = tg.tgfoid WHERE NOT tg.tgisinternal AND tg.tgrelid = $1::regclass ORDER BY 1", name); err != nil {
			return nil, err
		}
		if t.Triggers, err = queryStrings(ctx, db, "SELECT pg_get_triggerdef(oid) FROM pg_trigger WHERE NOT tgisinternal AND tgrelid = $1::regclass ORDER BY tgname", name); err != nil {
			return nil, err
		}
		// Values are selected as hex: bytea directly, other types through their text form.
		sel := make([]string, len(t.Columns))
		for i, c := range t.Columns {
			sel[i] = "encode(convert_to(" + c.Name + "::text, 'UTF8'), 'hex')"
			if strings.HasPrefix(c.Type, "bytea") {
				sel[i] = "encode(" + c.Name + ", 'hex')"
			}
		}
		if t.Rows, err = queryTableRows(ctx, db, name, sel); err != nil {
			return nil, err
		}
	}
	return tables, nil
}

// queryColumns returns the public tables of db with their columns, and no other layout.
func queryColumns(ctx context.Context, db *sql.DB) (Dump, error) {
	tables := Dump{}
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
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var table string
		var col Column
		if err := rows.Scan(&table, &col.Name, &col.Type, &col.NotNull, &col.Default); err != nil {
			return nil, err
		}
		if tables[table] == nil {
			tables[table] = &Table{}
		}
		tables[table].Columns = append(tables[table].Columns, col)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return tables, nil
}

// queryTableRows returns the rows of table name, one expression of sel per column, ordered
// by all of them.
func queryTableRows(ctx context.Context, db *sql.DB, name string, sel []string) ([][]*string, error) {
	order := make([]string, len(sel))
	for i := range sel {
		order[i] = strconv.Itoa(i + 1)
	}
	rows, err := db.QueryContext(ctx, "SELECT "+strings.Join(sel, ", ")+" FROM "+name+" ORDER BY "+strings.Join(order, ", ")) //nolint:gosec // table and column names come from the catalog
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out [][]*string
	for rows.Next() {
		vals := make([]*string, len(sel))
		ptrs := make([]any, len(vals))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		out = append(out, vals)
	}
	return out, rows.Err()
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

// RestorePostgres creates the tables of dump in db with their columns, constraints
// and indexes, and inserts their rows. It adds the foreign keys after all rows, so
// the order of the tables does not matter, and then creates the functions and
// triggers, so that no trigger runs on the restored rows. db must be empty of those
// tables.
func RestorePostgres(tb testing.TB, db *sql.DB, dump Dump) {
	tb.Helper()
	ctx := tb.Context()
	names := slices.Sorted(maps.Keys(dump))
	exec := func(q string, args ...any) {
		tb.Helper()
		if _, err := db.ExecContext(ctx, q, args...); err != nil { //nolint:gosec // q is built from the checked dump
			tb.Fatalf("restoring [%s]: %v", q, err)
		}
	}
	for _, name := range names {
		table := dump[name]
		defs := make([]string, 0, len(table.Columns)+len(table.Constraints))
		for _, c := range table.Columns {
			def := c.Name + " " + c.Type
			if seq, ok := sequenceOf(c.Default); ok {
				exec("CREATE SEQUENCE " + seq)
			}
			if c.Default != nil {
				def += " DEFAULT " + *c.Default
			}
			if c.NotNull {
				def += " NOT NULL"
			}
			defs = append(defs, def)
		}
		for _, con := range table.Constraints {
			if !strings.HasPrefix(con, "FOREIGN KEY") {
				defs = append(defs, con)
			}
		}
		exec("CREATE TABLE " + name + " (" + strings.Join(defs, ", ") + ")")
		for _, idx := range table.Indexes {
			exec(idx)
		}
		for _, row := range table.Rows {
			cols := make([]string, len(row))
			vals := make([]string, len(row))
			args := make([]any, 0, len(row))
			for i, v := range row {
				c := table.Columns[i]
				cols[i] = c.Name
				if v == nil {
					vals[i] = "NULL"
					continue
				}
				args = append(args, *v)
				p := "$" + strconv.Itoa(len(args))
				if strings.HasPrefix(c.Type, "bytea") {
					vals[i] = "decode(" + p + ", 'hex')"
				} else {
					vals[i] = "convert_from(decode(" + p + ", 'hex'), 'UTF8')::" + c.Type
				}
			}
			exec("INSERT INTO "+name+" ("+strings.Join(cols, ", ")+") VALUES ("+strings.Join(vals, ", ")+")", args...) //nolint:gosec // names come from the checked dump
		}
	}
	// A foreign key may point to a table restored later, so they come after all rows.
	for _, name := range names {
		for _, con := range dump[name].Constraints {
			if strings.HasPrefix(con, "FOREIGN KEY") {
				exec("ALTER TABLE " + name + " ADD " + con)
			}
		}
	}
	// SERIAL columns keep counting after the restored rows. The sequence is named by
	// the column default: pg_get_serial_sequence finds nothing, as the restored
	// sequences are not owned by their columns.
	for _, name := range names {
		for _, c := range dump[name].Columns {
			seq, ok := sequenceOf(c.Default)
			if !ok {
				continue
			}
			exec("SELECT setval($1::regclass, COALESCE(MAX("+c.Name+"), 1), MAX("+c.Name+") IS NOT NULL) FROM "+name, seq) //nolint:gosec // names come from the checked dump
		}
	}
	// Functions and triggers come last: a trigger must not run on the rows above.
	// Functions are created with CREATE OR REPLACE, so one shared by two tables is
	// created twice without harm.
	for _, name := range names {
		for _, f := range dump[name].Functions {
			exec(f)
		}
	}
	for _, name := range names {
		for _, tg := range dump[name].Triggers {
			exec(tg)
		}
	}
}

// sequenceOf returns the sequence a nextval('seq'::regclass) default reads.
func sequenceOf(def *string) (string, bool) {
	if def == nil {
		return "", false
	}
	seq, ok := strings.CutPrefix(*def, "nextval('")
	if !ok {
		return "", false
	}
	seq, _, ok = strings.Cut(seq, "'")
	return seq, ok
}

// FixtureVersions returns the releases with a fixture directory in dir: the
// subdirectories named vX.Y.Z.
func FixtureVersions(tb testing.TB, dir string) []string {
	tb.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		tb.Fatalf("reading fixture directory [%s]: %v", dir, err)
	}
	var versions []string
	for _, e := range entries {
		if e.IsDir() && releaseDirRe.MatchString(e.Name()) {
			versions = append(versions, e.Name())
		}
	}
	return versions
}

// ReadFixture returns the content of file in the fixture directory dir, after
// checking it against the directory's SHA256SUMS.
func ReadFixture(tb testing.TB, dir, file string) []byte {
	tb.Helper()
	sums, err := os.Open(filepath.Join(dir, "SHA256SUMS"))
	if err != nil {
		tb.Fatalf("opening SHA256SUMS in [%s]: %v", dir, err)
	}
	defer func() { _ = sums.Close() }()
	want := map[string]string{}
	s := bufio.NewScanner(sums)
	for s.Scan() {
		sum, name, ok := strings.Cut(s.Text(), "  ")
		if !ok {
			tb.Fatalf("malformed SHA256SUMS line [%s]", s.Text())
		}
		want[name] = sum
	}
	if err := s.Err(); err != nil {
		tb.Fatalf("reading SHA256SUMS in [%s]: %v", dir, err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, file))
	if err != nil {
		tb.Fatalf("reading [%s/%s]: %v", dir, file, err)
	}
	got := sha256.Sum256(raw)
	if want[file] != hex.EncodeToString(got[:]) {
		tb.Fatalf("%s/%s does not match SHA256SUMS; regenerate it with its generator", dir, file)
	}
	return raw
}
