/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package transaction

import (
	"encoding/json"
	"testing"

	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

// TestUnpackEnvelopePayload_NilHeaderDoesNotPanic covers a payload with no Header field:
// UnpackEnvelopePayload must unmarshal the channel header via the nil-safe GetHeader()
// accessor instead of dereferencing a nil Header. A nil ChannelHeader decodes to the
// zero-value HeaderType (HeaderType_MESSAGE), so this is accepted rather than rejected.
func TestUnpackEnvelopePayload_NilHeaderDoesNotPanic(t *testing.T) {
	t.Parallel()

	payloadRaw, err := proto.Marshal(&cb.Payload{Data: []byte("data")})
	require.NoError(t, err)

	var upe *UnpackedEnvelope
	require.NotPanics(t, func() {
		upe, _, err = UnpackEnvelopePayload(payloadRaw)
	})
	require.NoError(t, err)
	require.Equal(t, []byte("data"), upe.Results)
}

// FromBytes reads the envelope and takes its txID from the channel header, and
// leaves the envelope unchanged when raw does not unmarshal.
func TestEnvelopeBytesRoundTrip(t *testing.T) {
	t.Parallel()

	chdr, err := proto.Marshal(&cb.ChannelHeader{Type: int32(cb.HeaderType_MESSAGE), TxId: "tx1"})
	require.NoError(t, err)
	payload, err := proto.Marshal(&cb.Payload{Header: &cb.Header{ChannelHeader: chdr}, Data: []byte("data")})
	require.NoError(t, err)
	env := NewEnvelope("tx1", &cb.Envelope{Payload: payload, Signature: []byte("sig")})
	raw, err := env.Bytes()
	require.NoError(t, err)

	decoded := NewEmptyEnvelope()
	require.NoError(t, decoded.FromBytes(raw))
	require.True(t, proto.Equal(env.Envelope(), decoded.Envelope()))
	require.Equal(t, "tx1", decoded.TxID())

	for name, raw := range map[string][]byte{
		"envelope":       []byte("garbage"),
		"payload":        mustMarshal(t, &cb.Envelope{Payload: []byte("garbage")}),
		"channel header": mustMarshal(t, &cb.Envelope{Payload: mustMarshal(t, &cb.Payload{Header: &cb.Header{ChannelHeader: []byte("garbage")}})}),
	} {
		require.Error(t, decoded.FromBytes(raw), "invalid %s", name)
		require.Equal(t, "tx1", decoded.TxID(), "invalid %s", name)
		require.True(t, proto.Equal(env.Envelope(), decoded.Envelope()), "invalid %s", name)
	}
}

func mustMarshal(t *testing.T, m proto.Message) []byte {
	t.Helper()
	raw, err := proto.Marshal(m)
	require.NoError(t, err)
	return raw
}

func TestEnvelopeString(t *testing.T) {
	t.Parallel()

	s := NewEnvelope("tx1", &cb.Envelope{Payload: []byte("payload")}).String()
	var decoded map[string]any
	require.NoError(t, json.Unmarshal([]byte(s), &decoded))
	require.Contains(t, decoded, "payload")
}

func TestUnpackEnvelopePayload(t *testing.T) {
	t.Parallel()

	marshal := func(p *cb.Payload) []byte {
		raw, err := proto.Marshal(p)
		require.NoError(t, err)
		return raw
	}
	chdr := func(typ cb.HeaderType) []byte {
		raw, err := proto.Marshal(&cb.ChannelHeader{Type: int32(typ), TxId: "tx1"})
		require.NoError(t, err)
		return raw
	}

	t.Run("message", func(t *testing.T) {
		t.Parallel()
		env := &cb.Envelope{Payload: marshal(&cb.Payload{
			Header: &cb.Header{ChannelHeader: chdr(cb.HeaderType_MESSAGE)},
			Data:   []byte("data"),
		})}
		envRaw, err := proto.Marshal(env)
		require.NoError(t, err)

		upe, typ, err := UnpackEnvelopeFromBytes(envRaw)
		require.NoError(t, err)
		require.Equal(t, int32(cb.HeaderType_MESSAGE), typ)
		require.Equal(t, "tx1", upe.ID())
		require.Equal(t, []byte("data"), upe.Results)
	})

	t.Run("invalid payload", func(t *testing.T) {
		t.Parallel()
		_, typ, err := UnpackEnvelopePayload([]byte("garbage"))
		require.ErrorContains(t, err, "failed to unmarshal payload")
		require.Equal(t, int32(-1), typ)
	})

	t.Run("invalid channel header", func(t *testing.T) {
		t.Parallel()
		_, typ, err := UnpackEnvelopePayload(marshal(&cb.Payload{
			Header: &cb.Header{ChannelHeader: []byte("garbage")},
		}))
		require.ErrorContains(t, err, "failed to unmarshal channel header")
		require.Equal(t, int32(-1), typ)
	})

	t.Run("rejects non-message header type", func(t *testing.T) {
		t.Parallel()
		_, typ, err := UnpackEnvelopePayload(marshal(&cb.Payload{
			Header: &cb.Header{ChannelHeader: chdr(cb.HeaderType_ENDORSER_TRANSACTION)},
		}))
		require.ErrorContains(t, err, "only HeaderType_MESSAGE Transactions are supported")
		require.Equal(t, int32(cb.HeaderType_ENDORSER_TRANSACTION), typ)
	})

	t.Run("invalid envelope bytes", func(t *testing.T) {
		t.Parallel()
		_, typ, err := UnpackEnvelopeFromBytes([]byte("garbage"))
		require.Error(t, err)
		require.Equal(t, int32(-1), typ)
	})
}
