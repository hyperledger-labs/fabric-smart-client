/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package client dials WebSocket connections for FSC's WebSocket-based transports: the p2p
// WebSocket host and the view service's HTTP binding.
package client

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"time"

	"github.com/gorilla/websocket"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
)

const (
	maxMessageSize          = 10 * 1024 * 1024
	DefaultHandshakeTimeout = 30 * time.Second
)

// OpenWSClientConn dials a websocket connection to url and returns it with the headers of the
// server's upgrade response. ctx and DefaultHandshakeTimeout bound the dial and the handshake,
// not the returned connection. readLimit is the maximum size, in bytes, of a single message
// read from the connection; a non-positive limit means the default (10 MiB).
func OpenWSClientConn(ctx context.Context, url string, config *tls.Config, readLimit int64) (*websocket.Conn, http.Header, error) {
	if readLimit <= 0 {
		readLimit = maxMessageSize
	}
	// The dialer applies only the deadline of ctx to the handshakes, so close the connection
	// when ctx is cancelled during them.
	stop := func() bool { return true }
	dialer := &websocket.Dialer{
		TLSClientConfig:  config,
		HandshakeTimeout: DefaultHandshakeTimeout,
		NetDialContext: func(dialCtx context.Context, network, addr string) (net.Conn, error) {
			conn, err := (&net.Dialer{}).DialContext(dialCtx, network, addr)
			if err != nil {
				return nil, err
			}
			stop = context.AfterFunc(ctx, func() { _ = conn.Close() })
			return conn, nil
		},
	}
	ws, resp, err := dialer.DialContext(ctx, url, nil)
	if !stop() && ctx.Err() != nil {
		if ws != nil {
			_ = ws.Close()
		}
		err = ctx.Err()
	}
	if err != nil {
		return nil, nil, errors.Wrapf(err, "failed to establish websocket connection to [%s]", url)
	}
	var header http.Header
	if resp != nil {
		header = resp.Header
		if resp.Body != nil {
			_ = resp.Body.Close()
		}
	}
	ws.SetReadLimit(readLimit)
	return ws, header, nil
}
