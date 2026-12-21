/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package tlsconfig resolves, merges, validates and loads the TLS configuration of every FSC
// surface: one server-side template and one client-side template, reused everywhere, with
// the composite of the two on surfaces that both listen and dial. A block is written in the
// nested form Hyperledger Fabric uses (cert: {file: ...}, rootCAs: {files: [...]}), and
// every field is a pointer, so a field the configuration omits inherits from the parent
// block while a field it sets overrides that parent even when the value is false or an
// empty list.
//
// Resolving a block decodes it strictly, so an unknown key is an error naming both the key
// and the block; reads every file it names; validates the combination; and yields one
// [grpcconn.SecureOptions] holding the PEM contents, ready for a listener or a dialer. The
// configuration keys, and the replacements for those no longer supported, are documented in
// docs/configuration.md.
package tlsconfig

import (
	"bytes"
	"cmp"
	"os"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/config/configparse"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/id/canonical"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
)

// ConfigSource is the configuration this package reads. Satisfied by *config.Service and by the
// Fabric platform's prefixed Configuration wrapper.
type ConfigSource interface {
	// RawSubtree returns the raw map at key, and whether key names a subtree.
	// Implementations lowercase the key themselves; callers pass camelCase.
	RawSubtree(key string) (map[string]any, bool)
	// TranslatePath resolves a configured path relative to the configuration file.
	TranslatePath(path string) string
	// IsSet reports whether the key is present, whether it names a leaf or a subtree.
	// [CheckRemovedConfigKeys] needs this: most removed keys are leaves, which RawSubtree cannot
	// see.
	IsSet(key string) bool
}

// The configuration keys of the server TLS blocks. Every listener block inherits per field
// from fsc.tls.
const (
	parentKey = "fsc.tls"
	// GRPCKey is the TLS block of the gRPC view service listener.
	GRPCKey = "fsc.grpc.tls"
	// WebKey is the TLS block of the REST web server listener.
	WebKey = "fsc.web.tls"
	// MetricsKey is the TLS block of the dedicated metrics listener.
	MetricsKey = "fsc.metrics.tls"
)

// ResolveServer resolves the server half of key, inheriting per field from the fsc.tls block.
// Servers are the only surface with a parent block: every listener (GRPCKey, WebKey,
// MetricsKey) may inherit from fsc.tls.
func ResolveServer(src ConfigSource, key string) (grpcconn.SecureOptions, error) {
	parentRaw, _ := src.RawSubtree(parentKey)
	parent, err := decode[ServerTLS](parentKey, parentRaw)
	if err != nil {
		return grpcconn.SecureOptions{}, err
	}
	childRaw, _ := src.RawSubtree(key)
	child, err := decode[ServerTLS](key, childRaw)
	if err != nil {
		return grpcconn.SecureOptions{}, err
	}
	return buildServer(src, key, mergeServer(parent, child), false, false)
}

// ResolveClient resolves the client half of key.
//
// There is no parent key: a client block is either a surface's own (fsc.tracing.otlp.tls) or
// the network block that per-endpoint blocks inherit from, and neither inherits from anything
// itself. Endpoints do the merging, through [ResolveEndpointClient].
func ResolveClient(src ConfigSource, key string) (grpcconn.SecureOptions, error) {
	raw, _ := src.RawSubtree(key)
	c, err := decode[ClientTLS](key, raw)
	if err != nil {
		return grpcconn.SecureOptions{}, err
	}
	return buildClient(src, key, c, false)
}

