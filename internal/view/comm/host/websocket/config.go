/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package websocket

import (
	"crypto"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/pem"
	"strings"
	"sync"
	"time"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/comm"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/tlsconfig"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
)

// websocketTLSKey is the configuration subtree holding this host's transport TLS.
const websocketTLSKey = "fsc.p2p.opts.websocket.tls"

type configService interface {
	GetString(key string) string
	GetPath(key string) string
	GetStringSlice(key string) []string
	GetBool(key string) bool
	IsSet(key string) bool
	TranslatePath(path string) string
	GetInt(key string) int
	GetDuration(key string) time.Duration
	RawSubtree(key string) (map[string]any, bool)
}

// Config is the websocket P2P host's view of its configuration.
type Config interface {
	ListenAddress() driver.PeerIPAddress
	ClientTLSConfig() (*tls.Config, error)
	ServerTLSConfig(caPoolProvider ExtraCAPoolProvider) (*tls.Config, error)
	CertPath() string
	MaxSubConns() int
	MaxRecvMsgSize() int
	MaxSendMsgSize() int
	ReadHeaderTimeout() time.Duration
	ReadTimeout() time.Duration
	WriteTimeout() time.Duration
	IdleTimeout() time.Duration
	CORSAllowedOrigins() []string
	// KeepaliveInterval and KeepaliveTimeout are the liveness check of every multiplexed
	// websocket, see ws.Keepalive. A zero interval disables it.
	KeepaliveInterval() time.Duration
	KeepaliveTimeout() time.Duration
}

const (
	// DefaultKeepaliveInterval is how often a websocket is pinged when
	// fsc.p2p.opts.websocket.keepalive.interval is unset.
	DefaultKeepaliveInterval = 30 * time.Second
	// DefaultKeepaliveTimeout is how long a pong may take when
	// fsc.p2p.opts.websocket.keepalive.timeout is unset or 0.
	DefaultKeepaliveTimeout = 10 * time.Second
	// minKeepaliveInterval is the shortest fsc.p2p.opts.websocket.keepalive.interval other
	// than 0. A value written without a unit, such as 30 for 30s, parses as nanoseconds and
	// would ping in a busy loop, so anything shorter is rejected.
	minKeepaliveInterval = time.Second
	// minKeepaliveTimeout is the shortest fsc.p2p.opts.websocket.keepalive.timeout other
	// than 0, for the same reason: a timeout of 10 meant as 10s would close every websocket
	// whose pong takes more than 10 nanoseconds.
	minKeepaliveTimeout = time.Second
)

// ExtraCAPoolProvider supplies trust anchors discovered at runtime rather than configured.
// The websocket host uses it to trust the identity certificates of known peers, so an empty
// configured CA pool is normal for this surface. Entries that are not PEM certificates are
// ignored. ExtraCAs is called for every inbound handshake and every outbound stream, so it
// must be safe for concurrent use. Callers may keep the returned slice and compare it with
// later results, so a provider must not modify a slice, or the entries in it, after returning
// it.
type ExtraCAPoolProvider interface {
	ExtraCAs() [][]byte
}

