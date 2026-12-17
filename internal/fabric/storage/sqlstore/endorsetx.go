/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlstore

import (
	"context"
	"database/sql"
	"encoding/json"

	"google.golang.org/protobuf/proto"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/fabricpb"
	isqlstore "github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/sqlstore"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	vsqlstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/migrate"
)

// NewEndorseTxStore returns an endorsement-transaction store over table, reading
// through readDB and writing through writeDB. Its queries use $N placeholders,
// which both SQLite and Postgres accept.
func NewEndorseTxStore(writeDB vsqlstore.WriteDB, readDB *sql.DB, table string, errorWrapper vstore.SQLErrorWrapper, timeout vsqlstore.QueryTimeout) *EndorseTxStore {
	return &EndorseTxStore{p: isqlstore.NewSimpleKeyDataStore(writeDB, readDB, table, errorWrapper, timeout)}
}

// envelopeStep is the contract step after which the store holds transactions as envelopes.
const envelopeStep = 2

// platformStep is the contract step that renames the platform of stored transactions to the
// platform's current name, except Fabric's.
const platformStep = 3

// retiredChaguarName is the name of the Chaguar platform up to v0.31. v0.32's step 3 renames it
// to "chaguar"; this binary reads it as an unknown platform, so its step 3 refuses a store that
// still holds it.
const retiredChaguarName = "fabricx"

// fabricStep is the contract step that renames Fabric's alias "generic" to "fabric".
const fabricStep = 4

// EnvelopePageSize is the number of rows the envelope and platform steps read and rewrite at a
// time.
const EnvelopePageSize = 1000

// EndorseTxStore is a write-once store of endorsed transactions by key. It stores a transaction
// as a protobuf TransactionEnvelope (see [fabricpb.EnvelopeFromJSON]) and opens only once its
// contract step 2 has run. Readers also accept the JSON transactions stored before the step
// and those that do not convert.
type EndorseTxStore struct {
	p *isqlstore.SimpleKeyDataStore
}

// GetData returns the data stored under key, or nil if key has none.
func (s *EndorseTxStore) GetData(ctx context.Context, key string) ([]byte, error) {
	return s.p.GetData(ctx, key)
}

// ExistData reports whether key has a value.
func (s *EndorseTxStore) ExistData(ctx context.Context, key string) (bool, error) {
	return s.p.ExistData(ctx, key)
}

// PutData stores data under key. JSON that converts to an envelope (see [toEnvelope]) is
// stored as that envelope, the same bytes the contract step writes for it; any other data,
// including JSON that does not tell its platform, is stored as given. Writing the value already
// stored under key returns nil; writing different bytes returns an error wrapping
// [vstore.ErrConflict] and keeps the stored value. A row an older release stored may hold the
// JSON of a transaction offered now as an envelope: callers that can receive a transaction
// twice compare the records on conflict.
func (s *EndorseTxStore) PutData(ctx context.Context, key string, data []byte) error {
	if env, err := toEnvelope(data); err == nil {
		data = env
	}
	return s.p.PutDataStrict(ctx, key, data)
}

// errRoundTrip is returned by toEnvelope for JSON whose envelope reads back as a different
// transaction.
var errRoundTrip = errors.New("the envelope does not read back as the same transaction")

// toEnvelope returns the envelope of data if data is JSON (first byte '{') that
// fabricpb.EnvelopeFromJSON converts and whose envelope fabricpb.JSONFromEnvelope reads back as the
// same transaction (see fabricpb.SameTransactionJSON), so that no transaction is replaced by an
// envelope its readers refuse or read differently, and an error otherwise. The conversion is
// deterministic: the same JSON always gives the same envelope.
//
// The store holds the transactions of every network of the node, so it cannot tell the
// platform of a transaction that is not wrapped in a Fabric SerializedTransaction and carries
// no channel key; such a transaction fails with fabricpb.ErrNoChannelKey and stays JSON. A
// transaction of a platform whose format the binary does not register fails with
// fabricpb.ErrNoFormat and stays JSON too.
func toEnvelope(data []byte) ([]byte, error) {
	if len(data) == 0 || data[0] != '{' {
		return nil, errors.New("not JSON")
	}
	env, err := fabricpb.EnvelopeFromJSON(data)
	if err != nil {
		return nil, err
	}
	back, err := fabricpb.JSONFromEnvelope(env)
	if err != nil {
		return nil, err
	}
	if !fabricpb.SameTransactionJSON(data, back) {
		return nil, errRoundTrip
	}
	return env, nil
}

