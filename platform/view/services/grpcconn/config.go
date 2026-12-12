/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package grpcconn

import (
	"cmp"
	"crypto/tls"
	"crypto/x509"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/stats"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
)

// Configuration defaults.
const (
	// MaxRecvMsgSize is the largest message, in bytes, a client or server receives by default.
	MaxRecvMsgSize = 100 * 1024 * 1024
	// MaxSendMsgSize is the largest message, in bytes, a client or server sends by default.
	MaxSendMsgSize = 100 * 1024 * 1024
	// DefaultConnectionTimeout is the default connection timeout.
	DefaultConnectionTimeout = 5 * time.Second
)

// defaultTLSCipherSuites is the strong TLS cipher suites offered by every FSC surface.
//
// ECDHE only: the TLS_RSA_WITH_AES_*_GCM_* suites this list used to carry have no
// forward secrecy. Go applies CipherSuites to TLS 1.2 only; TLS 1.3 peers negotiate
// their own fixed set regardless.
var defaultTLSCipherSuites = []uint16{
	tls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305,
	tls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256,
	tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305,
	tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256,
	tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
	tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
	tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256,
	tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
}

// ServerKeepAliveEnforcementPolicyConfig describes the server keep alive enforcement policy.
type ServerKeepAliveEnforcementPolicyConfig struct {
	MinTime             time.Duration `yaml:"min-time"`
	PermitWithoutStream bool          `yaml:"permit-without-stream"`
}

// ServerKeepAliveConfig describes the server keep alive parameters.
type ServerKeepAliveConfig struct {
	MaxConnectionIdle     time.Duration                           `yaml:"max-connection-idle"`
	MaxConnectionAge      time.Duration                           `yaml:"max-connection-age"`
	MaxConnectionAgeGrace time.Duration                           `yaml:"max-connection-age-grace"`
	Time                  time.Duration                           `yaml:"time"`
	Timeout               time.Duration                           `yaml:"timeout"`
	EnforcementPolicy     *ServerKeepAliveEnforcementPolicyConfig `yaml:"enforcement-policy"`
}

// ClientKeepAliveConfig describes the client keep alive parameters.
type ClientKeepAliveConfig struct {
	Time                time.Duration `yaml:"time"`
	Timeout             time.Duration `yaml:"timeout"`
	PermitWithoutStream bool          `yaml:"permit-without-stream"`
}

// ConnectionConfig contains data required to establish grpc connection to a peer or orderer
type ConnectionConfig struct {
	Address           string        `yaml:"address,omitempty"`
	ConnectionTimeout time.Duration `yaml:"connectionTimeout,omitempty"`
	Usage             string        `yaml:"usage,omitempty"`

	// MaxRecvMsgSize is the largest message in bytes to accept from this endpoint. Zero
	// falls back to the package-level MaxRecvMsgSize.
	MaxRecvMsgSize int `yaml:"maxRecvMsgSize,omitempty"`
	// MaxSendMsgSize is the largest message in bytes to send to this endpoint. Zero falls
	// back to the package-level MaxSendMsgSize.
	MaxSendMsgSize int `yaml:"maxSendMsgSize,omitempty"`

	// TLS is the resolved client-side TLS for this endpoint: already inherited per field
	// from the network's tls block, with every configured file read and validated.
	//
	// It has no yaml tag. The endpoint's tls: block is resolved separately, because an array
	// element has no addressable configuration key — see ResolveEndpointClient.
	// Trust anchors discovered at runtime, from a channel's MSPs, are appended to
	// TLS.ServerRootCAs by whoever discovers them; they augment the configured pool rather
	// than replacing it.
	TLS SecureOptions `yaml:"-"`
}

// ClientConfig returns the ClientConfig for dialling this endpoint. A zero
// ConnectionTimeout falls back to DefaultConnectionTimeout; the remaining ClientConfig
// fields are left zero for the caller to set.
func (c *ConnectionConfig) ClientConfig() ClientConfig {
	return ClientConfig{
		Timeout:        cmp.Or(c.ConnectionTimeout, DefaultConnectionTimeout),
		SecOpts:        c.TLS,
		MaxRecvMsgSize: c.MaxRecvMsgSize,
		MaxSendMsgSize: c.MaxSendMsgSize,
	}
}

// ServerConfig defines the parameters for configuring a Server instance
type ServerConfig struct {
	// ConnectionTimeout specifies the timeout for connection establishment
	// for all new connections
	ConnectionTimeout time.Duration
	// SecOpts defines the security parameters
	SecOpts SecureOptions
	// KeepAliveConfig defines the keepalive parameters
	KeepAliveConfig *ServerKeepAliveConfig
	// MaxRecvMsgSize is the largest message in bytes the server will accept. Zero falls
	// back to the package-level MaxRecvMsgSize, the same rule ConnectionTimeout follows.
	MaxRecvMsgSize int
	// MaxSendMsgSize is the largest message in bytes the server will send. Zero falls back
	// to the package-level MaxSendMsgSize.
	MaxSendMsgSize int
	// StreamInterceptors specifies a list of interceptors to apply to
	// streaming RPCs.  They are executed in order.
	StreamInterceptors []grpc.StreamServerInterceptor
	// UnaryInterceptors specifies a list of interceptors to apply to unary
	// RPCs.  They are executed in order.
	UnaryInterceptors []grpc.UnaryServerInterceptor
	// Logger specifies the logger the server will use
	Logger logging.Logger
	// HealthCheckEnabled enables the gRPC Health Checking Protocol for the server
	HealthCheckEnabled bool
	// ServerStatsHandler, if set, observes the server's connections and RPCs, as an
	// OpenTelemetry handler does.
	ServerStatsHandler stats.Handler
}

