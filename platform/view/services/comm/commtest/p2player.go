/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package commtest

import (
	"context"
	"encoding/binary"
	"io"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/driver"
)

// p2pLayerRound checks the host below the comm layer: the initiator opens a stream to the
// responder and writes two frames, the responder reads them from the stream its callback got
// and writes a third back on it, and the initiator reads that one from its own stream. A frame
// is a uvarint length followed by the payload, the framing the comm layer writes; a host may
// rely on it, as the websocket host does to send one websocket message per frame.
func p2pLayerRound(t *testing.T, hosts []driver.P2PHost, addresses []driver.PeerIPAddress) {
	t.Helper()
	initiator, responder := hosts[0], hosts[1]
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	incoming := make(chan driver.P2PStream, 1)
	require.NoError(t, responder.Start(ctx, func(s driver.P2PStream) { incoming <- s }))
	require.NoError(t, initiator.Start(ctx, func(driver.P2PStream) {}))
	defer func() {
		_ = initiator.Close()
		_ = responder.Close()
	}()

	out, err := initiator.NewStream(ctx, driver.StreamInfo{
		RemotePeerID:      responder.PeerID(),
		RemotePeerAddress: addresses[1],
		ContextID:         "context",
		SessionID:         "session",
	})
	require.NoError(t, err)
	defer func() { _ = out.Close() }()
	writeFrame(t, out, "msg1")
	writeFrame(t, out, "msg2")

	var in driver.P2PStream
	select {
	case in = <-incoming:
	case <-ctx.Done():
		require.FailNow(t, "the responder got no stream")
	}
	defer func() { _ = in.Close() }()
	require.Equal(t, initiator.PeerID(), in.RemotePeerID())
	require.Equal(t, "msg1", readFrame(t, in))
	require.Equal(t, "msg2", readFrame(t, in))

	writeFrame(t, in, "msg3")
	require.Equal(t, "msg3", readFrame(t, out))
}

// writeFrame writes payload to w as one frame, the length and the payload in separate writes,
// as the comm layer does.
func writeFrame(t *testing.T, w io.Writer, payload string) {
	t.Helper()
	_, err := w.Write(binary.AppendUvarint(nil, uint64(len(payload))))
	require.NoError(t, err)
	_, err = w.Write([]byte(payload))
	require.NoError(t, err)
}

// readFrame reads one frame from r and returns its payload.
func readFrame(t *testing.T, r io.Reader) string {
	t.Helper()
	n, err := binary.ReadUvarint(byteReader{r})
	require.NoError(t, err)
	buf := make([]byte, n)
	_, err = io.ReadFull(r, buf)
	require.NoError(t, err)
	return string(buf)
}

// byteReader reads one byte at a time, so that reading a frame's length consumes nothing of its
// payload.
type byteReader struct{ io.Reader }

func (b byteReader) ReadByte() (byte, error) {
	var p [1]byte
	_, err := io.ReadFull(b.Reader, p[:])
	return p[0], err
}