// NewConfig returns the websocket P2P configuration, resolving
// fsc.p2p.opts.websocket.tls through [tlsconfig] so an unknown key under it is an error
// rather than a silent discard. identityKey is the fsc.identity private key when it is not in
// fsc.identity.key.file, such as a key in an HSM, and nil when it is; the host then signs its
// TLS handshakes with identityKey.
//
// The transport keypair is fsc.identity and CANNOT be a separate credential:
// the peer ID a host announces is derived from the public key of its verified TLS
// certificate ([ws.expectedPeerIDFromRequest]). The server rejects any connection whose
// claimed peer ID does not match the client certificate, and the client rejects any server
// whose certificate does not match the peer ID it dialed. That binding is what prevents peer ID
// spoofing (issues #871, #1037), so the transport certificate and the application identity
// must remain the same key.
//
// The block therefore inherits nothing from fsc.tls: that block holds the listener
// certificate, which is a different credential and would break the binding.
func NewConfig(cs configService, identityKey crypto.Signer) (*config, error) {
	identityCertPath := cs.GetPath("fsc.identity.cert.file")

	keyFile := &tlsconfig.TLSFile{File: cs.GetPath("fsc.identity.key.file")}
	if identityKey != nil {
		keyFile = nil
	}
	serverTLS, clientTLS, err := tlsconfig.ResolveWebsocketP2P(cs, websocketTLSKey,
		&tlsconfig.TLSFile{File: identityCertPath}, keyFile)
	if err != nil {
		return nil, errors.WithMessagef(err, "failed resolving %s", websocketTLSKey)
	}

	maxSubConns := 100
	if cs.IsSet("fsc.p2p.opts.websocket.maxSubConns") {
		maxSubConns = cs.GetInt("fsc.p2p.opts.websocket.maxSubConns")
	}

	maxRecvMsgSize := comm.DefaultMaxMessageSize
	if cs.IsSet("fsc.p2p.maxRecvMsgSize") {
		if v := cs.GetInt("fsc.p2p.maxRecvMsgSize"); v > 0 {
			maxRecvMsgSize = v
		}
	}

	maxSendMsgSize := comm.DefaultMaxMessageSize
	if cs.IsSet("fsc.p2p.maxSendMsgSize") {
		if v := cs.GetInt("fsc.p2p.maxSendMsgSize"); v > 0 {
			maxSendMsgSize = v
		}
	}

	var corsAllowedOrigins []string
	if cs.IsSet("fsc.p2p.opts.websocket.corsAllowedOrigins") {
		raw := cs.GetString("fsc.p2p.opts.websocket.corsAllowedOrigins")
		if raw != "" {
			parts := strings.SplitSeq(raw, ",")
			for p := range parts {
				if s := strings.TrimSpace(p); s != "" {
					corsAllowedOrigins = append(corsAllowedOrigins, s)
				}
			}
		}
	}

	// An explicit 0 interval turns the keepalive off; unset keeps it on.
	keepaliveInterval := DefaultKeepaliveInterval
	if cs.IsSet("fsc.p2p.opts.websocket.keepalive.interval") {
		keepaliveInterval = cs.GetDuration("fsc.p2p.opts.websocket.keepalive.interval")
		if keepaliveInterval != 0 && keepaliveInterval < minKeepaliveInterval {
			return nil, errors.Errorf("fsc.p2p.opts.websocket.keepalive.interval [%s] must be 0 or at least %s", keepaliveInterval, minKeepaliveInterval)
		}
	}
	// An unset or 0 timeout uses the default.
	keepaliveTimeout := DefaultKeepaliveTimeout
	if v := cs.GetDuration("fsc.p2p.opts.websocket.keepalive.timeout"); v != 0 {
		if v < minKeepaliveTimeout {
			return nil, errors.Errorf("fsc.p2p.opts.websocket.keepalive.timeout [%s] must be 0 or at least %s", v, minKeepaliveTimeout)
		}
		keepaliveTimeout = v
	}

	keyValue := cs.GetString("fsc.p2p.listenAddress")
	listenAddress, err := comm.ConvertAddress(keyValue)
	if err != nil {
		return nil, errors.Wrapf(err, "failed parsing fsc.p2p.listenAddress [%s]", keyValue)
	}

	return &config{
		listenAddress: listenAddress,
		// The APPLICATION identity, used for nodeID / ExtractPKI and resolver addressing.
		// Not a transport credential.
		identityCertPath:   identityCertPath,
		serverTLS:          serverTLS,
		clientTLS:          clientTLS,
		identityKey:        identityKey,
		maxSubConns:        maxSubConns,
		maxRecvMsgSize:     maxRecvMsgSize,
		maxSendMsgSize:     maxSendMsgSize,
		corsAllowedOrigins: corsAllowedOrigins,
		keepaliveInterval:  keepaliveInterval,
		keepaliveTimeout:   keepaliveTimeout,
	}, nil
}

type config struct {
	listenAddress driver.PeerIPAddress
	// identityCertPath is the APPLICATION identity certificate, used only to derive the
	// node's P2P identifier. It is never a transport credential.
	identityCertPath string
	// serverTLS and clientTLS carry the resolved TRANSPORT material for the inbound and
	// outbound directions.
	serverTLS grpcconn.SecureOptions
	clientTLS grpcconn.SecureOptions
	// identityKey signs the TLS handshakes in place of the Key of serverTLS and clientTLS
	// when it is set.
	identityKey        crypto.Signer
	maxSubConns        int
	maxRecvMsgSize     int
	maxSendMsgSize     int
	corsAllowedOrigins []string
	keepaliveInterval  time.Duration
	keepaliveTimeout   time.Duration

	serverRootCAPool *x509.CertPool
	clientRootCAPool *x509.CertPool
	mu               sync.RWMutex
}

// ListenAddress returns the address the P2P host listens on.
func (c *config) ListenAddress() driver.PeerIPAddress { return c.listenAddress }

// CertPath returns the path of the node's application identity certificate, from which
// the host derives its nodeID. It is deliberately NOT the transport certificate.
func (c *config) CertPath() string { return c.identityCertPath }

// MaxSubConns returns the maximum number of multiplexed sub-connections accepted per peer.
func (c *config) MaxSubConns() int { return c.maxSubConns }