// ClientConfig defines the parameters for configuring a Client instance
type ClientConfig struct {
	// SecOpts defines the security parameters
	SecOpts SecureOptions
	// KeepAliveConfig defines the keepalive parameters
	KeepAliveConfig *ClientKeepAliveConfig
	// MaxRecvMsgSize is the largest message in bytes the client will accept. Zero falls
	// back to the package-level MaxRecvMsgSize.
	MaxRecvMsgSize int
	// MaxSendMsgSize is the largest message in bytes the client will send. Zero falls back
	// to the package-level MaxSendMsgSize.
	MaxSendMsgSize int
	// Timeout specifies how long the client will block when attempting to
	// establish a connection
	Timeout time.Duration
	// AsyncConnect makes connection creation non blocking
	AsyncConnect bool
}

// Clone clones this ClientConfig
func (cc ClientConfig) Clone() ClientConfig {
	shallowClone := cc
	return shallowClone
}

// SecureOptions defines the security parameters (e.g. TLS) for a
// Server or Client instance
type SecureOptions struct {
	// VerifyCertificate, if not nil, is called after normal
	// certificate verification by either a TLS client or server.
	// If it returns a non-nil error, the handshake is aborted and that error results.
	//
	// Excluded from JSON: a callback is not configuration, and encoding/json rejects a func
	// field outright — even a nil one — which would make every enclosing type
	// unmarshalable. ConnectionConfig is persisted as JSON by the CLI, so this matters.
	VerifyCertificate func(rawCerts [][]byte, verifiedChains [][]*x509.Certificate) error `json:"-"`
	// PEM-encoded X509 public key to be used for TLS communication
	Certificate []byte
	// PEM-encoded private key to be used for TLS communication
	Key []byte
	// CertFile and KeyFile are the paths Certificate and Key were read from, when they came
	// from files. A listener with a positive ReloadInterval re-reads them every interval and
	// serves the new pair from the next handshake on. Server-side only.
	CertFile, KeyFile string
	// ReloadInterval is how often a listener re-reads CertFile and KeyFile; zero never does.
	// Server-side only.
	ReloadInterval time.Duration
	// Set of PEM-encoded X509 certificate authorities used by clients to
	// verify server certificates
	ServerRootCAs [][]byte
	// Set of PEM-encoded X509 certificate authorities used by servers to
	// verify client certificates
	ClientRootCAs [][]byte
	// Whether or not to use TLS for communication
	UseTLS bool
	// Whether or not TLS client must present certificates for authentication
	RequireClientCert bool
	// CipherSuites is a list of supported cipher suites for TLS
	CipherSuites []uint16
	// MinVersion is the lowest TLS version to negotiate, as a crypto/tls VersionTLS*
	// constant. Zero means tls.VersionTLS12 for both a dialled connection (via
	// [SecureOptions.TLSConfig]) and a listener (via the explicit fallback in
	// grpc/server.go's newServerFromListener).
	MinVersion uint16
	// MaxVersion is the highest TLS version to negotiate. Zero means tls.VersionTLS13 for
	// both a dialled connection (via [SecureOptions.TLSConfig]) and a listener (via the
	// explicit fallback in grpc/server.go's newServerFromListener); MinVersion has no
	// bearing on this default, so a floor set alone does not lower the ceiling. A listener
	// whose certificate is ML-DSA refuses to start below tls.VersionTLS13: Go's crypto/tls
	// negotiates ML-DSA only over TLS 1.3.
	MaxVersion uint16
	// TimeShift makes TLS handshakes time sampling shift to the past by a given duration
	TimeShift time.Duration
	// ServerNameOverride overrides the SNI name and, on clients that verify a host name, the
	// name verified in the server's certificate. Needed when dialling an IP address against a
	// certificate issued for a hostname. The websocket P2P client verifies no host name, so
	// there it sets only SNI. Client-side only; a TLS server ignores it.
	ServerNameOverride string
}

// serverKeepaliveOptions returns gRPC keepalive options for server.
func serverKeepaliveOptions(c *ServerKeepAliveConfig) []grpc.ServerOption {
	if c == nil {
		return nil
	}
	var serverOpts []grpc.ServerOption
	kap := keepalive.ServerParameters{
		MaxConnectionIdle:     c.MaxConnectionIdle,
		MaxConnectionAge:      c.MaxConnectionAge,
		MaxConnectionAgeGrace: c.MaxConnectionAgeGrace,
		Time:                  c.Time,
		Timeout:               c.Timeout,
	}
	serverOpts = append(serverOpts, grpc.KeepaliveParams(kap))
	if c.EnforcementPolicy != nil {
		kep := keepalive.EnforcementPolicy{
			MinTime:             c.EnforcementPolicy.MinTime,
			PermitWithoutStream: c.EnforcementPolicy.PermitWithoutStream,
		}
		serverOpts = append(serverOpts, grpc.KeepaliveEnforcementPolicy(kep))
	}
	return serverOpts
}

// clientKeepaliveOptions returns gRPC keepalive options for clients.
func clientKeepaliveOptions(c *ClientKeepAliveConfig) []grpc.DialOption {
	if c == nil {
		return nil
	}
	var dialOpts []grpc.DialOption
	kap := keepalive.ClientParameters{
		Time:                c.Time,
		Timeout:             c.Timeout,
		PermitWithoutStream: c.PermitWithoutStream,
	}
	dialOpts = append(dialOpts, grpc.WithKeepaliveParams(kap))
	return dialOpts
}
