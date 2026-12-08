/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package state

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

// A transaction's transient data comes from whoever sent it. The preimage it
// carries for a state (the "_root_" field mapping) is used only if it hashes to
// the value the ledger holds for an input, or to the value written for an
// output.

// commitHidden puts raw on the test vault at key the way a committed
// transaction leaves a state written with WithHashHiding: its digest as the
// value, and its preimage in the state metadata.
func commitHidden(t *testing.T, rwset *testRWSet, key string, raw []byte) {
	t.Helper()
	k, err := fieldMappingKey(errNS, key)
	require.NoError(t, err)
	mapping, err := json.Marshal(map[string][]byte{"_root_": raw})
	require.NoError(t, err)
	digest := sha256.Sum256(raw)
	rwset.state[errNS] = map[string][]byte{key: digest[:]}
	rwset.committedMetadata = map[string]map[string]map[string][]byte{errNS: {key: {k: mapping}}}
}

func encodeHouse(t *testing.T, h *House) []byte {
	t.Helper()
	raw, err := (&JSONCodec{}).Marshal(h)
	require.NoError(t, err)
	return raw
}

func TestNamespaceInputRootMappingMustMatchLedger(t *testing.T) {
	t.Parallel()

	onLedger := encodeHouse(t, &House{Address: "on the ledger", LinearID: "id-1"})
	forged := encodeHouse(t, &House{Address: "forged", LinearID: "id-1"})

	// A sender puts the preimage of a state it reads in the input slot; a sender
	// that predates the input slot put it in the write slot.
	for slot, setMapping := range map[string]func(*Transaction, context.Context, string, string, map[string][]byte) error{
		"input slot": func(tx *Transaction, ctx context.Context, ns, key string, m map[string][]byte) error {
			return tx.setMapping(ctx, inputMappingType, ns, key, m)
		},
		"write slot": (*Transaction).setFieldMapping,
	} {
		// newTx returns a transaction that reads id-1, whose ledger value is
		// value, and carries root as the preimage of id-1 in its transient data.
		newTx := func(t *testing.T, value, root []byte) *Transaction {
			t.Helper()
			tx, rwset, _ := newTestStateTransaction(errNS)
			require.NoError(t, rwset.SetState(t.Context(), errNS, "id-1", value))
			require.NoError(t, rwset.AddReadAt(t.Context(), errNS, "id-1", nil))
			require.NoError(t, setMapping(tx, t.Context(), errNS, "id-1", map[string][]byte{"_root_": root}))
			return tx
		}

		t.Run(slot+": GetInputAt rejects a forged copy of a state stored in clear", func(t *testing.T) {
			t.Parallel()
			err := newTx(t, onLedger, forged).GetInputAt(t.Context(), 0, &House{})
			require.ErrorContains(t, err, "does not match")
		})

		t.Run(slot+": AddInputByLinearID reads the vault, not the transient data", func(t *testing.T) {
			t.Parallel()
			var got House
			require.NoError(t, newTx(t, onLedger, forged).AddInputByLinearID(t.Context(), "id-1", &got))
			require.Equal(t, "on the ledger", got.Address)
		})

		t.Run(slot+": GetInputAt rejects a preimage that does not hash to the stored digest", func(t *testing.T) {
			t.Parallel()
			digest := sha256.Sum256(onLedger)
			err := newTx(t, digest[:], forged).GetInputAt(t.Context(), 0, &House{})
			require.ErrorContains(t, err, "does not match")
		})

		t.Run(slot+": GetInputAt accepts the preimage of a hash-hidden state", func(t *testing.T) {
			t.Parallel()
			digest := sha256.Sum256(onLedger)
			var got House
			require.NoError(t, newTx(t, digest[:], onLedger).GetInputAt(t.Context(), 0, &got))
			require.Equal(t, "on the ledger", got.Address)
		})
	}
}

func TestNamespaceOutputRootMappingMustMatchWrite(t *testing.T) {
	t.Parallel()

	tx, _, _ := newTestStateTransaction(errNS)
	require.NoError(t, tx.AddOutput(t.Context(), &House{Address: "written", LinearID: "id-1"}, WithHashHiding()))

	// The writer's own preimage is accepted.
	var got House
	require.NoError(t, tx.GetOutputAt(t.Context(), 0, &got))
	require.Equal(t, "written", got.Address)

	// A preimage that does not hash to the written digest is not.
	forged := encodeHouse(t, &House{Address: "forged", LinearID: "id-1"})
	require.NoError(t, tx.setFieldMapping(t.Context(), errNS, "id-1", map[string][]byte{"_root_": forged}))
	require.ErrorContains(t, tx.GetOutputAt(t.Context(), 0, &House{}), "does not match")
}