// MaxRecvMsgSize returns the largest single payload accepted on a stream (fsc.p2p.maxRecvMsgSize). The physical websocket read limit is derived from it to
// account for base64 framing.
func (c *config) MaxRecvMsgSize() int { return c.maxRecvMsgSize }

// MaxSendMsgSize returns the largest single payload sent on a stream (fsc.p2p.maxSendMsgSize).
func (c *config) MaxSendMsgSize() int { return c.maxSendMsgSize }

// ReadHeaderTimeout returns how long the server waits for request headers.
func (*config) ReadHeaderTimeout() time.Duration { return 10 * time.Second }

// ReadTimeout returns how long the server waits to read a request.
func (*config) ReadTimeout() time.Duration { return 30 * time.Second }

// WriteTimeout returns how long the server allows for writing a response.
func (*config) WriteTimeout() time.Duration { return 30 * time.Second }

// IdleTimeout returns how long an idle connection is kept open.
func (*config) IdleTimeout() time.Duration { return 120 * time.Second }

// KeepaliveInterval returns how often a multiplexed websocket is pinged
// (fsc.p2p.opts.websocket.keepalive.interval); zero disables the keepalive.
func (c *config) KeepaliveInterval() time.Duration { return c.keepaliveInterval }

// KeepaliveTimeout returns how long a pong may take before a multiplexed websocket is closed
// (fsc.p2p.opts.websocket.keepalive.timeout).
func (c *config) KeepaliveTimeout() time.Duration { return c.keepaliveTimeout }

// CORSAllowedOrigins returns the origins permitted to open a websocket connection. An empty
// result disables CORS.
func (c *config) CORSAllowedOrigins() []string { return c.corsAllowedOrigins }

// ClientTLSConfig returns the TLS configuration for outbound connections, trusting only the
// configured root CAs. The crypto/tls package has no per-handshake hook for a client's trust
// anchors, so the host adds the extra CAs to a copy of this configuration for every outbound
// stream. TLS 1.3 is pinned. It returns nil when no TLS material is configured at all, and an
// error if the configured root CAs or the client keypair are invalid.
func (c *config) ClientTLSConfig() (*tls.Config, error) {
	c.mu.Lock()
	if c.serverRootCAPool == nil {
		pool, err := NewRootCAPoolFromPEM(c.clientTLS.ServerRootCAs)
		if err != nil {
			c.mu.Unlock()
			return nil, errors.Wrap(err, "failed to build client root CA pool")
		}
		c.serverRootCAPool = pool
	}
	serverRootCAPool := c.serverRootCAPool
	c.mu.Unlock()

	return newClientTLSConfig(serverRootCAPool, c.clientTLS, c.identityKey)
}

// ServerTLSConfig returns the TLS configuration for inbound connections. When mutual TLS is
// required the client CA pool is rebuilt from the provider on every handshake, so anchors it
// discovers later are trusted and anchors it withdraws are not. TLS 1.3 is pinned. It returns
// nil when no TLS material is configured, and an error if the configured root CAs or the server
// keypair are invalid.
func (c *config) ServerTLSConfig(caPoolProvider ExtraCAPoolProvider) (*tls.Config, error) {
	c.mu.Lock()
	if c.clientRootCAPool == nil {
		pool, err := NewRootCAPoolFromPEM(c.serverTLS.ClientRootCAs)
		if err != nil {
			c.mu.Unlock()
			return nil, errors.Wrap(err, "failed to build server root CA pool")
		}
		c.clientRootCAPool = pool
	}
	clientRootCAPool := c.clientRootCAPool
	c.mu.Unlock()

	return newServerTLSConfig(clientRootCAPool, c.serverTLS, c.identityKey, caPoolProvider)
}

func newClientTLSConfig(serverRootCAPool *x509.CertPool, opts grpcconn.SecureOptions, key crypto.Signer) (*tls.Config, error) {
	if serverRootCAPool == nil && len(opts.Certificate) == 0 && len(opts.Key) == 0 && key == nil {
		return nil, nil
	}

	if len(opts.Certificate) == 0 || (len(opts.Key) == 0 && key == nil) {
		return nil, errors.New("both client key and cert must be set for p2p TLS")
	}

	cert, err := keyPair(opts, key)
	if err != nil {
		return nil, errors.Wrap(err, "failed to load client x509 certificates for p2p TLS")
	}

	tlsConfig := &tls.Config{
		MinVersion:         tls.VersionTLS13,
		MaxVersion:         tls.VersionTLS13,
		RootCAs:            serverRootCAPool,
		ServerName:         opts.ServerNameOverride,
		InsecureSkipVerify: false,
		// Unlike Certificates, which crypto/tls only presents when the server's AcceptableCAs
		// list its issuer, this always presents the identity certificate and leaves the trust
		// decision to the server.
		GetClientCertificate: func(cri *tls.CertificateRequestInfo) (*tls.Certificate, error) {
			logger.Debugf("Server requested %d Acceptable CAs", len(cri.AcceptableCAs))

			for i, caDER := range cri.AcceptableCAs {
				// AcceptableCAs are raw DER-encoded Distinguished Names (DNs)
				// We can parse them to read the human-readable Subject
				var name pkix.RDNSequence
				if _, err := asn1.Unmarshal(caDER, &name); err == nil {
					logger.Debugf("  Acceptable CA %d: %s", i, name.String())
				} else {
					logger.Debugf("  Acceptable CA %d (raw hex): %x", i, caDER)
				}
			}
			return &cert, nil
		},
	}

	return tlsConfig, nil
}

