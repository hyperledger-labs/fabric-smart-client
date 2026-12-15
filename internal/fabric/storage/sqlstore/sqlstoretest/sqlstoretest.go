/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlstoretest

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/gob"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"sort"
	"sync"
	"testing"
	"unicode/utf8"

	pb "github.com/hyperledger/fabric-protos-go-apiv2/peer"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/fabricpb"
	fstore "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/sqlstore"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/collections/iterators"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/migrate"
)

// KeyDataStore is the get/exists/put surface the envelope, endorsement-transaction
// and metadata stores share under their own method names.
type KeyDataStore struct {
	Get    func(context.Context, string) ([]byte, error)
	Exists func(context.Context, string) (bool, error)
	Put    func(context.Context, string, []byte) error
}

// TestKeyDataStore checks s against a real database. A put value is read back
// and an unknown key is absent. A second put under the same key with a
// different value keeps the first value and, when strict, returns an error
// wrapping driver.ErrConflict, or nil otherwise. When strict, putting the
// stored value again returns nil, empty data is refused, and of two concurrent
// puts of different values under one key exactly one succeeds.
func TestKeyDataStore(t *testing.T, s KeyDataStore, strict bool) {
	t.Helper()
	ctx := t.Context()
	// Not valid UTF-8 and containing a NUL, so a column that is not BYTEA rejects it.
	first := []byte{0x00, 0xff, 'f'}

	require.NoError(t, s.Put(ctx, "tx1", first))
	err := s.Put(ctx, "tx1", []byte("second"))
	if strict {
		require.ErrorIs(t, err, vstore.ErrConflict)
		require.NoError(t, s.Put(ctx, "tx1", first), "putting the stored value again is not an error")
	} else {
		require.NoError(t, err, "putting an existing key is not an error")
	}

	got, err := s.Get(ctx, "tx1")
	require.NoError(t, err)
	assert.Equal(t, first, got, "the first put wins")

	exists, err := s.Exists(ctx, "tx1")
	require.NoError(t, err)
	assert.True(t, exists)

	got, err = s.Get(ctx, "unknown")
	require.NoError(t, err)
	assert.Empty(t, got, "an unknown key returns nothing")

	exists, err = s.Exists(ctx, "unknown")
	require.NoError(t, err)
	assert.False(t, exists)

	if !strict {
		return
	}
	require.Error(t, s.Put(ctx, "empty", nil), "a write-once store refuses empty data, which Exists reports as absent")
	exists, err = s.Exists(ctx, "empty")
	require.NoError(t, err)
	assert.False(t, exists)

	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() { errs[i] = s.Put(ctx, "race", []byte{byte(i)}) })
	}
	wg.Wait()
	if errs[0] != nil {
		errs[0], errs[1] = errs[1], errs[0]
	}
	require.NoError(t, errs[0], "one of two concurrent puts succeeds")
	require.ErrorIs(t, errs[1], vstore.ErrConflict, "the other conflicts")
}

// EndorseTxContract is an endorse-tx store on a table that existed before the store was
// versioned, so that its required contract step is pending, with the means to inspect the
// table, run the step and open the store as a node does.
type EndorseTxContract struct {
	// Store reads and writes the table without opening it through Migrate.
	Store KeyDataStore
	// DB writes rows directly into Table, bypassing the store.
	DB    *sql.DB
	Table string
	// Contract runs the store's pending contract step on Store, as node migrate --contract does.
	Contract func() error
	// Open opens the store through the driver's constructor, as a node does.
	Open func() error
	// Step is the Go function of the contract step, for running it on a chosen Execer.
	Step func(context.Context, migrate.Execer) error
	// PlatformStep is the Go function of step 3, which renames platforms to their current names.
	PlatformStep func(context.Context, migrate.Execer) error
	// FabricStep is the Go function of step 4, which renames Fabric's alias "generic" to "fabric".
	FabricStep func(context.Context, migrate.Execer) error
	// MigrateSteps migrates the store as a binary that knows only its first n steps, with opts.
	MigrateSteps func(n int, opts ...migrate.Option) error
	// Concurrent, if set, writes rows from outside the step's transaction while it runs; if
	// nil, such writes go through the step's own transaction, as SQLite has one writer.
	Concurrent *sql.DB
}

// requireContract checks that open refuses a store while its contract steps are pending,
// naming step, the last required one, runs them with contract, and checks that open succeeds
// afterwards.
func requireContract(t *testing.T, open, contract func() error, step int) {
	t.Helper()
	err := open()
	require.ErrorIs(t, err, migrate.ErrContractPending)
	require.ErrorContains(t, err, fmt.Sprintf("step %d [", step))
	require.NoError(t, contract())
	require.NoError(t, open())
}

// insertRows writes rows into c's table directly, as a binary that stored JSON did before the
// contract step.
func insertRows(t *testing.T, c EndorseTxContract, rows map[string][]byte) {
	t.Helper()
	ctx := t.Context()
	tx, err := c.DB.BeginTx(ctx, nil)
	require.NoError(t, err)
	for k, v := range rows {
		_, err := tx.ExecContext(ctx, "INSERT INTO "+c.Table+" (key, data) VALUES ($1, $2)", k, v) //nolint:gosec // test table name
		require.NoError(t, err)
	}
	require.NoError(t, tx.Commit())
}

