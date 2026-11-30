/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package api

import (
	"bytes"
	"net/http"
	"slices"
)

// trusted reports whether the request's client certificate is one of clients
// (DER).
//
// The web listener's mTLS already checked that the certificate comes from a
// CA the node trusts. In this example's network every node shares one TLS CA,
// so that alone would let reseller-us call reseller-eu's API. The API
// therefore also accepts only the client certificates of its own
// organization's systems, listed in tickets.api.clients.
func trusted(r *http.Request, clients [][]byte) bool {
	if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
		return false
	}
	return slices.ContainsFunc(clients, func(c []byte) bool { return bytes.Equal(c, r.TLS.PeerCertificates[0].Raw) })
}

func (h *handlers) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !trusted(r, h.clients) {
			writeError(w, http.StatusForbidden, "forbidden", "client certificate is not trusted by this node")
			return
		}
		next(w, r)
	}
}
