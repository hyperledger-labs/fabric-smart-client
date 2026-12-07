/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package ws

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"math"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestWireReadLimit checks that the frame write sends for a payload of n bytes, whose Msg is
// the varint length of the payload followed by the payload, fits in wireReadLimit(n), around
// base64 boundaries and at the default, so the connection's read limit never refuses a payload
// the comm layer accepts. The ID is the longest a sub-connection can have.
func TestWireReadLimit(t *testing.T) {
	t.Parallel()

	longestID := strconv.FormatUint(math.MaxUint64, 10)
	frameSize := func(n int) int64 {
		// The stream sends each delimited message whole: its varint length, then the payload.
		msg := append(binary.AppendUvarint(nil, uint64(n)), make([]byte, n)...)
		// gorilla's WriteJSON encodes with a json.Encoder, which appends a newline.
		var buf bytes.Buffer
		require.NoError(t, json.NewEncoder(&buf).Encode(&MultiplexedMessage{ID: longestID, Msg: msg}))
		return int64(buf.Len())
	}

	for _, base := range []int{64 * 1024, defaultMaxDelimitedPayloadSize} {
		for _, n := range []int{base - 2, base - 1, base, base + 1, base + 2} {
			require.LessOrEqual(t, frameSize(n), wireReadLimit(n), "payload of %d bytes", n)
		}
	}

	require.Equal(t, wireReadLimit(defaultMaxDelimitedPayloadSize), wireReadLimit(0), "0 means the default")
	require.Equal(t, wireReadLimit(defaultMaxDelimitedPayloadSize), wireReadLimit(-1), "a negative size means the default")
}