// EndorseTxJSON returns the JSON of a Fabric transaction in the form fabricpb.JSONFromEnvelope
// gives, so that converting it to an envelope and back yields the same bytes. Odd i carries a
// channel key, even i none. The transient map has several keys, so its order matters to a
// marshaller that is not deterministic.
func EndorseTxJSON(t *testing.T, i int) []byte {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"TTxID": fmt.Sprintf("tx%d", i), "TChannel": "ch", "TNetwork": "net", "RWSet": []byte(fmt.Sprintf("rws%d", i)),
		"TTransient": map[string][]byte{"a": []byte("1"), "b": []byte("2"), "c": []byte("3")},
	})
	require.NoError(t, err)
	wrapper := map[string]any{"Type": int(driver.EndorserTransaction), "Raw": raw}
	if i%2 == 1 {
		wrapper["Key"] = driver.ChannelKey{Platform: "generic", Channel: "ch", GenesisHash: []byte("genesis")}
	}
	raw, err = json.Marshal(wrapper)
	require.NoError(t, err)
	env, err := fabricpb.EnvelopeFromJSON(raw)
	require.NoError(t, err)
	raw, err = fabricpb.JSONFromEnvelope(env)
	require.NoError(t, err)
	return raw
}

// BytesTx has the fields of a Fabric transaction (internal/fabric/transaction.Transaction) in the
// order its Bytes marshals them, so BytesTxJSON gives the bytes Bytes gives without importing
// the transaction core into the store.
type BytesTx struct {
	TCreator           []byte
	TNonce             []byte
	TTxID              string
	TNetwork           string
	TChannel           string
	TChaincode         string
	TChaincodeVersion  string
	TFunction          string
	TParameters        [][]byte
	RWSet              []byte
	TTransient         map[string][]byte
	TProposal          *pb.Proposal
	TSignedProposal    *pb.SignedProposal
	TProposalResponses []*pb.ProposalResponse
}

// BytesTxJSON returns the bytes WrappedTransaction.Bytes gives for tx, a Fabric endorser
// transaction whose channel key cannot be read.
func BytesTxJSON(t *testing.T, tx BytesTx) []byte {
	t.Helper()
	raw, err := json.Marshal(&tx)
	require.NoError(t, err)
	raw, err = json.Marshal(&struct {
		Type driver.TransactionType
		Raw  []byte
	}{driver.EndorserTransaction, raw})
	require.NoError(t, err)
	return raw
}

// UnsignedBytesTx is transaction i as an unsigned Fabric transaction without parameters and
// with an empty read-write set holds it, as Bytes gives it: nil TParameters, an empty RWSet and
// a null TProposal. Odd i has no transient map. The JSON an envelope reads back as differs from
// these bytes in exactly those fields, which the store does not compare.
func UnsignedBytesTx(i int) BytesTx {
	tx := BytesTx{
		TCreator: []byte("creator"), TNonce: fmt.Appendf(nil, "nonce%d", i), TTxID: fmt.Sprintf("btx%d", i),
		TNetwork: "net", TChannel: "ch", TChaincode: "cc", TFunction: "invoke", RWSet: []byte{},
	}
	if i%2 == 0 {
		tx.TTransient = map[string][]byte{"a": []byte("1")}
	}
	return tx
}

// LossyTxJSON is a transaction that converts to an envelope which reads back as a different
// transaction: its parameter that is null reads back as an empty parameter. The store keeps
// it JSON.
func LossyTxJSON(t *testing.T) []byte {
	t.Helper()
	tx := UnsignedBytesTx(0)
	tx.TTxID = "lossy"
	tx.TParameters = [][]byte{[]byte("a"), nil}
	return BytesTxJSON(t, tx)
}

// UnregisteredTxJSON is a transaction with a channel key of a platform without a registered
// transaction format, as a binary without that platform's transaction core reads it. The
// store keeps it JSON.
var UnregisteredTxJSON = []byte(`{"TTxID":"unreg","TChannel":"ch","TTransient":{},"Key":{"platform":"unregistered","channel":"ch","genesisHash":"Z2VuZXNpcw=="}}`)

// KeylessFlatTxJSON is a transaction that is not wrapped in a Fabric SerializedTransaction and
// carries no channel key, as other platforms write them. The store cannot tell its platform, so
// it stays JSON.
var KeylessFlatTxJSON = []byte(`{"TTxID":"flat","TChannel":"ch","TTransient":{}}`)

// withField returns the JSON object raw with field set to v.
func withField(t *testing.T, raw []byte, field string, v any) []byte {
	t.Helper()
	var m map[string]any
	require.NoError(t, json.Unmarshal(raw, &m))
	m[field] = v
	out, err := json.Marshal(m)
	require.NoError(t, err)
	return out
}

// envelopeOf returns the envelope fabricpb.EnvelopeFromJSON gives for raw, checking that a
// second conversion gives the same bytes.
func envelopeOf(t *testing.T, raw []byte) []byte {
	t.Helper()
	env, err := fabricpb.EnvelopeFromJSON(raw)
	require.NoError(t, err)
	again, err := fabricpb.EnvelopeFromJSON(raw)
	require.NoError(t, err)
	require.Equal(t, env, again, "the conversion is deterministic")
	return env
}

// beforeFirstExec is a migrate.Execer that calls before once, ahead of its first ExecContext:
// after a contract step read its first page and before it rewrites any row of it.
type beforeFirstExec struct {
	migrate.Execer
	before func()
}

func (e *beforeFirstExec) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	if e.before != nil {
		before := e.before
		e.before = nil
		before()
	}
	return e.Execer.ExecContext(ctx, query, args...)
}

