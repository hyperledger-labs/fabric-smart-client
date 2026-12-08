/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package grpc

import (
	"cmp"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/connectivity"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
)

var commLogger = logging.MustGetLogger()

// GetTLSCertHash computes SHA2-256 on tls certificate
func GetTLSCertHash(cert *tls.Certificate) ([]byte, error) {
	if cert == nil || len(cert.Certificate) == 0 {
		return nil, nil
	}

	tlsCertHash := sha256.Sum256(cert.Certificate[0])
	return tlsCertHash[:], nil
}

// Client models a GRPC client
type Client struct {
	// TLS configuration used by the grpc.ClientConn
	tlsConfig *tls.Config
	// Options for setting up new connections
	dialOpts []grpc.DialOption
	// Duration for which to block while established a new connection
	timeout time.Duration
	// Whether NewConnection returns before the connection is ready
	asyncConnect bool
	// Maximum message size the client can receive
	maxRecvMsgSize int
	// Maximum message size the client can send
	maxSendMsgSize int
	// TODO: improve by providing grpc connection pool
	// Opened GRPC client connections to be closed
	grpcConns []*grpc.ClientConn
	// Mutex on grpcConns
	grpcCMux sync.Mutex
}

// NewGRPCClient creates a new implementation of Client given an address
// and client configuration
func NewGRPCClient(config ClientConfig) (*Client, error) {
	client := &Client{
		grpcConns: []*grpc.ClientConn{},
	}

	// parse secure options
	err := client.parseSecureOptions(config.SecOpts)
	if err != nil {
		return client, err
	}

	client.dialOpts = append(client.dialOpts, grpc.WithStatsHandler(otelgrpc.NewClientHandler()))
	// set keepalive
	client.dialOpts = append(client.dialOpts, ClientKeepaliveOptions(config.KeepAliveConfig)...)
	// Ignore any service config published in DNS: the endpoint configuration alone decides
	// how to connect. With a proxy configured, gRPC hands the unresolved address to the
	// proxy, as grpc.Dial did.
	client.dialOpts = append(client.dialOpts, grpc.WithDisableServiceConfig())
	client.timeout = config.Timeout
	client.asyncConnect = config.AsyncConnect
	// set send/recv message size, falling back to the package defaults
	client.maxRecvMsgSize = cmp.Or(config.MaxRecvMsgSize, MaxRecvMsgSize)
	client.maxSendMsgSize = cmp.Or(config.MaxSendMsgSize, MaxSendMsgSize)

	return client, nil
}

// CreateGRPCClient returns a client for the given endpoint, using its already-resolved TLS.
func CreateGRPCClient(config *ConnectionConfig) (*Client, error) {
	return NewGRPCClient(config.ClientConfig())
}

func (client *Client) parseSecureOptions(opts SecureOptions) error {
	// Mutual TLS without a keypair is a configuration mistake this client cannot recover
	// from, and it is worth naming here: SecureOptions reaching this path are not always
	// resolved by tlsconfig, which rejects the same combination at startup.
	if opts.RequireClientCert && (len(opts.Certificate) == 0 || len(opts.Key) == 0) {
		return errors.New("both Key and Certificate are required when using mutual TLS")
	}
	// A client presents its keypair only when mutual TLS is asked for. TLSConfig loads any
	// keypair it is handed, because for a listener that keypair is the server certificate —
	// so the client side has to withhold it here. tlsconfig.buildClient clears the same two
	// fields for the same reason, which is what makes an explicit clientAuthEnabled:false a
	// way to say "do not present a certificate to this endpoint".
	if !opts.RequireClientCert {
		opts.Certificate, opts.Key = nil, nil
	}
	cfg, err := opts.TLSConfig()
	if err != nil {
		return err
	}
	// TLSConfig disables session tickets, so a custom VerifyPeerCertificate cannot be
	// bypassed by resumption.
	client.tlsConfig = cfg
	return nil
}

// Timeout is how long NewConnection waits for a connection to become ready.
func (client *Client) Timeout() time.Duration {
	return client.timeout
}

// Certificate returns the tls.Certificate used to make TLS connections
// when client certificates are required by the server
func (client *Client) Certificate() tls.Certificate {
	cert := tls.Certificate{}
	if client.tlsConfig != nil && len(client.tlsConfig.Certificates) > 0 {
		cert = client.tlsConfig.Certificates[0]
	}
	return cert
}

// TLSEnabled is a flag indicating whether to use TLS for client
// connections
func (client *Client) TLSEnabled() bool {
	return client.tlsConfig != nil
}

// MutualTLSRequired is a flag indicating whether the client
// must send a certificate when making TLS connections
func (client *Client) MutualTLSRequired() bool {
	return client.tlsConfig != nil &&
		len(client.tlsConfig.Certificates) > 0
}

