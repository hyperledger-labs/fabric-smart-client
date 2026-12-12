/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package tlsconfig

// removedNode carries only the removed keys that nothing else would reject. A key that lives
// inside a tls: block needs no entry: the strict subtree decode already fails on it, naming
// both the key and the block —
//
//	invalid TLS configuration under [fabric.mynet.tls]: decoding failed due to the
//	following error(s): 'tlsconfig.ClientTLS' has invalid keys: rootcertfile
//
// which covers every renamed field of the server and client templates (clientAuthRequired,
// serverHostOverride, rootCert, rootCertFile, serverRootCAs) and every per-endpoint key of a
// Fabric network or Chaguar service (tlsEnabled, tlsDisabled, tlsClientSideAuth,
// tlsRootCertFile, rootCerts, and the flat clientKey/clientCert) — those sit inside array
// elements, where the decode rejects them as an unknown field or as a string where a map is
// expected.
//
// What is left is the keys that sit OUTSIDE every tls: subtree, which no decode ever sees.
// The full migration table, including the renames handled by the strict decode, is in
// docs/configuration.md.

// removedNode holds absolute keys, matched under the prefix a caller passes. Callers narrow
// with a prefix ("fsc", "fsc.p2p"); the keys themselves are fully qualified.
var removedNode = map[string]string{
	// Never meant transport TLS: it gated whether scraping /metrics required a client
	// certificate. Read through no struct, so nothing else would catch it.
	"fsc.metrics.prometheus.tls": "fsc.metrics.clientAuthRequired",
	// The view timeout belongs to the view service, whatever transport serves it, not to
	// the web listener.
	"fsc.web.viewtimeout": "fsc.view.remote.timeout",
	// The command time window and the client allowlist belong to the remote view API,
	// whatever transport serves it.
	"fsc.grpc.authentication.timewindow": "fsc.view.remote.timeWindow",
	"fsc.client.certs":                   "fsc.view.remote.clients",
}