// runStepWithConcurrentWrite runs step in a transaction on db and, after it read its first
// page and before its first rewrite, runs the UPDATE query with args on concurrent, or on the
// step's transaction if concurrent is nil.
func runStepWithConcurrentWrite(t *testing.T, db, concurrent *sql.DB, step func(context.Context, migrate.Execer) error, query string, args ...any) {
	t.Helper()
	ctx := t.Context()
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	var w migrate.Execer = tx
	if concurrent != nil {
		w = concurrent
	}
	q := &beforeFirstExec{Execer: tx, before: func() {
		res, err := w.ExecContext(ctx, query, args...)
		require.NoError(t, err)
		n, err := res.RowsAffected()
		require.NoError(t, err)
		require.Equal(t, int64(1), n, "the concurrent write hits one row")
	}}
	require.NoError(t, step(ctx, q))
	require.NoError(t, tx.Commit())
}

// TestEndorseTxStepKeepsConcurrentWrite inserts three JSON transactions and runs the contract
// step while another writer replaces the last one after the step read it. That row keeps the
// other writer's bytes; the others are converted. On Postgres, the concurrent write needs its
// own connection, so c.Concurrent requires WriteDB to allow at least 2 open connections.
func TestEndorseTxStepKeepsConcurrentWrite(t *testing.T, c EndorseTxContract) {
	t.Helper()
	ctx := t.Context()
	insertRows(t, c, map[string][]byte{"k1": EndorseTxJSON(t, 0), "k2": EndorseTxJSON(t, 1), "k3": EndorseTxJSON(t, 2)})
	newer := EndorseTxJSON(t, 9)
	runStepWithConcurrentWrite(t, c.DB, c.Concurrent, c.Step,
		"UPDATE "+c.Table+" SET data = $1 WHERE key = $2", newer, "k3")

	for i, k := range []string{"k1", "k2"} {
		got, err := c.Store.Get(ctx, k)
		require.NoError(t, err)
		require.Equal(t, envelopeOf(t, EndorseTxJSON(t, i)), got, "[%s]", k)
	}
	got, err := c.Store.Get(ctx, "k3")
	require.NoError(t, err)
	require.Equal(t, newer, got, "the concurrent write is kept")
}

// TestEndorseTxContractStep fills c's table with 2500 rows, more than two pages of the step,
// every 100th a JSON transaction and the others one non-JSON filler value, plus transactions
// as Transaction.Bytes gives them, a non-transaction value, JSON that is not a transaction
// ({}, an unknown object, a transaction with a field FSC does not know, malformed JSON), a
// transaction without a channel key that does not tell its platform, one of a platform
// without a registered format, one whose envelope reads back as a different transaction, and
// an envelope, and runs the contract step. Every transaction then holds the envelope
// fabricpb.EnvelopeFromJSON gives for it, which reads back as the same transaction (byte for
// byte for the 25 among the 2500); the other rows are unchanged, and writing a transaction's
// JSON again is not a conflict.
func TestEndorseTxContractStep(t *testing.T, c EndorseTxContract) {
	t.Helper()
	ctx := t.Context()
	const n, every = 2500, 100
	// The step reads the filler rows and skips them, so they fill its pages without the cost
	// of converting and checking a transaction each.
	filler := []byte("filler")
	others := map[string][]byte{
		"etx-key": []byte("etx"),
		"bad":     []byte("{not a transaction"),
		"empty":   []byte("{}"),
		"foo":     []byte(`{"foo":1}`),
		"extra":   withField(t, EndorseTxJSON(t, n+2), "Extra", 1),
		"keyless": KeylessFlatTxJSON,
		"unreg":   UnregisteredTxJSON,
		"lossy":   LossyTxJSON(t),
		"env":     envelopeOf(t, EndorseTxJSON(t, n)),
		"":        EndorseTxJSON(t, n+1), // the lowest possible key
	}
	// Transactions as Bytes gives them, not in the form an envelope reads back as.
	const nBytes = 4
	bytesRows := make([][]byte, nBytes)
	for i := range bytesRows {
		bytesRows[i] = BytesTxJSON(t, UnsignedBytesTx(i))
	}
	rows := maps.Clone(others)
	for i := range n {
		if i%every == 0 {
			rows[fmt.Sprintf("k%05d", i)] = EndorseTxJSON(t, i)
		} else {
			rows[fmt.Sprintf("k%05d", i)] = filler
		}
	}
	for i, v := range bytesRows {
		rows[fmt.Sprintf("b%d", i)] = v
	}
	insertRows(t, c, rows)

	requireContract(t, c.Open, c.Contract, 3)

	for i, raw := range bytesRows {
		got, err := c.Store.Get(ctx, fmt.Sprintf("b%d", i))
		require.NoError(t, err)
		require.Equal(t, envelopeOf(t, raw), got, "Bytes row %d is converted", i)
		back, err := fabricpb.JSONFromEnvelope(got)
		require.NoError(t, err)
		require.NotEqual(t, raw, back, "Bytes row %d is not in the form an envelope reads back as", i)
		require.True(t, fabricpb.SameTransactionJSON(raw, back), "Bytes row %d", i)
		require.NoError(t, c.Store.Put(ctx, fmt.Sprintf("b%d", i), raw), "the JSON of a converted Bytes row is the same value")
	}
	for i := 0; i < n; i += every {
		want := EndorseTxJSON(t, i)
		got, err := c.Store.Get(ctx, fmt.Sprintf("k%05d", i))
		require.NoError(t, err)
		require.Equal(t, envelopeOf(t, want), got, "row %d", i)
		back, err := fabricpb.JSONFromEnvelope(got)
		require.NoError(t, err)
		require.Equal(t, want, back, "row %d", i)
	}
	var fillers int
	require.NoError(t, c.DB.QueryRowContext(ctx, "SELECT count(*) FROM "+c.Table+" WHERE data = $1", filler).Scan(&fillers)) //nolint:gosec // test table name
	require.Equal(t, n-n/every, fillers, "the filler rows are unchanged")
	for k, v := range others {
		got, err := c.Store.Get(ctx, k)
		require.NoError(t, err)
		if k == "" {
			assert.Equal(t, envelopeOf(t, v), got, "the lowest key is converted")
			continue
		}
		assert.Equal(t, v, got, "row [%s] is unchanged", k)
	}
	require.NoError(t, c.Store.Put(ctx, "k00100", EndorseTxJSON(t, 100)), "the JSON of a converted row is the same value")
}