func newServerTLSConfig(clientRootCAPool *x509.CertPool, opts grpcconn.SecureOptions, key crypto.Signer, caPoolProvider ExtraCAPoolProvider) (*tls.Config, error) {
	clientAuthRequired := opts.RequireClientCert
	if clientRootCAPool == nil && len(opts.Certificate) == 0 && len(opts.Key) == 0 && key == nil && caPoolProvider == nil {
		return nil, nil
	}

	if len(opts.Certificate) == 0 || (len(opts.Key) == 0 && key == nil) {
		return nil, errors.New("both server key and cert must be set for p2p TLS")
	}

	cert, err := keyPair(opts, key)
	if err != nil {
		return nil, errors.Wrap(err, "failed to load server x509 certificates for p2p TLS")
	}

	tlsConfig := &tls.Config{
		MinVersion:   tls.VersionTLS13,
		MaxVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{cert},
		// The extra CAs are added per handshake by GetConfigForClient. Adding them here too
		// would keep trusting the startup anchors whenever the provider has none left.
		ClientCAs: clientRootCAPool,
	}

	if !clientAuthRequired {
		return tlsConfig, nil
	}

	tlsConfig.ClientAuth = tls.RequireAndVerifyClientCert
	if caPoolProvider != nil {
		tlsConfig.GetConfigForClient = func(_ *tls.ClientHelloInfo) (*tls.Config, error) {
			pool := withExtraCAs(clientRootCAPool, caPoolProvider.ExtraCAs())
			if pool == clientRootCAPool {
				return tlsConfig, nil
			}
			conf := tlsConfig.Clone()
			conf.ClientCAs = pool
			return conf, nil
		}
	}

	return tlsConfig, nil
}

// keyPair returns the TLS certificate of opts: the PEM chain in opts.Certificate with the key
// in opts.Key, or with key when it is set.
func keyPair(opts grpcconn.SecureOptions, key crypto.Signer) (tls.Certificate, error) {
	if key == nil {
		return tls.X509KeyPair(opts.Certificate, opts.Key)
	}
	cert := tls.Certificate{PrivateKey: key}
	for rest := opts.Certificate; ; {
		var block *pem.Block
		if block, rest = pem.Decode(rest); block == nil {
			break
		}
		if block.Type == "CERTIFICATE" {
			cert.Certificate = append(cert.Certificate, block.Bytes)
		}
	}
	if len(cert.Certificate) == 0 {
		return tls.Certificate{}, errors.New("no PEM certificate found")
	}
	return cert, nil
}

// withExtraCAs returns pool extended with extraCAs. The configured pool is never modified: it
// is returned as is when there are no extra CAs, and cloned otherwise.
//
// Entries that are not PEM certificates are skipped. The extra CAs come from the endpoint
// service, whose resolver IDs are not all certificates (a node registers itself under its own
// ID, for example), and one such entry must not withdraw trust from every other peer. Skipping
// an entry never adds trust.
func withExtraCAs(pool *x509.CertPool, extraCAs [][]byte) *x509.CertPool {
	if len(extraCAs) == 0 {
		return pool
	}
	pool = pool.Clone()
	for _, extraCA := range extraCAs {
		if !pool.AppendCertsFromPEM(extraCA) {
			logger.Debugf("skipping extra CA that is not a PEM certificate")
		}
	}
	return pool
}

// NewRootCAPoolFromPEM builds a certificate pool from PEM material that has already been
// read, which is the form [tlsconfig] resolution produces.
func NewRootCAPoolFromPEM(rootCAs [][]byte) (*x509.CertPool, error) {
	caCertPool := x509.NewCertPool()
	for _, caCert := range rootCAs {
		if !caCertPool.AppendCertsFromPEM(caCert) {
			return nil, errors.New("failed to append cert: not a valid PEM block")
		}
	}
	return caCertPool, nil
}
