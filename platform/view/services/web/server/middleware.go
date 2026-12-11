/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package server

import (
	"net/http"
)

// requireCert serves next only for a request whose TLS client certificate was verified
// against the CA pool, and answers any other request with 401. It is an application-level
// check on top of the TLS handshake.
func requireCert(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.TLS == nil || len(req.TLS.VerifiedChains) == 0 || len(req.TLS.VerifiedChains[0]) == 0 {
			logger.Warnw("Client request not authorized, client must pass a valid client certificate for this operation", "URL", req.URL, "Method", req.Method, "RemoteAddr", req.RemoteAddr)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, req)
	})
}

// withRequestID serves next with the request's X-Request-Id header, set to newID() when the
// request has none, and returns the same header in the response.
func withRequestID(next http.Handler, newID func() string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		reqID := req.Header.Get("X-Request-Id")
		if reqID == "" {
			reqID = newID()
			req.Header.Set("X-Request-Id", reqID)
		}
		w.Header().Add("X-Request-Id", reqID)
		next.ServeHTTP(w, req)
	})
}