// ResolveWebsocketP2P resolves the websocket P2P block, returning the SERVER direction first
// and the CLIENT direction second.
//
// It is its own entry point rather than a set of options, because every rule that surface
// follows differs from the templates: mutual TLS is mandatory rather than defaulted, and its
// trust anchors arrive at handshake time rather than from configuration. The one block is read
// once and viewed through both roles, and it has no parent to inherit from.
//
// identityCert and identityKey are the fsc.identity keypair both directions present: the peer
// ID a host announces is derived from the public key of the certificate it presents, so the
// transport keypair has to be the node's identity. A nil identityKey says that the identity key
// is not in a file, such as a key in an HSM: the returned options then carry no Key, the
// caller supplies it, and the block may not set key or clientKey.
//
// It returns an error when the identity keypair is not configured, when the block sets enabled,
// clientAuthRequired or clientAuthEnabled to false, or when cert or clientCert names a file
// whose first certificate is not the identity certificate.
func ResolveWebsocketP2P(src ConfigSource, key string, identityCert, identityKey *TLSFile) (server, client grpcconn.SecureOptions, err error) {
	raw, _ := src.RawSubtree(key)
	t, err := decode[PeerTLS](key, raw)
	if err != nil {
		return server, client, err
	}
	for _, f := range []struct {
		name string
		v    *bool
	}{{"enabled", t.Enabled}, {"clientAuthRequired", t.ClientAuthRequired}, {"clientAuthEnabled", t.ClientAuthEnabled}} {
		if f.v != nil && !*f.v {
			return server, client, errors.Errorf("[%s] %s cannot be false: websocket P2P "+
				"always runs mutual TLS", key, f.name)
		}
	}

	keyless := identityKey == nil
	if identityCert == nil || identityCert.File == "" || (!keyless && identityKey.File == "") {
		want := "fsc.identity.cert.file and fsc.identity.key.file"
		if keyless {
			want = "fsc.identity.cert.file"
		}
		return server, client, errors.Errorf("[%s] websocket P2P presents the node identity: "+
			"set %s", key, want)
	}
	if keyless && (t.Key != nil || t.ClientKey != nil) {
		return server, client, errors.Errorf("[%s] key and clientKey cannot be set: the "+
			"fsc.identity key is not in a file", key)
	}
	// The peer ID comes from the first certificate of the identity file, so cert and
	// clientCert are compared on that one, whatever the encoding or any chain after it.
	identity, err := readFile(src, "fsc.identity", "cert.file", identityCert)
	if err != nil {
		return server, client, err
	}
	identity = canonical.Identity(identity)

	server, err = buildServer(src, key, ServerTLS{
		Enabled:            new(true),
		Cert:               cmp.Or(t.Cert, identityCert),
		Key:                cmp.Or(t.Key, identityKey),
		ClientAuthRequired: new(true),
		ClientRootCAs:      t.ClientRootCAs,
	}, true, keyless)
	if err != nil {
		return server, client, err
	}
	client, err = buildClient(src, key, ClientTLS{
		Enabled:            new(true),
		RootCAs:            t.RootCAs,
		ClientAuthEnabled:  new(true),
		ClientCert:         cmp.Or(t.ClientCert, identityCert),
		ClientKey:          cmp.Or(t.ClientKey, identityKey),
		ServerNameOverride: t.ServerNameOverride,
	}, keyless)
	if err != nil {
		return server, client, err
	}

	if t.Cert != nil && !bytes.Equal(canonical.Identity(server.Certificate), identity) {
		return server, client, notIdentity(key, "cert")
	}
	if t.ClientCert != nil && !bytes.Equal(canonical.Identity(client.Certificate), identity) {
		return server, client, notIdentity(key, "clientCert")
	}
	return server, client, nil
}

func notIdentity(key, field string) error {
	return errors.Errorf("[%s] %s must be the fsc.identity certificate: the peer ID a node "+
		"announces is derived from it", key, field)
}

// decode strictly decodes one subtree. An unknown key is an error naming the key and the
// subtree — the whole point of scoping ErrorUnused to tls: blocks.
func decode[T any](key string, raw map[string]any) (T, error) {
	var out T
	if len(raw) == 0 {
		return out, nil
	}
	if err := configparse.StrictUnmarshalSubtree(raw, &out); err != nil {
		return out, errors.Wrapf(err, "invalid TLS configuration under [%s]", key)
	}
	return out, nil
}