// TestEndorseTxWritesAfterContract inserts JSON before c's contract step and writes JSON after
// it. The step converts the JSON inserted before, and writing that JSON again is not a
// conflict; JSON written after is stored as its envelope, and values that are not convertible
// JSON as given.
func TestEndorseTxWritesAfterContract(t *testing.T, c EndorseTxContract) {
	t.Helper()
	ctx := t.Context()
	before := EndorseTxJSON(t, 1)
	insertRows(t, c, map[string][]byte{"before": before})

	requireContract(t, c.Open, c.Contract, 3)

	got, err := c.Store.Get(ctx, "before")
	require.NoError(t, err)
	require.Equal(t, envelopeOf(t, before), got)
	require.NoError(t, c.Store.Put(ctx, "before", before), "the JSON converts to the envelope the step wrote")

	after := EndorseTxJSON(t, 2)
	require.NoError(t, c.Store.Put(ctx, "after", after))
	got, err = c.Store.Get(ctx, "after")
	require.NoError(t, err)
	require.Equal(t, envelopeOf(t, after), got, "JSON is stored as its envelope")

	for k, v := range map[string][]byte{
		"env":     envelopeOf(t, EndorseTxJSON(t, 3)),
		"bad":     []byte("{not a transaction"),
		"etx":     []byte("etx"),
		"empty":   []byte("{}"),
		"foo":     []byte(`{"foo":1}`),
		"keyless": KeylessFlatTxJSON,
	} {
		require.NoError(t, c.Store.Put(ctx, k, v))
		got, err := c.Store.Get(ctx, k)
		require.NoError(t, err)
		require.Equal(t, v, got, "[%s] is stored as given", k)
	}
}

// Platform names TestEndorseTxPlatformStep registers: oldTestPlatform is an alias of
// newTestPlatform.
const (
	oldTestPlatform = "old-test-platform"
	newTestPlatform = "new-test-platform"
)

var registerTestPlatformAlias = sync.OnceFunc(func() { fabricpb.RegisterPlatformAlias(oldTestPlatform, newTestPlatform) })

// platformEnvelope returns the envelope of a transaction of platform, with a payload no format
// needs to read: the step renames the platform only.
func platformEnvelope(t *testing.T, platform, txID string) []byte {
	t.Helper()
	raw, err := proto.MarshalOptions{Deterministic: true}.Marshal(&fabricpb.TransactionEnvelope{
		Platform: platform, ChannelGenesisHash: []byte("genesis"), Channel: "ch", NetworkHint: "net", Payload: []byte(txID),
	})
	require.NoError(t, err)
	return raw
}

// platformTxJSON returns the JSON of a transaction whose top-level channel key names platform.
func platformTxJSON(platform, txID string) []byte {
	return []byte(`{"TTxID":"` + txID + `","TChannel":"ch","TTransient":{},"Key":{"platform":"` + platform + `","channel":"ch","genesisHash":"Z2VuZXNpcw=="}}`)
}

// FirstSteps returns v with only its first n steps, as a binary of an earlier release has it.
func FirstSteps(v migrate.Versioned, n int) migrate.Versioned { return firstSteps{v, n} }

type firstSteps struct {
	migrate.Versioned
	n int
}

func (f firstSteps) Steps() []migrate.Step { return f.Versioned.Steps()[:f.n] }

// TestEndorseTxPlatformContract checks that step 3 is a contract step this binary requires:
// after a binary of the release before v0.32 (steps 1 and 2) ran on the store, this binary
// refuses it, naming step 3; node migrate --contract refuses while the older binary's opener row
// is recorded, and renames the platform once that row is forgotten, after which this binary
// opens the store.
func TestEndorseTxPlatformContract(t *testing.T, c EndorseTxContract) {
	t.Helper()
	registerTestPlatformAlias()
	ctx := t.Context()
	insertRows(t, c, map[string][]byte{"k": platformEnvelope(t, oldTestPlatform, "tx1")})
	require.NoError(t, c.MigrateSteps(2, migrate.WithContract(), migrate.WithNode("previous")))

	err := c.Open()
	require.ErrorIs(t, err, migrate.ErrContractPending, "this binary refuses the store with step 3 pending")
	require.ErrorContains(t, err, "step 3 [platforms by their current names]")

	require.ErrorIs(t, c.Contract(), migrate.ErrOlderOpener, "a binary without the step still opens the store")
	require.NoError(t, c.MigrateSteps(3, migrate.WithContract(), migrate.WithForgetOpeners("previous")))
	got, err := c.Store.Get(ctx, "k")
	require.NoError(t, err)
	require.Equal(t, platformEnvelope(t, newTestPlatform, "tx1"), got)
	require.NoError(t, c.Open())
}

