/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package state

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	pb "github.com/hyperledger/fabric-protos-go-apiv2/peer"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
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

// hashedValue is a state with a field tagged state:"hash", added by value.
type hashedValue struct {
	ID      string
	Private []byte `state:"hash"`
}

func (s hashedValue) GetLinearID() (string, error) { return s.ID, nil }

// hashedOwned is a state with a field tagged state:"hash" whose owner is
// unexported, so a JSON copy of it has no owners.
type hashedOwned struct {
	ID      string
	Private []byte `state:"hash"`
	owner   view.Identity
}

func (s *hashedOwned) GetLinearID() (string, error) { return s.ID, nil }
func (s *hashedOwned) Owners() Identities           { return Identities{s.owner} }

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

	t.Run("a state passed by value or behind two pointers uses Bytes", func(t *testing.T) {
		t.Parallel()
		p := &opaqueState{id: "opaque-1", secret: "s3cret"}
		for name, st := range map[string]any{"value": *p, "pointer to pointer": &p} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				tx, rwset, _ := newTestStateTransaction("assetns")
				require.NoError(t, tx.AddOutput(t.Context(), st))
				// Neither form has GetLinearID, so the key is random.
				require.Len(t, rwset.state["assetns"], 1)
				for _, raw := range rwset.state["assetns"] {
					require.Equal(t, []byte("opaque-1|s3cret"), raw)
				}

				out := &opaqueState{}
				require.NoError(t, tx.GetOutputAt(t.Context(), 0, out))
				require.Equal(t, p, out)
			})
		}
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
		require.NotContains(t, string(rwset.state["assetns"]["h-1"]), base64.StdEncoding.EncodeToString([]byte("plaintext")))

		out := &hashedSerializable{}
		require.NoError(t, tx.GetOutputAt(t.Context(), 0, out))
		require.Equal(t, []byte("plaintext"), out.Private)
	})

	t.Run("hashed fields of a state added by value stay hidden", func(t *testing.T) {
		t.Parallel()
		tx, rwset, _ := newTestStateTransaction("assetns")
		require.NoError(t, tx.AddOutput(t.Context(), hashedValue{ID: "v-1", Private: []byte("plaintext")}))
		require.NotContains(t, string(rwset.state["assetns"]["v-1"]), base64.StdEncoding.EncodeToString([]byte("plaintext")))

		out := &hashedValue{}
		require.NoError(t, tx.GetOutputAt(t.Context(), 0, out))
		require.Equal(t, []byte("plaintext"), out.Private)
	})

	t.Run("hashed fields behind a pointer to a pointer stay hidden", func(t *testing.T) {
		t.Parallel()
		tx, rwset, _ := newTestStateTransaction("assetns")
		p := &hashedValue{ID: "pp-1", Private: []byte("plaintext")}
		require.NoError(t, tx.AddOutput(t.Context(), &p))
		// **hashedValue has no methods, so the state is stored under a random key.
		require.Len(t, rwset.state["assetns"], 1)
		for _, raw := range rwset.state["assetns"] {
			require.NotContains(t, string(raw), base64.StdEncoding.EncodeToString([]byte("plaintext")))
		}

		var out *hashedValue
		require.NoError(t, tx.GetOutputAt(t.Context(), 0, &out))
		require.Equal(t, []byte("plaintext"), out.Private)
	})

	t.Run("owners come from the state itself", func(t *testing.T) {
		t.Parallel()
		tx, rwset, _ := newTestStateTransaction("assetns")
		st := &hashedOwned{ID: "o-1", Private: []byte("plaintext"), owner: view.Identity("alice")}
		require.NoError(t, tx.AddOutput(t.Context(), st, WithStateBasedEndorsement()))

		spe := &cb.SignaturePolicyEnvelope{}
		require.NoError(t, proto.Unmarshal(rwset.metadata["assetns"]["o-1"][pb.MetaDataKeys_VALIDATION_PARAMETER.String()], spe))
		require.Len(t, spe.Identities, 1)
		require.Equal(t, []byte("alice"), spe.Identities[0].Principal)
	})
}