func (s *EndorseTxStore) CreateSchema(ctx context.Context) error {
	return s.p.CreateSchema(ctx)
}

// StoreName returns the table name; it identifies the store in the versions table.
func (s *EndorseTxStore) StoreName() string { return s.p.StoreName() }

// Steps returns the store's schema steps. Step 1 creates the table if it does not exist. Step 2, a
// required contract step, rewrites every JSON transaction that converts (see [toEnvelope]) as its
// envelope; binaries that read only JSON refuse the store afterwards, and this binary refuses it
// before. Steps 3 and 4 are contract steps; they rename the platform of stored transactions
// that name it by an alias to its current name (see [EndorseTxStore.toCanonicalPlatforms]).
// Step 3, of v0.32, leaves Fabric's names as they are, as v0.32 writes "generic"; step 4
// renames "generic" to "fabric" and any other alias too. They are contract steps so that each
// runs only once no binary that writes the old name opens the store, and leaves no row with it
// behind. Step 3 is required: this binary refuses the store before it, as it does not read
// "fabricx", the name step 3 of v0.32 renames, and its own step 3 fails on a row that still names
// it (see [EndorseTxStore.platformStep]). Step 4 is not required: this binary reads both
// "generic" and "fabric" before and after it.
func (s *EndorseTxStore) Steps() []migrate.Step {
	return append(s.p.Steps(), migrate.Step{
		Version:  envelopeStep,
		Name:     "transactions as envelopes",
		Go:       s.toEnvelopes,
		Contract: true,
		Required: true,
	}, migrate.Step{
		Version:  platformStep,
		Name:     "platforms by their current names",
		Go:       s.platformStep,
		Contract: true,
		Required: true,
	}, migrate.Step{
		Version: fabricStep,
		Name:    "Fabric by its current name",
		Go: func(ctx context.Context, q migrate.Execer) error {
			return s.toCanonicalPlatforms(ctx, q, fabricpb.CanonicalPlatform)
		},
		Contract: true,
	})
}

// envelopeRow is a row of the endorse-tx table.
type envelopeRow struct {
	key  string
	data []byte
}

// toEnvelopes rewrites every JSON row of the table as its envelope, in pages of
// EnvelopePageSize rows in key order. Each page is read in full and its rows closed before its
// rows are updated, as a connection runs one statement at a time. Rows that are not JSON stay
// unchanged; JSON rows that do not convert stay unchanged too and are counted in one warning,
// which counts apart the transactions without a channel key and those of a platform without a
// registered format.
// A row is rewritten only if it still holds the bytes the step read, so the step never
// overwrites a value another node wrote after the read (on Postgres the step runs in READ
// COMMITTED without locking the table); such rows are counted separately.
func (s *EndorseTxStore) toEnvelopes(ctx context.Context, q migrate.Execer) error {
	table := s.p.StoreName()
	read, converted, changed, failed, keyless, noFormat := 0, 0, 0, 0, 0, 0
	err := forEachPage(ctx, q, table, func(page []envelopeRow) error {
		for _, r := range page {
			// toEnvelope checks this too; here it keeps non-JSON rows out of the failure count.
			if len(r.data) == 0 || r.data[0] != '{' {
				continue
			}
			env, err := toEnvelope(r.data)
			if errors.Is(err, fabricpb.ErrNoChannelKey) {
				keyless++
				continue
			}
			if errors.Is(err, fabricpb.ErrNoFormat) {
				noFormat++
				continue
			}
			if err != nil {
				failed++
				continue
			}
			ok, err := replaceIfSame(ctx, q, table, r, env)
			if err != nil {
				return err
			}
			if !ok {
				changed++
				continue
			}
			converted++
		}
		read += len(page)
		logger.Infof("store [%s]: read %d row(s), rewrote %d as envelopes, %d changed meanwhile and left as is, so far", table, read, converted, changed)
		return nil
	})
	if err != nil {
		return err
	}
	if failed > 0 || keyless > 0 || noFormat > 0 {
		logger.Warnf("store [%s]: %d JSON transaction(s) stay JSON: %d with no channel key, %d with no format registered for their platform, %d that do not convert to an envelope", table, failed+keyless+noFormat, keyless, noFormat, failed)
	}
	logger.Infof("store [%s]: rewrote %d transaction(s) as envelopes; %d changed meanwhile and were left as is", table, converted, changed)
	return nil
}