// TestEndorseTxPlatformStepRetiredName checks that step 3, run by this binary, fails on a store
// that holds an envelope or a JSON transaction naming "fabricx", the name of the Chaguar platform
// up to v0.31, and says to run it with v0.32.0; it renames nothing and stays pending. Once those
// rows are gone, a row of a platform without a registered format does not fail it.
func TestEndorseTxPlatformStepRetiredName(t *testing.T, c EndorseTxContract) {
	t.Helper()
	registerTestPlatformAlias()
	ctx := t.Context()
	old := platformEnvelope(t, oldTestPlatform, "tx1")
	insertRows(t, c, map[string][]byte{
		"aliased":      old,
		"fabricx-env":  platformEnvelope(t, "fabricx", "tx2"),
		"fabricx-json": platformTxJSON("fabricx", "tx3"),
	})
	require.NoError(t, c.MigrateSteps(2, migrate.WithContract(), migrate.WithNode("previous")))

	err := c.MigrateSteps(3, migrate.WithContract(), migrate.WithForgetOpeners("previous"))
	require.ErrorContains(t, err, "step 3 [platforms by their current names]")
	require.ErrorContains(t, err, "2 transaction(s) name the retired platform [fabricx]; run node migrate --contract with v0.32.0 first")
	got, err := c.Store.Get(ctx, "aliased")
	require.NoError(t, err)
	require.Equal(t, old, got, "the failed step renames nothing")
	require.ErrorIs(t, c.Open(), migrate.ErrContractPending, "step 3 stays pending")

	_, err = c.DB.ExecContext(ctx, "DELETE FROM "+c.Table+" WHERE key LIKE 'fabricx-%'") //nolint:gosec // test table name
	require.NoError(t, err)
	unknown := platformEnvelope(t, "no-format-platform", "tx4")
	insertRows(t, c, map[string][]byte{"unknown": unknown})
	require.NoError(t, c.MigrateSteps(3, migrate.WithContract(), migrate.WithForgetOpeners("previous")))
	got, err = c.Store.Get(ctx, "aliased")
	require.NoError(t, err)
	require.Equal(t, platformEnvelope(t, newTestPlatform, "tx1"), got)
	got, err = c.Store.Get(ctx, "unknown")
	require.NoError(t, err)
	require.Equal(t, unknown, got, "a platform without a format is left as it is")
}