// A transaction that reads a hash-hidden state and writes it again carries a
// preimage for each: the read returns the old value and the write the new one.
func TestNamespaceUpdateOfHashHiddenState(t *testing.T) {
	t.Parallel()

	old := encodeHouse(t, &House{Address: "old", LinearID: "id-1"})

	for name, opts := range map[string][]AddOutputOption{
		"hidden again":   {WithHashHiding()},
		"written openly": nil,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			tx, rwset, _ := newTestStateTransaction(errNS)
			commitHidden(t, rwset, "id-1", old)

			require.NoError(t, tx.AddInputByLinearID(t.Context(), "id-1", &House{}))
			// The test RWSet does not record the read that GetState records.
			require.NoError(t, rwset.AddReadAt(t.Context(), errNS, "id-1", nil))
			require.NoError(t, tx.AddOutput(t.Context(), &House{Address: "new", LinearID: "id-1"}, opts...))

			var in, out House
			require.NoError(t, tx.GetInputAt(t.Context(), 0, &in))
			require.Equal(t, "old", in.Address)
			require.NoError(t, tx.GetOutputAt(t.Context(), 0, &out))
			require.Equal(t, "new", out.Address)
		})
	}
}

// A transaction that reads a state stored in clear and writes it with
// WithHashHiding reads the value on the ledger, not the preimage it writes.
func TestNamespaceHidingAStateStoredInClear(t *testing.T) {
	t.Parallel()

	tx, rwset, _ := newTestStateTransaction(errNS)
	rwset.state[errNS] = map[string][]byte{"id-1": encodeHouse(t, &House{Address: "old", LinearID: "id-1"})}
	require.NoError(t, tx.AddInputByLinearID(t.Context(), "id-1", &House{}))
	// The test RWSet does not record the read that GetState records.
	require.NoError(t, rwset.AddReadAt(t.Context(), errNS, "id-1", nil))
	require.NoError(t, tx.AddOutput(t.Context(), &House{Address: "new", LinearID: "id-1"}, WithHashHiding()))

	var in, out House
	require.NoError(t, tx.GetInputAt(t.Context(), 0, &in))
	require.Equal(t, "old", in.Address)
	require.NoError(t, tx.GetOutputAt(t.Context(), 0, &out))
	require.Equal(t, "new", out.Address)
}

// The order of the calls does not matter, and a transaction may write a
// hash-hidden state without reading it.
func TestNamespaceRewriteOfHashHiddenStateInAnyOrder(t *testing.T) {
	t.Parallel()

	old := encodeHouse(t, &House{Address: "old", LinearID: "id-1"})
	for name, opts := range map[string][]AddOutputOption{
		"hidden again":   {WithHashHiding()},
		"written openly": nil,
	} {
		t.Run(name+", output first", func(t *testing.T) {
			t.Parallel()
			tx, rwset, _ := newTestStateTransaction(errNS)
			commitHidden(t, rwset, "id-1", old)
			// GetState reads the vault, unlike the test RWSet, so read first.
			require.NoError(t, rwset.AddReadAt(t.Context(), errNS, "id-1", nil))
			require.NoError(t, tx.AddOutput(t.Context(), &House{Address: "new", LinearID: "id-1"}, opts...))
			commitHidden(t, rwset, "id-1", old) // undo the test RWSet's read-your-writes

			var in, out House
			require.NoError(t, tx.AddInputByLinearID(t.Context(), "id-1", &in))
			require.Equal(t, "old", in.Address)
			require.NoError(t, tx.GetInputAt(t.Context(), 0, &in))
			require.Equal(t, "old", in.Address)
			require.NoError(t, tx.GetOutputAt(t.Context(), 0, &out))
			require.Equal(t, "new", out.Address)
		})

		t.Run(name+", without reading it", func(t *testing.T) {
			t.Parallel()
			tx, rwset, _ := newTestStateTransaction(errNS)
			commitHidden(t, rwset, "id-1", old)
			require.NoError(t, tx.AddOutput(t.Context(), &House{Address: "new", LinearID: "id-1"}, opts...))

			var out House
			require.NoError(t, tx.GetOutputAt(t.Context(), 0, &out))
			require.Equal(t, "new", out.Address)
		})
	}
}