// platformStep is step 3: it fails if a stored transaction names the retired platform
// "fabricx", which this binary does not rename, and renames platforms as v0.32 did otherwise
// (see v032Platform). Rows of a platform this binary has no format for, such as "chaguar" in a
// binary without the Chaguar platform, do not fail it.
func (s *EndorseTxStore) platformStep(ctx context.Context, q migrate.Execer) error {
	retired := 0
	err := forEachPage(ctx, q, s.p.StoreName(), func(page []envelopeRow) error {
		for _, r := range page {
			// withPlatform only reads here: the rename keeps every name.
			withPlatform(r.data, func(p string) string {
				if p == retiredChaguarName {
					retired++
				}
				return p
			})
		}
		return nil
	})
	if err != nil {
		return err
	}
	if retired > 0 {
		return errors.Errorf("%d transaction(s) name the retired platform [%s]; run node migrate --contract with v0.32.0 first", retired, retiredChaguarName)
	}
	return s.toCanonicalPlatforms(ctx, q, v032Platform)
}

// v032Platform is the name step 3 renames platform to, as v0.32 released the step: the
// platform's current name (fabricpb.CanonicalPlatform), except that Fabric's names stay as they
// are. A released step must not change what it does to the rows of its release, and v0.32 rows
// name Fabric "generic".
func v032Platform(platform string) string {
	if p := fabricpb.CanonicalPlatform(platform); p != fabricpb.Platform {
		return p
	}
	return platform
}

// toCanonicalPlatforms renames the platform of every stored transaction to rename of it: the
// platform field of an envelope, and the platform of the top-level channel key of a JSON
// transaction, which step 2 leaves as JSON when it does not convert. It reads and rewrites as
// toEnvelopes does, in pages, and only rows that still hold the bytes it read; the other fields
// of a row keep their values. Other rows, and rows that do not decode, stay unchanged. A binary
// without a platform's alias registered leaves the platform's rows as they are.
func (s *EndorseTxStore) toCanonicalPlatforms(ctx context.Context, q migrate.Execer, rename func(string) string) error {
	table := s.p.StoreName()
	read, renamed, changed := 0, 0, 0
	err := forEachPage(ctx, q, table, func(page []envelopeRow) error {
		for _, r := range page {
			data, ok := withPlatform(r.data, rename)
			if !ok {
				continue
			}
			ok, err := replaceIfSame(ctx, q, table, r, data)
			if err != nil {
				return err
			}
			if !ok {
				changed++
				continue
			}
			renamed++
		}
		read += len(page)
		logger.Infof("store [%s]: read %d row(s), renamed the platform of %d, %d changed meanwhile and left as is, so far", table, read, renamed, changed)
		return nil
	})
	if err != nil {
		return err
	}
	logger.Infof("store [%s]: renamed the platform of %d transaction(s) to its current name; %d changed meanwhile and were left as is", table, renamed, changed)
	return nil
}

