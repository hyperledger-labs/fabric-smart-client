/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package grpcconn

import "time"

// TLSFile is a single configured path, in the nested `{file: ...}` form Hyperledger Fabric
// uses. The path is resolved relative to the configuration file.
type TLSFile struct {
	File string `yaml:"file"`
}

// TLSFiles is a list of configured paths, in the nested `{files: [...]}` form. An empty list
// set explicitly overrides an inherited non-empty one; an absent [TLSFiles] inherits.
type TLSFiles struct {
	Files []string `yaml:"files"`
}

// ServerTLS is the configured TLS of a listener accepting connections.
//
// Every field is a pointer: a nil field is absent and inherits from the parent block, while
// a non-nil field overrides it even when the value is false or empty.
//
// MinVersion and MaxVersion are crypto/tls version constants: 771 is TLS 1.2 and 772 is
// TLS 1.3. Absent means the default range, 771 to 772, that each listener applies on its
// own: fsc.web and fsc.metrics through SecureOptions.TLSConfig, fsc.grpc through
// newServerFromListener in grpcconn/server.go.
//
// ReloadInterval is how often the listener re-reads its cert and key files, as a duration
// string such as 30s; absent or 0 never re-reads them, so rotating the certificate needs a
// restart. A negative value, or one below a second, is an error.
type ServerTLS struct {
	Enabled            *bool          `yaml:"enabled"`
	Cert               *TLSFile       `yaml:"cert"`
	Key                *TLSFile       `yaml:"key"`
	ClientAuthRequired *bool          `yaml:"clientAuthRequired"`
	ClientRootCAs      *TLSFiles      `yaml:"clientRootCAs"`
	MinVersion         *uint16        `yaml:"minVersion"`
	MaxVersion         *uint16        `yaml:"maxVersion"`
	ReloadInterval     *time.Duration `yaml:"reloadInterval"`
}

// ClientTLS is the configured TLS of a connection being dialled out. Its fields follow the
// same absent-versus-set rule as [ServerTLS].
type ClientTLS struct {
	Enabled            *bool     `yaml:"enabled"`
	RootCAs            *TLSFiles `yaml:"rootCAs"`
	ClientAuthEnabled  *bool     `yaml:"clientAuthEnabled"`
	ClientCert         *TLSFile  `yaml:"clientCert"`
	ClientKey          *TLSFile  `yaml:"clientKey"`
	ServerNameOverride *string   `yaml:"serverNameOverride"`
	MinVersion         *uint16   `yaml:"minVersion"`
	MaxVersion         *uint16   `yaml:"maxVersion"`
}

// PeerTLS is the configured PeerTLS of a surface that both listens and dials, carrying the union of
// [ServerTLS] and [ClientTLS] in one block. Its fields follow the same absent-versus-set
// rule as [ServerTLS].
type PeerTLS struct {
	// Flat rather than embedding ServerTLS and ClientTLS: both halves carry Enabled, so
	// embedding would give an ambiguous selector and two decoders competing for `enabled`.

	Enabled            *bool     `yaml:"enabled"`
	Cert               *TLSFile  `yaml:"cert"`
	Key                *TLSFile  `yaml:"key"`
	ClientAuthRequired *bool     `yaml:"clientAuthRequired"`
	ClientRootCAs      *TLSFiles `yaml:"clientRootCAs"`
	RootCAs            *TLSFiles `yaml:"rootCAs"`
	ClientAuthEnabled  *bool     `yaml:"clientAuthEnabled"`
	ClientCert         *TLSFile  `yaml:"clientCert"`
	ClientKey          *TLSFile  `yaml:"clientKey"`
	ServerNameOverride *string   `yaml:"serverNameOverride"`
}