// runPlatformStep runs c's platform step in its own transaction.
func runPlatformStep(t *testing.T, c EndorseTxContract) {
	t.Helper()
	tx, err := c.DB.BeginTx(t.Context(), nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	require.NoError(t, c.PlatformStep(t.Context(), tx))
	require.NoError(t, tx.Commit())
}

// TestEndorseTxPlatformStep fills c's table with envelopes and JSON transactions that name
// their platform by an alias or by its current name, more filler rows than one page of the
// step, and values that are not transactions, and runs step 3 while another writer replaces
// one of the aliased envelopes after the step read it. Every other aliased transaction then
// names the current platform and is otherwise unchanged; the concurrent write and every other
// row are kept; a second run changes nothing.
func TestEndorseTxPlatformStep(t *testing.T, c EndorseTxContract) {
	t.Helper()
	registerTestPlatformAlias()
	ctx := t.Context()
	requireContract(t, c.Open, c.Contract, 3)

	unchanged := map[string][]byte{
		"current-env":  platformEnvelope(t, newTestPlatform, "tx1"),
		"current-json": platformTxJSON(newTestPlatform, "tx2"),
		"fabric-env":   envelopeOf(t, EndorseTxJSON(t, 1)),
		"fabric-json":  EndorseTxJSON(t, 1),
		"keyless":      KeylessFlatTxJSON,
		"unknown-key":  UnregisteredTxJSON,
		"bad":          []byte("{not a transaction"),
		"bad-env":      {0x0a, 0xff},
		"etx":          []byte("etx"),
	}
	for i := range sqlstore.EnvelopePageSize {
		unchanged[fmt.Sprintf("filler%04d", i)] = []byte("filler")
	}
	renamed := map[string][]byte{
		"old-env":  platformEnvelope(t, newTestPlatform, "tx3"),
		"old-json": platformTxJSON(newTestPlatform, "tx4"),
	}
	rows := maps.Clone(unchanged)
	rows["old-env"] = platformEnvelope(t, oldTestPlatform, "tx3")
	rows["old-json"] = platformTxJSON(oldTestPlatform, "tx4")
	// The step reads "concurrent" in its first page, before the filler rows.
	rows["concurrent"] = platformEnvelope(t, oldTestPlatform, "tx5")
	insertRows(t, c, rows)

	newer := platformEnvelope(t, newTestPlatform, "tx9")
	runStepWithConcurrentWrite(t, c.DB, c.Concurrent, c.PlatformStep,
		"UPDATE "+c.Table+" SET data = $1 WHERE key = $2", newer, "concurrent")

	check := func(msg string) {
		t.Helper()
		for k, v := range unchanged {
			got, err := c.Store.Get(ctx, k)
			require.NoError(t, err)
			require.Equal(t, v, got, "[%s] is unchanged %s", k, msg)
		}
		got, err := c.Store.Get(ctx, "old-env")
		require.NoError(t, err)
		require.Equal(t, renamed["old-env"], got, "the envelope names the current platform %s", msg)
		got, err = c.Store.Get(ctx, "old-json")
		require.NoError(t, err)
		require.JSONEq(t, string(renamed["old-json"]), string(got), "the channel key names the current platform %s", msg)
		got, err = c.Store.Get(ctx, "concurrent")
		require.NoError(t, err)
		require.Equal(t, newer, got, "the concurrent write is kept %s", msg)
	}
	check("after the step")
	got, err := c.Store.Get(ctx, "old-json")
	require.NoError(t, err)
	runPlatformStep(t, c)
	check("after a second run")
	again, err := c.Store.Get(ctx, "old-json")
	require.NoError(t, err)
	require.Equal(t, got, again, "a second run does not encode the JSON again")
}

// TestEndorseTxFabricContract checks that step 4 is a contract step this binary does not
// require: after a binary of the previous release (steps 1 to 3) ran on the store, which leaves
// a "generic" envelope as it is, this binary opens the store with the step pending; node migrate
// --contract refuses while the older binary's opener row is recorded, and renames the platform
// to "fabric" once that row is forgotten.
func TestEndorseTxFabricContract(t *testing.T, c EndorseTxContract) {
	t.Helper()
	ctx := t.Context()
	old := platformEnvelope(t, "generic", "tx1")
	insertRows(t, c, map[string][]byte{"k": old})
	require.NoError(t, c.MigrateSteps(3, migrate.WithContract(), migrate.WithNode("previous")))

	require.NoError(t, c.Open(), "this binary opens the store with step 4 pending")
	got, err := c.Store.Get(ctx, "k")
	require.NoError(t, err)
	require.Equal(t, old, got, "step 3 keeps \"generic\", and step 4 waits for node migrate --contract")

	require.ErrorIs(t, c.Contract(), migrate.ErrOlderOpener, "a binary without the step still opens the store")
	require.NoError(t, c.MigrateSteps(4, migrate.WithContract(), migrate.WithForgetOpeners("previous")))
	got, err = c.Store.Get(ctx, "k")
	require.NoError(t, err)
	require.Equal(t, platformEnvelope(t, "fabric", "tx1"), got)
}

// TestEndorseTxFabricStep fills c's table with Fabric envelopes and JSON transactions that name
// their platform "generic" or "fabric", and runs step 4 while another writer replaces one of
// the "generic" envelopes after the step read it. Every other "generic" transaction then names
// "fabric" and is otherwise unchanged; the concurrent write and the "fabric" rows are kept; a
// second run changes nothing.
func TestEndorseTxFabricStep(t *testing.T, c EndorseTxContract) {
	t.Helper()
	ctx := t.Context()
	requireContract(t, c.Open, c.Contract, 3)

	unchanged := map[string][]byte{
		"fabric-env":  platformEnvelope(t, "fabric", "tx1"),
		"fabric-json": platformTxJSON("fabric", "tx2"),
		"etx":         []byte("etx"),
	}
	// EndorseTxJSON gives the JSON this binary writes, whose channel key names "fabric".
	wrapped := EndorseTxJSON(t, 1)
	genericWrapped := bytes.Replace(wrapped, []byte(`"platform":"fabric"`), []byte(`"platform":"generic"`), 1)
	require.NotEqual(t, wrapped, genericWrapped, "the wrapper carries a channel key naming fabric")
	rows := maps.Clone(unchanged)
	rows["generic-env"] = platformEnvelope(t, "generic", "tx3")
	rows["generic-json"] = platformTxJSON("generic", "tx4")
	rows["generic-wrapped"] = genericWrapped
	rows["concurrent"] = platformEnvelope(t, "generic", "tx5")
	insertRows(t, c, rows)

	newer := platformEnvelope(t, "fabric", "tx9")
	runStepWithConcurrentWrite(t, c.DB, c.Concurrent, c.FabricStep,
		"UPDATE "+c.Table+" SET data = $1 WHERE key = $2", newer, "concurrent")

	check := func(msg string) {
		t.Helper()
		for k, v := range unchanged {
			got, err := c.Store.Get(ctx, k)
			require.NoError(t, err)
			require.Equal(t, v, got, "[%s] is unchanged %s", k, msg)
		}
		got, err := c.Store.Get(ctx, "generic-env")
		require.NoError(t, err)
		require.Equal(t, platformEnvelope(t, "fabric", "tx3"), got, "the envelope names fabric %s", msg)
		got, err = c.Store.Get(ctx, "generic-json")
		require.NoError(t, err)
		require.JSONEq(t, string(platformTxJSON("fabric", "tx4")), string(got), "the channel key names fabric %s", msg)
		got, err = c.Store.Get(ctx, "generic-wrapped")
		require.NoError(t, err)
		require.JSONEq(t, string(wrapped), string(got), "the wrapper's channel key names fabric %s", msg)
		got, err = c.Store.Get(ctx, "concurrent")
		require.NoError(t, err)
		require.Equal(t, newer, got, "the concurrent write is kept %s", msg)
	}
	check("after the step")
	before, err := c.Store.Get(ctx, "generic-json")
	require.NoError(t, err)
	tx, err := c.DB.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	require.NoError(t, c.FabricStep(ctx, tx))
	require.NoError(t, tx.Commit())
	check("after a second run")
	again, err := c.Store.Get(ctx, "generic-json")
	require.NoError(t, err)
	require.Equal(t, before, again, "a second run does not encode the JSON again")
}

// VaultContract is a vault on tables that existed before the vault was versioned, so that its
// required contract step is pending, with the means to inspect the state table, run the step
// and open the vault as a node does.
type VaultContract struct {
	// Store reads and writes the tables without opening them through Migrate.
	Store fstore.VaultStore
	// DB reads the state table directly, bypassing the store.
	DB    *sql.DB
	Table string
	// Contract runs the vault's pending contract step on Store, as node migrate --contract does.
	Contract func() error
	// Open opens the vault through the driver's constructor, as a node does.
	Open func() error
	// Step is the Go function of the contract step, for running it on a chosen Execer.
	Step func(context.Context, migrate.Execer) error
	// Concurrent, if set, writes rows from outside the step's transaction while it runs; if
	// nil, such writes go through the step's own transaction, as SQLite has one writer.
	Concurrent *sql.DB
}

// vaultMetadataOf returns the metadata TestVaultMetadataContractStep writes under key i.
func vaultMetadataOf(i int) map[string][]byte {
	return map[string][]byte{"a": fmt.Appendf(nil, "one%d", i), "b": []byte("two"), "c": fmt.Appendf(nil, "%d", i)}
}

// requireSameMetadata checks that got holds the entries of want, treating a nil value as
// empty, as gob decodes an empty value as nil.
func requireSameMetadata(t *testing.T, want, got map[string][]byte, msg string) {
	t.Helper()
	require.Len(t, got, len(want), msg)
	for k, v := range want {
		g, ok := got[k]
		require.True(t, ok, "%s: entry [%q]", msg, k)
		require.Equal(t, string(v), string(g), "%s: entry [%q]", msg, k)
	}
}

// storeGobMetadata stores each key of kv in ns through c.Store, with the value ns+"/"+key, and
// replaces its metadata with the gob encoding of kv[key], the form a vault wrote before its
// contract step.
func storeGobMetadata(t *testing.T, c VaultContract, ns vstore.Namespace, kv map[vstore.PKey]map[string][]byte) {
	t.Helper()
	ctx := t.Context()
	// Store calls of 100 keys each run fewer, smaller statements than one call of 2500.
	for chunk := range slices.Chunk(slices.Sorted(maps.Keys(kv)), 100) {
		writes, metaWrites := fstore.VaultWrites{ns: {}}, fstore.VaultMetaWrites{ns: {}}
		for _, k := range chunk {
			writes[ns][k] = driver.VaultValue{Raw: []byte(ns + "/" + k), Version: []byte("v")}
			metaWrites[ns][k] = fstore.VaultMetadataValue{Version: []byte("v")}
		}
		require.NoError(t, c.Store.Store(ctx, fstore.TxWrites{Writes: writes, MetaWrites: metaWrites}))
	}
	tx, err := c.DB.BeginTx(ctx, nil)
	require.NoError(t, err)
	// val identifies the row in either dialect. Its pkey is scanned into any so that it keeps
	// the driver's type (TEXT on SQLite, BYTEA on Postgres), and each update then uses the
	// primary key instead of scanning the table for val.
	pkeys := map[string]any{}
	func() {
		rows, err := tx.QueryContext(ctx, "SELECT pkey, val FROM "+c.Table+" WHERE ns = $1", ns) //nolint:gosec // test table name
		require.NoError(t, err)
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var pkey any
			var val []byte
			require.NoError(t, rows.Scan(&pkey, &val))
			pkeys[string(val)] = pkey
		}
		require.NoError(t, rows.Err())
	}()
	for k, m := range kv {
		pkey, ok := pkeys[ns+"/"+k]
		require.True(t, ok, "row of %q", k)
		_, err := tx.ExecContext(ctx, "UPDATE "+c.Table+" SET metadata = $1 WHERE ns = $2 AND pkey = $3", gobMetadata(t, m), ns, pkey) //nolint:gosec // test table name
		require.NoError(t, err)
	}
	require.NoError(t, tx.Commit())
}