// SetMaxRecvMsgSize sets the maximum message size the client can receive
func (client *Client) SetMaxRecvMsgSize(size int) {
	client.maxRecvMsgSize = size
}

// SetMaxSendMsgSize sets the maximum message size the client can send
func (client *Client) SetMaxSendMsgSize(size int) {
	client.maxSendMsgSize = size
}

// SetServerRootCAs sets the list of authorities used to verify server
// certificates based on a list of PEM-encoded X509 certificate authorities
func (client *Client) SetServerRootCAs(serverRoots [][]byte) error {
	// NOTE: if no serverRoots are specified, the current cert pool will be
	// replaced with an empty one
	certPool := x509.NewCertPool()
	for _, root := range serverRoots {
		err := AddPemToCertPool(root, certPool)
		if err != nil {
			return errors.WithMessage(err, "error adding root certificate")
		}
	}
	client.tlsConfig.RootCAs = certPool
	return nil
}

// NewConnection returns a grpc.ClientConn for the target address. The server name used to
// verify the hostname on the server's certificate comes from SecureOptions.ServerNameOverride.
//
// The address is a gRPC target: without a resolver scheme it is a host:port that gRPC resolves
// through DNS, and the connection's Target is the address unchanged. The connection starts
// connecting at once. Unless AsyncConnect is set, NewConnection waits for it to become ready
// until ctx ends or Timeout passes, whichever comes first, and fails, closing it, then or as
// soon as the name does not resolve or an attempt fails to dial; the error then says only
// that the attempt failed. A failed TLS handshake is retried until the wait ends and the
// error then carries it. With AsyncConnect set, NewConnection does not wait and ignores ctx.
func (client *Client) NewConnection(ctx context.Context, address string) (*grpc.ClientConn, error) {
	if len(address) == 0 {
		return nil, errors.New("address is empty")
	}

	var dialOpts []grpc.DialOption
	dialOpts = append(dialOpts, client.dialOpts...)

	// set transport credentials and max send/recv message sizes
	// immediately before creating a connection in order to allow
	// SetServerRootCAs / SetMaxRecvMsgSize / SetMaxSendMsgSize
	//  to take effect on a per connection basis
	creds := insecure.NewCredentials()
	if client.tlsConfig != nil {
		creds = &DynamicClientCredentials{TLSConfig: client.tlsConfig}
	}
	handshakes := &handshakeRecorder{TransportCredentials: creds, last: &atomic.Pointer[error]{}}
	dialOpts = append(dialOpts, grpc.WithTransportCredentials(handshakes))

	dialOpts = append(dialOpts, grpc.WithDefaultCallOptions(
		grpc.MaxCallRecvMsgSize(client.maxRecvMsgSize),
		grpc.MaxCallSendMsgSize(client.maxSendMsgSize),
	))

	conn, err := grpc.NewClient(address, dialOpts...)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to create new connection to [%s]", address)
	}
	conn.Connect()
	if !client.asyncConnect {
		ctx, cancel := context.WithTimeout(ctx, client.timeout)
		defer cancel()
		if err := waitForReady(ctx, conn, handshakes); err != nil {
			_ = conn.Close()
			commLogger.Debugf("failed to create new connection to [%s]: [%s]", address, err)
			return nil, errors.Wrapf(err, "failed to create new connection to [%s]", address)
		}
	}

	client.grpcCMux.Lock()
	client.grpcConns = append(client.grpcConns, conn)
	client.grpcCMux.Unlock()
	return conn, nil
}

func (client *Client) Close() {
	commLogger.Debugf("closing %d grpc connections", len(client.grpcConns))
	for _, grpcCon := range client.grpcConns {
		if err := grpcCon.Close(); err != nil {
			commLogger.Warnf("unable to close grpc conn but continue. Reason: %s", err.Error())
		}
	}
}

// waitForReady waits until conn is ready, as grpc.Dial did with WithBlock and
// FailOnNonTempDialError: an idle conn is reconnected, an attempt that failed before its
// handshake, such as a name that does not resolve or a refused connection, ends the wait at
// once, and a failed TLS handshake is retried until ctx ends. grpc does not expose why an attempt failed, so the error carries the last
// handshake error that handshakes recorded, if any.
func waitForReady(ctx context.Context, conn *grpc.ClientConn, handshakes *handshakeRecorder) error {
	for {
		state := conn.GetState()
		switch state {
		case connectivity.Idle:
			conn.Connect()
		case connectivity.Ready:
			return nil
		case connectivity.TransientFailure:
			if handshakes.lastErr() == nil {
				return errors.New("connection attempt failed")
			}
		}
		if !conn.WaitForStateChange(ctx, state) {
			return errors.Join(ctx.Err(), handshakes.lastErr())
		}
	}
}
