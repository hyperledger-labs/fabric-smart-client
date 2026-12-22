/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package state

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// opaqueState encodes only unexported fields, which a JSON copy would lose.
type opaqueState struct {
	id     string
	secret string
}

func (s *opaqueState) GetLinearID() (string, error) { return s.id, nil }
func (s *opaqueState) Bytes() ([]byte, error)       { return []byte(s.id + "|" + s.secret), nil }
func (s *opaqueState) SetFromBytes(raw []byte) error {
	s.id, s.secret, _ = strings.Cut(string(raw), "|")
	return nil
}

// rawState is a Serializable state that is not a struct.
type rawState []byte

func (*rawState) GetLinearID() (string, error)    { return "raw-1", nil }
func (s *rawState) Bytes() ([]byte, error)        { return *s, nil }
func (s *rawState) SetFromBytes(raw []byte) error { *s = append(rawState(nil), raw...); return nil }

// hashedSerializable is a Serializable state with a field tagged state:"hash".
type hashedSerializable struct {
	ID      string
	Private []byte `state:"hash"`
}

func (s *hashedSerializable) GetLinearID() (string, error)  { return s.ID, nil }
func (s *hashedSerializable) Bytes() ([]byte, error)        { return json.Marshal(s) }
func (s *hashedSerializable) SetFromBytes(raw []byte) error { return json.Unmarshal(raw, s) }

func TestNamespaceAddOutputSerializable(t *testing.T) {
	t.Parallel()

	t.Run("encodes the state itself", func(t *testing.T) {
		t.Parallel()
		tx, rwset, _ := newTestStateTransaction("assetns")
		require.NoError(t, tx.AddOutput(t.Context(), &opaqueState{id: "opaque-1", secret: "s3cret"}))
		require.Equal(t, []byte("opaque-1|s3cret"), rwset.state["assetns"]["opaque-1"])

		out := &opaqueState{}
		require.NoError(t, tx.GetOutputAt(t.Context(), 0, out))
		require.Equal(t, &opaqueState{id: "opaque-1", secret: "s3cret"}, out)
	})

	t.Run("a state that is not a struct", func(t *testing.T) {
		t.Parallel()
		tx, _, _ := newTestStateTransaction("assetns")
		st := rawState("payload")
		require.NoError(t, tx.AddOutput(t.Context(), &st))

		var out rawState
		require.NoError(t, tx.GetOutputAt(t.Context(), 0, &out))
		require.Equal(t, rawState("payload"), out)
	})

	t.Run("hashed fields stay hidden", func(t *testing.T) {
		t.Parallel()
		tx, rwset, _ := newTestStateTransaction("assetns")
		require.NoError(t, tx.AddOutput(t.Context(), &hashedSerializable{ID: "h-1", Private: []byte("plaintext")}))
		require.False(t, bytes.Contains(rwset.state["assetns"]["h-1"], []byte("plaintext")))

		out := &hashedSerializable{}
		require.NoError(t, tx.GetOutputAt(t.Context(), 0, out))
		require.Equal(t, []byte("plaintext"), out.Private)
	})
}