// rawMetadata returns the metadata column of every row of ns in c's state table.
func rawMetadata(t *testing.T, c VaultContract, ns string) [][]byte {
	t.Helper()
	rows, err := c.DB.QueryContext(t.Context(), "SELECT metadata FROM "+c.Table+" WHERE ns = $1", ns) //nolint:gosec // test table name
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	var out [][]byte
	for rows.Next() {
		var m []byte
		require.NoError(t, rows.Scan(&m))
		out = append(out, m)
	}
	require.NoError(t, rows.Err())
	return out
}

// TestVaultMetadataContractStep writes 2500 keys with gob metadata, more than two pages of the
// step, including keys with U+0000 and U+10FFFF, keys in a second namespace, metadata with an
// empty value, an empty map, a metadata key protobuf refuses, and a key without metadata, and
// runs the contract step. GetStateMetadata then returns the same metadata for every key; every
// row converts except the refused key, which stays gob; new writes are protobuf, and a new
// write of a metadata key protobuf refuses fails.
func TestVaultMetadataContractStep(t *testing.T, c VaultContract) {
	t.Helper()
	ctx := t.Context()
	const n = 2500
	// edge sorts last on the first page (index 999), so the keyset cursor of the second page
	// carries a key with U+0000.
	edge := vstore.PKey("k00995\x00edge")
	keys := []vstore.PKey{"\x00Token\x00alice\x00", "end" + string(utf8.MaxRune), "", edge}
	for i := range n - len(keys) {
		keys = append(keys, fmt.Sprintf("k%05d", i))
	}
	sorted := append([]vstore.PKey(nil), keys...)
	sort.Strings(sorted)
	require.Equal(t, edge, sorted[sqlstore.MetadataPageSize-1], "the edge key ends the first page")
	want := map[vstore.Namespace]map[vstore.PKey]map[string][]byte{"ns": {}, "ns-b": {
		"k1":        {"a": []byte("b1")},
		"empty-val": {"e": []byte{}, "f": []byte("f")},
		"empty-map": {},
		"bad-key":   {"\xff": []byte("v")},
	}}
	for i, k := range keys {
		want["ns"][k] = vaultMetadataOf(i)
	}
	for ns, kv := range want {
		storeGobMetadata(t, c, ns, kv)
	}
	require.NoError(t, c.Store.Store(ctx, fstore.TxWrites{Writes: fstore.VaultWrites{"ns-b": {"no-meta": {Raw: []byte("val"), Version: []byte("v")}}}}))
	for _, ns := range []string{"ns", "ns-b"} {
		for _, m := range rawMetadata(t, c, ns) {
			if len(m) > 0 {
				require.NotEqual(t, byte(0x0a), m[0], "gob before the step")
			}
		}
	}

	requireContract(t, c.Open, c.Contract, 2)

	for ns, kv := range want {
		for k, m := range kv {
			got, _, err := c.Store.GetStateMetadata(ctx, ns, k)
			require.NoError(t, err)
			requireSameMetadata(t, m, got, fmt.Sprintf("[%s:%q]", ns, k))
		}
	}
	got, _, err := c.Store.GetStateMetadata(ctx, "ns-b", "empty-map")
	require.NoError(t, err)
	require.NotNil(t, got, "an empty map stays an empty map, not no metadata")
	require.Contains(t, rawMetadata(t, c, "ns-b"), []byte{0x0a, 0x00}, "the step converts an empty map")
	got, _, err = c.Store.GetStateMetadata(ctx, "ns-b", "no-meta")
	require.NoError(t, err)
	require.Empty(t, got, "no metadata stays no metadata")
	gobRows := 0
	for _, ns := range []string{"ns", "ns-b"} {
		for _, m := range rawMetadata(t, c, ns) {
			if len(m) > 0 && m[0] != 0x0a {
				gobRows++
			}
		}
	}
	require.Equal(t, 1, gobRows, "only the row protobuf refuses stays gob")

	require.NoError(t, c.Store.Store(ctx, fstore.TxWrites{Writes: fstore.VaultWrites{"new": {"k": {Raw: []byte("val"), Version: []byte("v")}}}, MetaWrites: fstore.VaultMetaWrites{"new": {"k": {Metadata: map[string][]byte{"x": []byte("y")}, Version: []byte("v")}}}}))
	raw := rawMetadata(t, c, "new")
	require.Len(t, raw, 1)
	require.Equal(t, byte(0x0a), raw[0][0], "new writes are protobuf")
	got, _, err = c.Store.GetStateMetadata(ctx, "new", "k")
	require.NoError(t, err)
	require.Equal(t, map[string][]byte{"x": []byte("y")}, got)

	err = c.Store.Store(ctx, fstore.TxWrites{MetaWrites: fstore.VaultMetaWrites{"new": {"bad": {Metadata: map[string][]byte{"\xff": []byte("v")}, Version: []byte("v")}}}})
	require.ErrorContains(t, err, `[new:bad]`)
	require.ErrorContains(t, err, `metadata key ["\xff"] is not valid UTF-8`)
}