// buildServer loads and validates the server direction. dynamicClientRootCAs records that
// trust anchors arrive at handshake time rather than from configuration, which makes the
// "clientAuthRequired with an empty pool" check unsound: it holds only for a static pool.
// keyless records that the caller supplies the private key, so no key file is required.
func buildServer(src ConfigSource, key string, s ServerTLS, dynamicClientRootCAs, keyless bool) (grpcconn.SecureOptions, error) {
	out := grpcconn.SecureOptions{
		UseTLS:            deref(s.Enabled, false),
		RequireClientCert: deref(s.ClientAuthRequired, false),
		MinVersion:        deref(s.MinVersion, 0),
		MaxVersion:        deref(s.MaxVersion, 0),
		ReloadInterval:    deref(s.ReloadInterval, 0),
		CertFile:          translate(src, s.Cert),
		KeyFile:           translate(src, s.Key),
	}
	var err error
	if out.Certificate, err = readFile(src, key, "cert", s.Cert); err != nil {
		return out, err
	}
	if out.Key, err = readFile(src, key, "key", s.Key); err != nil {
		return out, err
	}
	if out.ClientRootCAs, err = readFiles(src, key, "clientRootCAs", s.ClientRootCAs); err != nil {
		return out, err
	}
	return out, validateServer(key, out, dynamicClientRootCAs, keyless)
}

// buildClient loads and validates the client direction. keyless records that the caller
// supplies the private key, so no clientKey file is required.
func buildClient(src ConfigSource, key string, c ClientTLS, keyless bool) (grpcconn.SecureOptions, error) {
	out := grpcconn.SecureOptions{
		UseTLS:             deref(c.Enabled, false),
		ServerNameOverride: deref(c.ServerNameOverride, ""),
		MinVersion:         deref(c.MinVersion, 0),
		MaxVersion:         deref(c.MaxVersion, 0),
	}
	var err error
	if out.Certificate, err = readFile(src, key, "clientCert", c.ClientCert); err != nil {
		return out, err
	}
	if out.Key, err = readFile(src, key, "clientKey", c.ClientKey); err != nil {
		return out, err
	}
	if out.ServerRootCAs, err = readFiles(src, key, "rootCAs", c.RootCAs); err != nil {
		return out, err
	}

	// Default true iff both halves of the keypair resolved; an explicit false suppresses
	// inherited credentials, which is the only way an endpoint can say "do not present a
	// certificate to this one".
	haveKeypair := len(out.Certificate) > 0 && len(out.Key) > 0
	out.RequireClientCert = deref(c.ClientAuthEnabled, haveKeypair)
	if !out.RequireClientCert {
		out.Certificate, out.Key = nil, nil
	}
	return out, validateClient(key, out, c.ClientCert, c.ClientKey, keyless)
}

func deref[T any](p *T, fallback T) T {
	if p == nil {
		return fallback
	}
	return *p
}

// translate returns the path f names, resolved relative to the configuration file, or ""
// when f names none.
func translate(src ConfigSource, f *TLSFile) string {
	if f == nil || f.File == "" {
		return ""
	}
	return src.TranslatePath(f.File)
}

func readFile(src ConfigSource, key, field string, f *TLSFile) ([]byte, error) {
	path := translate(src, f)
	if path == "" {
		return nil, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, errors.Wrapf(err, "%s.%s: cannot read [%s]", key, field, path)
	}
	return b, nil
}

func readFiles(src ConfigSource, key, field string, f *TLSFiles) ([][]byte, error) {
	if f == nil {
		return nil, nil
	}
	out := make([][]byte, 0, len(f.Files))
	for _, p := range f.Files {
		path := src.TranslatePath(p)
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, errors.Wrapf(err, "%s.%s: cannot read [%s]", key, field, path)
		}
		out = append(out, b)
	}
	return out, nil
}
