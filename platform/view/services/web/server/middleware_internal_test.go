/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package server

import (
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

// recordingHandler is the next handler of a middleware: it records the requests it serves.
type recordingHandler struct{ reqs []*http.Request }

func (h *recordingHandler) ServeHTTP(_ http.ResponseWriter, r *http.Request) {
	h.reqs = append(h.reqs, r)
}

func TestWithRequestID(t *testing.T) {
	t.Parallel()

	// serve passes a request through withRequestID, with the X-Request-Id header set to
	// receivedID unless it is empty. It returns the request the next handler saw and the
	// recorded response.
	serve := func(t *testing.T, receivedID string) (*http.Request, *httptest.ResponseRecorder) {
		t.Helper()
		next := &recordingHandler{}
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		if receivedID != "" {
			req.Header.Set("X-Request-Id", receivedID)
		}
		resp := httptest.NewRecorder()
		withRequestID(next, func() string { return "generated-id" }).ServeHTTP(resp, req)
		require.Len(t, next.reqs, 1)
		return next.reqs[0], resp
	}

	t.Run("sets a generated ID into the request and the response", func(t *testing.T) {
		t.Parallel()
		r, resp := serve(t, "")
		require.Equal(t, "generated-id", r.Header.Get("X-Request-Id"))
		require.Equal(t, "generated-id", resp.Result().Header.Get("X-Request-Id"))
	})

	t.Run("keeps the received ID in the request and the response", func(t *testing.T) {
		t.Parallel()
		r, resp := serve(t, "received-id")
		require.Equal(t, "received-id", r.Header.Get("X-Request-Id"))
		require.Equal(t, "received-id", resp.Result().Header.Get("X-Request-Id"))
	})
}

func TestRequireCert(t *testing.T) {
	t.Parallel()

	// serve passes an HTTPS request through requireCert after letting setTLS change its
	// connection state. It returns the response status code and how often the next handler
	// ran.
	serve := func(t *testing.T, setTLS func(r *http.Request)) (status, calls int) {
		t.Helper()
		next := &recordingHandler{}
		req := httptest.NewRequest(http.MethodGet, "https:///", nil)
		setTLS(req)
		resp := httptest.NewRecorder()
		requireCert(next).ServeHTTP(resp, req)
		return resp.Result().StatusCode, len(next.reqs)
	}
	withChains := func(chains [][]*x509.Certificate) func(*http.Request) {
		return func(r *http.Request) { r.TLS.VerifiedChains = chains }
	}

	t.Run("delegates to the next handler when the first verified chain is not empty", func(t *testing.T) {
		t.Parallel()
		status, calls := serve(t, withChains([][]*x509.Certificate{{&x509.Certificate{}}}))
		require.Equal(t, http.StatusOK, status)
		require.Equal(t, 1, calls)
	})

	for _, tc := range []struct {
		name   string
		setTLS func(*http.Request)
	}{
		{"when the TLS connection state is nil", func(r *http.Request) { r.TLS = nil }},
		{"when verified chains is nil", withChains(nil)},
		{"when verified chains is empty", withChains([][]*x509.Certificate{})},
		{"when the first verified chain is empty", withChains([][]*x509.Certificate{{}})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			status, calls := serve(t, tc.setTLS)
			require.Equal(t, http.StatusUnauthorized, status)
			require.Equal(t, 0, calls)
		})
	}
}