// gobMetadata returns the gob encoding of m, the form a vault wrote before its contract step.
func gobMetadata(t *testing.T, m map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, gob.NewEncoder(&buf).Encode(m))
	return buf.Bytes()
}

// TestVaultMetadataStepKeepsConcurrentWrite writes three keys with gob metadata and runs the
// contract step while another writer replaces the metadata of the last key after the step read
// it. That key keeps the other writer's metadata; the other keys are converted. On Postgres,
// the concurrent write needs its own connection, so c.Concurrent requires WriteDB to allow at
// least 2 open connections.
func TestVaultMetadataStepKeepsConcurrentWrite(t *testing.T, c VaultContract) {
	t.Helper()
	ctx := t.Context()
	keys := []vstore.PKey{"k1", "k2", "k3"}
	kv := map[vstore.PKey]map[string][]byte{}
	for i, k := range keys {
		kv[k] = vaultMetadataOf(i)
	}
	storeGobMetadata(t, c, "ns", kv)

	newer := map[string][]byte{"z": []byte("written meanwhile")}
	runStepWithConcurrentWrite(t, c.DB, c.Concurrent, c.Step,
		"UPDATE "+c.Table+" SET metadata = $1 WHERE val = $2", gobMetadata(t, newer), []byte("ns/k3"))

	for i, k := range keys[:2] {
		got, _, err := c.Store.GetStateMetadata(ctx, "ns", k)
		require.NoError(t, err)
		require.Equal(t, vaultMetadataOf(i), got, "[%s]", k)
	}
	got, _, err := c.Store.GetStateMetadata(ctx, "ns", "k3")
	require.NoError(t, err)
	require.Equal(t, newer, got, "the concurrent write is kept")
	protoCount, other := 0, 0
	for _, m := range rawMetadata(t, c, "ns") {
		if m[0] == sqlstore.ProtoMetadataTag {
			protoCount++
		} else {
			require.Equal(t, gobMetadata(t, newer), m, "the concurrent write is kept byte for byte")
			other++
		}
	}
	require.Equal(t, []int{2, 1}, []int{protoCount, other})
}

// TestVaultStoreManyWrites stores one transaction with more writes than either
// backend accepts parameters in one statement (32766 on SQLite, 65535 on
// Postgres, five per write), and reads back its status and every write.
func TestVaultStoreManyWrites(t *testing.T, store fstore.VaultStore) {
	t.Helper()
	ctx := t.Context()

	const n = 65535/5 + 1
	kv := make(map[vstore.PKey]driver.VaultValue, n)
	for i := range n {
		kv[fmt.Sprintf("k%06d", i)] = driver.VaultValue{Raw: []byte("v"), Version: []byte("1")}
	}
	require.NoError(t, store.Store(ctx, fstore.TxWrites{TxID: "tx1", Writes: fstore.VaultWrites{"ns": kv}}))

	st, err := store.GetTxStatus(ctx, "tx1")
	require.NoError(t, err)
	require.Equal(t, fstore.TxStatusValid, st.Code)

	it, err := store.GetStateRange(ctx, "ns", vstore.KeyRange{})
	require.NoError(t, err)
	reads, err := iterators.ReadAllPointers(it)
	require.NoError(t, err)
	require.Len(t, reads, n)
	for _, r := range reads {
		got := driver.VaultValue{Raw: r.Raw, Version: r.Version}
		require.Equal(t, kv[r.Key], got, "state of [%s]", r.Key)
	}
}
