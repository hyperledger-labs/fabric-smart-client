/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package state

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

type testSerializable struct {
	raw    []byte
	err    error
	setRaw []byte
	setErr error
}

func (t *testSerializable) Bytes() ([]byte, error) {
	if t.err != nil {
		return nil, t.err
	}
	return t.raw, nil
}

func (t *testSerializable) SetFromBytes(raw []byte) error {
	t.setRaw = append([]byte(nil), raw...)
	return t.setErr
}

func TestCompileServiceOptions(t *testing.T) {
	t.Parallel()

	opts, err := compileServiceOptions(
		WithNetwork("network1"),
		WithChannel("channel1"),
		WithIdentity("alice"),
	)
	require.NoError(t, err)
	require.Equal(t, "network1", opts.Network)
	require.Equal(t, "channel1", opts.Channel)
	require.Equal(t, "alice", opts.Identity)

	expectedErr := errors.New("option failed")
	_, err = compileServiceOptions(func(*serviceOptions) error { return expectedErr })
	require.ErrorIs(t, err, expectedErr)
}

func TestOutputAndInputOptions(t *testing.T) {
	t.Parallel()

	out := &addOutputOptions{}
	require.NoError(t, WithContract("c1")(out))
	require.NoError(t, WithHashHiding()(out))
	require.NoError(t, WithStateBasedEndorsement()(out))
	require.Equal(t, "c1", out.contract)
	require.True(t, out.hashHiding)
	require.True(t, out.sbe)

	in := &addInputOptions{}
	require.NoError(t, WithCertification()(in))
	require.True(t, in.certification)
}

func TestJSONCodecMarshal(t *testing.T) {
	t.Parallel()

	t.Run("serializable", func(t *testing.T) {
		t.Parallel()
		s := &testSerializable{raw: []byte("serialized")}
		raw, err := marshalState(s)
		require.NoError(t, err)
		require.Equal(t, []byte("serialized"), raw)
	})

	t.Run("serializable error", func(t *testing.T) {
		t.Parallel()
		s := &testSerializable{err: errors.New("marshal failed")}
		_, err := marshalState(s)
		require.EqualError(t, err, "marshal failed")
	})

	t.Run("json fallback", func(t *testing.T) {
		t.Parallel()
		raw, err := marshalState(map[string]string{"k": "v"})
		require.NoError(t, err)
		require.JSONEq(t, `{"k":"v"}`, string(raw))
	})
}

func TestJSONCodecUnmarshal(t *testing.T) {
	t.Parallel()

	t.Run("state", func(t *testing.T) {
		t.Parallel()
		s := &testSerializable{}
		err := unmarshalState([]byte("serialized"), s)
		require.NoError(t, err)
		require.Equal(t, []byte("serialized"), s.setRaw)
	})

	t.Run("state error", func(t *testing.T) {
		t.Parallel()
		s := &testSerializable{setErr: errors.New("set failed")}
		err := unmarshalState([]byte("serialized"), s)
		require.EqualError(t, err, "set failed")
	})

	t.Run("json fallback", func(t *testing.T) {
		t.Parallel()
		var dst struct {
			Key string `json:"key"`
		}
		err := unmarshalState([]byte(`{"key":"value"}`), &dst)
		require.NoError(t, err)
		require.Equal(t, "value", dst.Key)
	})
}