// withPlatform returns data, a stored transaction, with its platform renamed to rename of it,
// and false if rename leaves the platform as it is or data does not decode. An envelope (first
// byte 0x0a) is marshaled again deterministically, keeping its other fields and unknown ones. A JSON object (first byte '{') keeps the values of its other members;
// it is encoded again by encoding/json, compact, with its members in key order and HTML
// characters in strings escaped, so its bytes change beyond the platform.
func withPlatform(data []byte, rename func(string) string) ([]byte, bool) {
	if len(data) == 0 {
		return nil, false
	}
	switch data[0] {
	case 0x0a:
		env := &fabricpb.TransactionEnvelope{}
		if proto.Unmarshal(data, env) != nil {
			return nil, false
		}
		p := rename(env.GetPlatform())
		if p == env.GetPlatform() {
			return nil, false
		}
		env.Platform = p
		out, err := proto.MarshalOptions{Deterministic: true}.Marshal(env)
		return out, err == nil
	case '{':
		var tx map[string]json.RawMessage
		if json.Unmarshal(data, &tx) != nil || tx["Key"] == nil {
			return nil, false
		}
		var key driver.ChannelKey
		if json.Unmarshal(tx["Key"], &key) != nil {
			return nil, false
		}
		p := rename(key.Platform)
		if p == key.Platform {
			return nil, false
		}
		key.Platform = p
		raw, err := json.Marshal(&key)
		if err != nil {
			return nil, false
		}
		tx["Key"] = raw
		out, err := json.Marshal(tx)
		return out, err == nil
	}
	return nil, false
}

// forEachPage calls f with the rows of table in pages of EnvelopePageSize rows in key order.
// Each page is read in full and its rows closed before f runs, as a connection runs one
// statement at a time.
func forEachPage(ctx context.Context, q migrate.Execer, table string, f func([]envelopeRow) error) error {
	// The first page has no lower bound, so that a row with the empty key is read too.
	query, args := "SELECT key, data FROM "+table+" ORDER BY key LIMIT $1", []any{EnvelopePageSize} //nolint:gosec // table name comes from configuration
	for {
		page, err := readPage(ctx, q, query, args...)
		if err != nil {
			return errors.Wrapf(err, "failed reading [%s]", table)
		}
		if err := f(page); err != nil {
			return err
		}
		if len(page) < EnvelopePageSize {
			return nil
		}
		query, args = "SELECT key, data FROM "+table+" WHERE key > $1 ORDER BY key LIMIT $2", []any{page[len(page)-1].key, EnvelopePageSize} //nolint:gosec // table name comes from configuration
	}
}

// replaceIfSame writes data under r's key if the row still holds r.data, and reports false if
// it no longer does: the steps never overwrite a value another node wrote after they read it
// (on Postgres they run in READ COMMITTED without locking the table).
func replaceIfSame(ctx context.Context, q migrate.Execer, table string, r envelopeRow, data []byte) (bool, error) {
	res, err := q.ExecContext(ctx, "UPDATE "+table+" SET data = $1 WHERE key = $2 AND data = $3", data, r.key, r.data) //nolint:gosec // table name comes from configuration
	if err != nil {
		return false, errors.Wrapf(err, "failed rewriting key [%s] in [%s]", r.key, table)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, errors.Wrapf(err, "failed rewriting key [%s] in [%s]", r.key, table)
	}
	return n > 0, nil
}

// readPage runs query and returns all its rows, closed.
func readPage(ctx context.Context, q migrate.Execer, query string, args ...any) ([]envelopeRow, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var page []envelopeRow
	for rows.Next() {
		var r envelopeRow
		if err := rows.Scan(&r.key, &r.data); err != nil {
			return nil, err
		}
		page = append(page, r)
	}
	return page, rows.Err()
}
