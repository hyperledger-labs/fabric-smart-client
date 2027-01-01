/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package client

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice/viewservicepb"
)

// A server of a newer version may answer with fields this version does not know; the client
// ignores them, as gRPC does.
func TestHTTPTransportIgnoresUnknownResponseFields(t *testing.T) {
	t.Parallel()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"response":"cmVz","futureField":7}`))
	}))
	t.Cleanup(ts.Close)
	tr := &httpTransport{url: ts.URL, client: ts.Client(), maxRecvMsgSize: 1024}

	scr, err := tr.ProcessCommand(t.Context(), &viewservicepb.SignedCommand{Command: []byte("cmd")})
	require.NoError(t, err)
	require.Equal(t, "res", string(scr.Response))
}

// A context that ends while the response body arrives fails the call as one that ends before.
func TestHTTPTransportContextEndsWhileReadingResponse(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"response":`))
		_ = http.NewResponseController(w).Flush()
		<-r.Context().Done()
	}))
	t.Cleanup(ts.Close)
	client := ts.Client()
	client.Transport = cancelOnResponse{RoundTripper: client.Transport, cancel: cancel}
	tr := &httpTransport{url: ts.URL, client: client, maxRecvMsgSize: 1024}

	_, err := tr.ProcessCommand(ctx, &viewservicepb.SignedCommand{})
	require.ErrorIs(t, err, context.Canceled)
	require.Equal(t, codes.Canceled, status.Code(err))
}

// cancelOnResponse calls cancel once the headers of a response have arrived.
type cancelOnResponse struct {
	http.RoundTripper
	cancel context.CancelFunc
}

func (c cancelOnResponse) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := c.RoundTripper.RoundTrip(r)
	c.cancel()
	return resp, err
}
