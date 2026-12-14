/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package grpcconn_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"log"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/hyperledger-labs/fabric-smart-client/internal/tlsgen"
	vmock "github.com/hyperledger-labs/fabric-smart-client/internal/view/mock"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/sig/sigtest"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn/testpb"
)

// badPEM is a truncated certificate: the PEM block decodes, its DER does not.
var badPEM = `-----BEGIN CERTIFICATE-----
MIICRDCCAemgAwIBAgIJALwW//dz2ZBvMAoGCCqGSM49BAMCMH4xCzAJBgNVBAYT
AlVTMRMwEQYDVQQIDApDYWxpZm9ybmlhMRYwFAYDVQQHDA1TYW4gRnJhbmNpc2Nv
MRgwFgYDVQQKDA9MaW51eEZvdW5kYXRpb24xFDASBgNVBAsMC0h5cGVybGVkZ2Vy
MRIwEAYDVQQDDAlsb2NhbGhvc3QwHhcNMTYxMjA0MjIzMDE4WhcNMjYxMjAyMjIz
MDE4WjB+MQswCQYDVQQGEwJVUzETMBEGA1UECAwKQ2FsaWZvcm5pYTEWMBQGA1UE
BwwNU2FuIEZyYW5jaXNjbzEYMBYGA1UECgwPTGludXhGb3VuZGF0aW9uMRQwEgYD
VQQLDAtIeXBlcmxlZGdlcjESMBAGA1UEAwwJbG9jYWxob3N0MFkwEwYHKoZIzj0C
-----END CERTIFICATE-----
`

// testOrgs holds numOrgs organizations, generated when the test binary starts so
// that no key material is committed and nothing in the repository can expire.
var testOrgs []testOrg

// serverCertPEM and serverKeyPEM are a server certificate for localhost and
// 127.0.0.1. Tests that run a single TLS server trust the certificate itself as root.
var serverCertPEM, serverKeyPEM []byte

func init() {
	for range numOrgs {
		ca, err := tlsgen.NewCA()
		if err != nil {
			log.Fatalf("failed to create test CA: %s", err)
		}
		org, err := newOrg(ca, numChildOrgs)
		if err != nil {
			log.Fatalf("failed to generate test organizations: %s", err)
		}
		testOrgs = append(testOrgs, org)
	}
	serverCertPEM, serverKeyPEM = testOrgs[0].serverCerts[0].certPEM, testOrgs[0].serverCerts[0].keyPEM
}

// test servers to be registered with the GRPCServer
type emptyServiceServer struct {
	testpb.UnsafeEmptyServiceServer
}

func (*emptyServiceServer) EmptyCall(context.Context, *testpb.Empty) (*testpb.Empty, error) {
	return new(testpb.Empty), nil
}

func (*emptyServiceServer) EmptyStream(stream testpb.EmptyService_EmptyStreamServer) error {
	for {
		_, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := stream.Send(&testpb.Empty{}); err != nil {
			return err
		}

	}
}

// invoke the EmptyCall RPC
func invokeEmptyCall(address string, dialOptions ...grpc.DialOption) (*testpb.Empty, error) {
	// ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	// defer cancel()
	// create GRPC client conn
	clientConn, err := grpc.NewClient(address, dialOptions...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = clientConn.Close() }()

	// create GRPC client
	client := testpb.NewEmptyServiceClient(clientConn)

	// invoke service
	empty, err := client.EmptyCall(context.Background(), new(testpb.Empty))
	if err != nil {
		return nil, err
	}

	return empty, nil
}

func invokeEmptyStream(address string, dialOptions ...grpc.DialOption) (*testpb.Empty, error) {
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()
	// create GRPC client conn
	clientConn, err := grpc.NewClient(address, dialOptions...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = clientConn.Close() }()

	stream, err := testpb.NewEmptyServiceClient(clientConn).EmptyStream(ctx)
	if err != nil {
		return nil, err
	}

	var msg *testpb.Empty
	var streamErr error

	waitc := make(chan struct{})
	go func() {
		for {
			in, err := stream.Recv()
			if errors.Is(err, io.EOF) {
				close(waitc)
				return
			}
			if err != nil {
				streamErr = err
				close(waitc)
				return
			}
			msg = in
		}
	}()

	// TestServerInterceptors adds an interceptor that does not call the target
	// StreamHandler and returns an error so Send can return with an io.EOF since
	// the server side has already terminated. Whether or not we get an error
	// depends on timing.
	err = stream.Send(&testpb.Empty{})
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, errors.Errorf("stream send failed: %s", err)
	}

	_ = stream.CloseSend()
	<-waitc
	return msg, streamErr
}

const (
	numOrgs        = 2
	numChildOrgs   = 2
	numServerCerts = 2
)

type testServer struct {
	config grpcconn.ServerConfig
}

type serverCert struct {
	keyPEM  []byte
	certPEM []byte
}

type testOrg struct {
	rootCA      []byte
	serverCerts []serverCert
	clientCerts []tls.Certificate
	childOrgs   []testOrg
}

// return *X509.CertPool for the rootCA of the org
func (org *testOrg) rootCertPool() *x509.CertPool {
	certPool := x509.NewCertPool()
	certPool.AppendCertsFromPEM(org.rootCA)
	return certPool
}

// return testServers for the org
func (org *testOrg) testServers(clientRootCAs [][]byte) []testServer {
	clientRootCAs = append(clientRootCAs, org.rootCA)

	// loop through the serverCerts and create testServers
	testServers := []testServer{}
	for _, serverCert := range org.serverCerts {
		testServer := testServer{
			grpcconn.ServerConfig{
				ConnectionTimeout:  250 * time.Millisecond,
				HealthCheckEnabled: true,
				SecOpts: grpcconn.SecureOptions{
					UseTLS:            true,
					Certificate:       serverCert.certPEM,
					Key:               serverCert.keyPEM,
					RequireClientCert: true,
					ClientRootCAs:     clientRootCAs,
				},
			},
		}
		testServers = append(testServers, testServer)
	}
	return testServers
}

// return trusted clients for the org
func (org *testOrg) trustedClients(serverRootCAs [][]byte) []*tls.Config {
	// if we have any additional server root CAs add them to the certPool
	certPool := org.rootCertPool()
	for _, serverRootCA := range serverRootCAs {
		certPool.AppendCertsFromPEM(serverRootCA)
	}

	// loop through the clientCerts and create tls.Configs
	trustedClients := []*tls.Config{}
	for _, clientCert := range org.clientCerts {
		trustedClient := &tls.Config{
			Certificates: []tls.Certificate{clientCert},
			RootCAs:      certPool,
		}
		trustedClients = append(trustedClients, trustedClient)
	}
	return trustedClients
}

// createCertPool creates an x509.CertPool from an array of PEM-encoded certificates
func createCertPool(rootCAs [][]byte) (*x509.CertPool, error) {
	certPool := x509.NewCertPool()
	for _, rootCA := range rootCAs {
		if !certPool.AppendCertsFromPEM(rootCA) {
			return nil, errors.New("Failed to load root certificates")
		}
	}
	return certPool, nil
}

// newOrg returns an organization rooted at ca with numServerCerts server and
// client certificates, and numChildren child organizations rooted at
// intermediate CAs that ca signs.
func newOrg(ca tlsgen.CA, numChildren int) (testOrg, error) {
	org := testOrg{rootCA: ca.CertBytes()}
	for range numServerCerts {
		server, err := ca.NewServerCertKeyPair("localhost", "127.0.0.1")
		if err != nil {
			return testOrg{}, err
		}
		org.serverCerts = append(org.serverCerts, serverCert{keyPEM: server.Key, certPEM: server.Cert})

		client, err := ca.NewClientCertKeyPair()
		if err != nil {
			return testOrg{}, err
		}
		clientCert, err := tls.X509KeyPair(client.Cert, client.Key)
		if err != nil {
			return testOrg{}, err
		}
		org.clientCerts = append(org.clientCerts, clientCert)
	}
	for range numChildren {
		childCA, err := ca.NewIntermediateCA()
		if err != nil {
			return testOrg{}, err
		}
		child, err := newOrg(childCA, 0)
		if err != nil {
			return testOrg{}, err
		}
		org.childOrgs = append(org.childOrgs, child)
	}
	return org, nil
}

func TestNewServerInvalidParameters(t *testing.T) {
	t.Parallel()

	// missing address
	_, err := grpcconn.NewServer(
		"",
		grpcconn.ServerConfig{
			HealthCheckEnabled: true,
			SecOpts:            grpcconn.SecureOptions{UseTLS: false},
		},
	)
	require.EqualError(t, err, "missing address parameter")

	// missing port
	_, err = grpcconn.NewServer(
		"abcdef",
		grpcconn.ServerConfig{
			HealthCheckEnabled: true,
			SecOpts:            grpcconn.SecureOptions{UseTLS: false},
		},
	)
	require.Error(t, err, "Expected error with missing port")
	require.Contains(t, err.Error(), "missing port in address")

	// bad port
	_, err = grpcconn.NewServer(
		"127.0.0.1:1BBB",
		grpcconn.ServerConfig{
			HealthCheckEnabled: true,
			SecOpts:            grpcconn.SecureOptions{UseTLS: false},
		},
	)
	// check for possible errors based on platform and Go release
	msgs := []string{
		"listen tcp: lookup tcp/1BBB: nodename nor servname provided, or not known",
		"listen tcp: unknown port tcp/1BBB",
		"listen tcp: lookup tcp/1BBB: unknown port",
		"listen tcp: lookup tcp/1BBB: Servname not supported for ai_socktype",
	}
	require.Error(t, err, "[%s], [%s] [%s] or [%s] expected", msgs[0], msgs[1], msgs[2], msgs[3])
	require.Condition(t, func() bool {
		for _, msg := range msgs {
			if strings.Contains(err.Error(), msg) {
				return true
			}
		}
		return false
	}, "unexpected error: %v", err)

	// bad hostname
	_, err = grpcconn.NewServer(
		"hostdoesnotexist.localdomain:9050",
		grpcconn.ServerConfig{
			HealthCheckEnabled: true,
			SecOpts:            grpcconn.SecureOptions{UseTLS: false},
		},
	)
	// We cannot check for a specific error message due to the fact that some
	// systems will automatically resolve unknown host names to a "search"
	// address so we just check to make sure that an error was returned
	require.Error(t, err, "error expected")

	// address in use
	lis := createListener(t)
	_, err = grpcconn.NewServerFromListener(
		lis,
		grpcconn.ServerConfig{
			HealthCheckEnabled: true,
			SecOpts:            grpcconn.SecureOptions{UseTLS: false},
		},
	)
	require.NoError(t, err, "failed to create grpc server")

	_, err = grpcconn.NewServer(
		lis.Addr().String(),
		grpcconn.ServerConfig{
			HealthCheckEnabled: true,
			SecOpts:            grpcconn.SecureOptions{UseTLS: false},
		},
	)
	require.Error(t, err)
	msgs = []string{
		"address already in use",
		"Only one usage of each socket address",
	}
	require.Condition(t, func() bool {
		for _, msg := range msgs {
			if strings.Contains(err.Error(), msg) {
				return true
			}
		}
		return false
	}, "unexpected error: %v", err)

	// missing server Certificate
	_, err = grpcconn.NewServerFromListener(
		lis,
		grpcconn.ServerConfig{
			HealthCheckEnabled: true,
			SecOpts:            grpcconn.SecureOptions{UseTLS: true, Key: []byte{}},
		},
	)
	require.EqualError(t, err, "serverConfig.SecOpts must contain both Key and Certificate when UseTLS is true")

	// missing server Key
	_, err = grpcconn.NewServerFromListener(
		lis,
		grpcconn.ServerConfig{
			HealthCheckEnabled: true,
			SecOpts: grpcconn.SecureOptions{
				UseTLS:      true,
				Certificate: []byte{},
			},
		},
	)
	require.EqualError(t, err, "serverConfig.SecOpts must contain both Key and Certificate when UseTLS is true")

	// bad server Key
	_, err = grpcconn.NewServerFromListener(
		lis,
		grpcconn.ServerConfig{
			HealthCheckEnabled: true,
			SecOpts: grpcconn.SecureOptions{
				UseTLS:      true,
				Certificate: serverCertPEM,
				Key:         []byte{},
			},
		},
	)
	require.ErrorContains(t, err, "tls: failed to find any PEM data in key input")

	// bad server Certificate
	_, err = grpcconn.NewServerFromListener(
		lis,
		grpcconn.ServerConfig{
			HealthCheckEnabled: true,
			SecOpts: grpcconn.SecureOptions{
				UseTLS:      true,
				Certificate: []byte{},
				Key:         serverKeyPEM,
			},
		},
	)
	require.ErrorContains(t, err, "tls: failed to find any PEM data in certificate input")

	srv, err := grpcconn.NewServerFromListener(
		lis,
		grpcconn.ServerConfig{
			HealthCheckEnabled: true,
			SecOpts: grpcconn.SecureOptions{
				UseTLS:            true,
				Certificate:       serverCertPEM,
				Key:               serverKeyPEM,
				RequireClientCert: true,
			},
		},
	)
	require.NoError(t, err)

	badRootCAs := [][]byte{[]byte(badPEM)}
	err = srv.SetClientRootCAs(badRootCAs)
	require.EqualError(t, err, "failed to set client root certificate(s): x509: malformed certificate")
}

func TestNewServer(t *testing.T) {
	t.Parallel()

	srv, err := grpcconn.NewServer(
		"127.0.0.1:0",
		grpcconn.ServerConfig{
			HealthCheckEnabled: true,
			SecOpts:            grpcconn.SecureOptions{UseTLS: false},
		},
	)
	require.NoError(t, err, "failed to create new GRPC server")
	testAddress := srv.Address()

	// resolve the address
	addr, err := net.ResolveTCPAddr("tcp", testAddress)
	require.NoError(t, err)

	// make sure our properties are as expected
	assert.Equal(t, srv.Address(), addr.String())
	assert.Equal(t, srv.Listener().Addr().String(), addr.String())
	assert.False(t, srv.TLSEnabled())
	assert.False(t, srv.MutualTLSRequired())

	// register the GRPC test server
	testpb.RegisterEmptyServiceServer(srv.Server(), &emptyServiceServer{})

	// start the server
	go func() { _ = srv.Start() }()
	defer func() { _ = srv.Stop(context.Background()) }()

	waitServerReady(t, testAddress, grpc.WithTransportCredentials(insecure.NewCredentials()))

	// invoke the EmptyCall service
	_, err = invokeEmptyCall(testAddress, grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err, "failed to invoke the EmptyCall service")
}

func TestNewServerFromListener(t *testing.T) {
	t.Parallel()

	// create our listener
	lis := createListener(t)
	testAddress := lis.Addr().String()

	srv, err := grpcconn.NewServerFromListener(
		lis,
		grpcconn.ServerConfig{
			HealthCheckEnabled: true,
			SecOpts:            grpcconn.SecureOptions{UseTLS: false},
		},
	)
	require.NoError(t, err, "failed to create new GRPC server")

	assert.Equal(t, srv.Address(), testAddress)
	assert.Equal(t, srv.Listener().Addr().String(), testAddress)
	assert.False(t, srv.TLSEnabled())
	assert.False(t, srv.MutualTLSRequired())

	// register the GRPC test server
	testpb.RegisterEmptyServiceServer(srv.Server(), &emptyServiceServer{})

	// start the server
	go func() { _ = srv.Start() }()
	defer func() { _ = srv.Stop(context.Background()) }()

	waitServerReady(t, testAddress, grpc.WithTransportCredentials(insecure.NewCredentials()))

	// invoke the EmptyCall service
	_, err = invokeEmptyCall(testAddress, grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err, "client failed to invoke the EmptyCall service")
}

func TestNewSecureGRPCServer(t *testing.T) {
	t.Parallel()

	// create our listener
	lis := createListener(t)
	testAddress := lis.Addr().String()

	srv, err := grpcconn.NewServerFromListener(lis, grpcconn.ServerConfig{
		ConnectionTimeout:  250 * time.Millisecond,
		HealthCheckEnabled: true,
		SecOpts: grpcconn.SecureOptions{
			UseTLS:      true,
			Certificate: serverCertPEM,
			Key:         serverKeyPEM,
		},
	},
	)
	require.NoError(t, err, "failed to create new grpc server")

	// make sure our properties are as expected
	assert.Equal(t, srv.Address(), testAddress)
	assert.Equal(t, srv.Listener().Addr().String(), testAddress)
	assert.True(t, srv.TLSEnabled())
	assert.False(t, srv.MutualTLSRequired())

	cert, err := tls.X509KeyPair(serverCertPEM, serverKeyPEM)
	require.NoError(t, err)
	require.Equal(t, srv.ServerCertificate(), cert)

	// register the GRPC test server
	testpb.RegisterEmptyServiceServer(srv.Server(), &emptyServiceServer{})

	// start the server
	go func() { _ = srv.Start() }()
	t.Cleanup(func() { _ = srv.Stop(context.Background()) })

	// create the client credentials
	certPool := x509.NewCertPool()
	if !certPool.AppendCertsFromPEM(serverCertPEM) {
		t.Fatal("Failed to append certificate to client credentials")
	}
	creds := credentials.NewClientTLSFromCert(certPool, "")

	waitServerReady(t, testAddress, grpc.WithTransportCredentials(creds))

	// invoke the EmptyCall service
	_, err = invokeEmptyCall(testAddress, grpc.WithTransportCredentials(creds))
	require.NoError(t, err, "client failed to invoke the EmptyCall service")

	tlsVersions := map[string]uint16{
		"TLS10": tls.VersionTLS10,
		"TLS11": tls.VersionTLS11,
	}
	for name, version := range tlsVersions {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			creds := credentials.NewTLS(&tls.Config{RootCAs: certPool, MinVersion: version, MaxVersion: version})
			_, err := invokeEmptyCall(testAddress, grpc.WithTransportCredentials(creds))
			require.Error(t, err, "should not have been able to connect with TLS version < 1.2")
			errMsg := err.Error()
			require.True(t,
				strings.Contains(errMsg, "connection refused") ||
					strings.Contains(errMsg, "protocol version not supported"),
				"expected connection refused or protocol version not supported, got: %s", errMsg,
			)
		})
	}

	t.Run("CeilingDefaultsToTLS13", func(t *testing.T) {
		t.Parallel()

		// secureConfig above set neither MinVersion nor MaxVersion, so the listener's
		// default ceiling is TLS 1.3.
		conn, err := tls.Dial("tcp", testAddress, &tls.Config{
			RootCAs:    certPool,
			MinVersion: tls.VersionTLS12,
			MaxVersion: tls.VersionTLS13,
		})
		require.NoError(t, err)
		defer func() { _ = conn.Close() }()
		require.NoError(t, conn.Handshake())
		require.Equal(t, uint16(tls.VersionTLS13), conn.ConnectionState().Version)
	})
}

// TestNewServerVersionRange pins the rules server.go applies before building a
// listener's TLS config: an explicit MaxVersion wins, an unconfigured one defaults
// straight to TLS 1.3 rather than falling back through MinVersion, the combined range is
// validated at startup rather than left to fail every handshake later, and a listener
// serving an ML-DSA certificate refuses to start below a TLS 1.3 ceiling.
func TestNewServerVersionRange(t *testing.T) {
	t.Parallel()

	certPool := x509.NewCertPool()
	require.True(t, certPool.AppendCertsFromPEM(serverCertPEM))

	t.Run("minVersion alone does not invert the range", func(t *testing.T) {
		t.Parallel()
		lis := createListener(t)
		testAddress := lis.Addr().String()

		srv, err := grpcconn.NewServerFromListener(lis, grpcconn.ServerConfig{
			SecOpts: grpcconn.SecureOptions{
				UseTLS:      true,
				Certificate: serverCertPEM,
				Key:         serverKeyPEM,
				MinVersion:  tls.VersionTLS13,
			},
		})
		require.NoError(t, err)
		go func() { _ = srv.Start() }()
		t.Cleanup(func() { _ = srv.Stop(context.Background()) })

		// MinVersion raised to the package's default ceiling must not make
		// validateVersionRange see an inverted range.
		conn, err := tls.Dial("tcp", testAddress, &tls.Config{
			RootCAs:    certPool,
			MinVersion: tls.VersionTLS13,
			MaxVersion: tls.VersionTLS13,
		})
		require.NoError(t, err, "a Min-only override should still yield a usable (non-inverted) range")
		defer func() { _ = conn.Close() }()
		require.NoError(t, conn.Handshake())
		require.Equal(t, uint16(tls.VersionTLS13), conn.ConnectionState().Version)
	})

	t.Run("a floor below TLS 1.2 is rejected at startup", func(t *testing.T) {
		t.Parallel()
		lis := createListener(t)

		_, err := grpcconn.NewServerFromListener(lis, grpcconn.ServerConfig{
			SecOpts: grpcconn.SecureOptions{
				UseTLS:      true,
				Certificate: serverCertPEM,
				Key:         serverKeyPEM,
				MinVersion:  tls.VersionTLS10,
			},
		})
		require.ErrorContains(t, err, "minVersion")
	})

	t.Run("an unconfigured range resolves to TLS 1.2–1.3", func(t *testing.T) {
		t.Parallel()
		lis := createListener(t)
		testAddress := lis.Addr().String()

		// SecOpts sets neither MinVersion nor MaxVersion, the case every deployment
		// that omits both from its tls block reaches.
		srv, err := grpcconn.NewServerFromListener(lis, grpcconn.ServerConfig{
			SecOpts: grpcconn.SecureOptions{
				UseTLS:      true,
				Certificate: serverCertPEM,
				Key:         serverKeyPEM,
			},
		})
		require.NoError(t, err)
		go func() { _ = srv.Start() }()
		t.Cleanup(func() { _ = srv.Stop(context.Background()) })

		// A default client (no MinVersion/MaxVersion set) negotiates the highest
		// version both ends support, 1.3 on both the client's side and the
		// listener's.
		conn, err := tls.Dial("tcp", testAddress, &tls.Config{RootCAs: certPool})
		require.NoError(t, err)
		defer func() { _ = conn.Close() }()
		require.NoError(t, conn.Handshake())
		require.Equal(t, uint16(tls.VersionTLS13), conn.ConnectionState().Version)
	})

	t.Run("a TLS 1.2-only client still connects", func(t *testing.T) {
		t.Parallel()
		lis := createListener(t)
		testAddress := lis.Addr().String()

		srv, err := grpcconn.NewServerFromListener(lis, grpcconn.ServerConfig{
			SecOpts: grpcconn.SecureOptions{
				UseTLS:      true,
				Certificate: serverCertPEM,
				Key:         serverKeyPEM,
			},
		})
		require.NoError(t, err)
		go func() { _ = srv.Start() }()
		t.Cleanup(func() { _ = srv.Stop(context.Background()) })

		conn, err := tls.Dial("tcp", testAddress, &tls.Config{
			RootCAs:    certPool,
			MaxVersion: tls.VersionTLS12,
		})
		require.NoError(t, err)
		defer func() { _ = conn.Close() }()
		require.NoError(t, conn.Handshake())
		require.Equal(t, uint16(tls.VersionTLS12), conn.ConnectionState().Version)
	})

	t.Run("an explicit maxVersion rejects a TLS-1.3-only client", func(t *testing.T) {
		t.Parallel()
		lis := createListener(t)
		testAddress := lis.Addr().String()

		// Prove the ceiling is enforced, not just that both sides happened to prefer
		// 1.2: an ordinary ECDSA listener capped at 1.2 must refuse a client that will
		// only speak 1.3.
		srv, err := grpcconn.NewServerFromListener(lis, grpcconn.ServerConfig{
			SecOpts: grpcconn.SecureOptions{
				UseTLS:      true,
				Certificate: serverCertPEM,
				Key:         serverKeyPEM,
				MaxVersion:  tls.VersionTLS12,
			},
		})
		require.NoError(t, err)
		go func() { _ = srv.Start() }()
		t.Cleanup(func() { _ = srv.Stop(context.Background()) })

		_, err = tls.Dial("tcp", testAddress, &tls.Config{
			RootCAs:    certPool,
			MinVersion: tls.VersionTLS13,
			MaxVersion: tls.VersionTLS13,
		})
		require.Error(t, err, "a TLS-1.3-only client must be rejected by a listener capped at 1.2")
	})

	t.Run("serves an ML-DSA certificate", func(t *testing.T) {
		t.Parallel()
		lis := createListener(t)
		testAddress := lis.Addr().String()

		certPEM, keyPEM := sigtest.NewKeyPair(t, sigtest.MLDSA65)
		cert, err := tls.X509KeyPair(certPEM, keyPEM)
		require.NoError(t, err)

		srv, err := grpcconn.NewServerFromListener(lis, grpcconn.ServerConfig{
			SecOpts: grpcconn.SecureOptions{
				UseTLS:      true,
				Certificate: certPEM,
				Key:         keyPEM,
			},
		})
		require.NoError(t, err)
		go func() { _ = srv.Start() }()
		t.Cleanup(func() { _ = srv.Stop(context.Background()) })

		// sigtest's self-signed certificate carries no SAN and no validity window
		// (see sigtest.NewKeyPair), so the client pins it by its raw bytes instead of
		// building a chain through RootCAs the way a CA-issued deployment cert would.
		conn, err := tls.Dial("tcp", testAddress, &tls.Config{
			InsecureSkipVerify: true, //nolint:gosec // pinned below via VerifyConnection
			VerifyConnection: func(cs tls.ConnectionState) error {
				if len(cs.PeerCertificates) > 0 && bytes.Equal(cs.PeerCertificates[0].Raw, cert.Leaf.Raw) {
					return nil
				}
				return errors.New("unexpected peer certificate")
			},
		})
		require.NoError(t, err)
		defer func() { _ = conn.Close() }()
		require.NoError(t, conn.Handshake())
		require.Equal(t, x509.MLDSA, conn.ConnectionState().PeerCertificates[0].PublicKeyAlgorithm)
	})

	t.Run("rejects an ML-DSA certificate under a TLS 1.2 ceiling", func(t *testing.T) {
		t.Parallel()
		lis := createListener(t)

		certPEM, keyPEM := sigtest.NewKeyPair(t, sigtest.MLDSA65)

		_, err := grpcconn.NewServerFromListener(lis, grpcconn.ServerConfig{
			SecOpts: grpcconn.SecureOptions{
				UseTLS:      true,
				Certificate: certPEM,
				Key:         keyPEM,
				MaxVersion:  tls.VersionTLS12,
			},
		})
		require.ErrorContains(t, err, "TLS 1.3")
	})

	t.Run("an explicit maxVersion still wins over minVersion", func(t *testing.T) {
		t.Parallel()
		lis := createListener(t)
		testAddress := lis.Addr().String()

		srv, err := grpcconn.NewServerFromListener(lis, grpcconn.ServerConfig{
			SecOpts: grpcconn.SecureOptions{
				UseTLS:      true,
				Certificate: serverCertPEM,
				Key:         serverKeyPEM,
				MinVersion:  tls.VersionTLS12,
				MaxVersion:  tls.VersionTLS13,
			},
		})
		require.NoError(t, err)
		go func() { _ = srv.Start() }()
		t.Cleanup(func() { _ = srv.Stop(context.Background()) })

		conn, err := tls.Dial("tcp", testAddress, &tls.Config{
			RootCAs:    certPool,
			MinVersion: tls.VersionTLS13,
			MaxVersion: tls.VersionTLS13,
		})
		require.NoError(t, err)
		defer func() { _ = conn.Close() }()
		require.NoError(t, conn.Handshake())
		require.Equal(t, uint16(tls.VersionTLS13), conn.ConnectionState().Version)
	})
}

func TestVerifyCertificateCallback(t *testing.T) {
	t.Parallel()

	ca, err := tlsgen.NewCA()
	require.NoError(t, err)

	authorizedClientKeyPair, err := ca.NewClientCertKeyPair()
	require.NoError(t, err)

	notAuthorizedClientKeyPair, err := ca.NewClientCertKeyPair()
	require.NoError(t, err)

	serverKeyPair, err := ca.NewServerCertKeyPair("127.0.0.1")
	require.NoError(t, err)

	verifyFunc := func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
		if bytes.Equal(rawCerts[0], authorizedClientKeyPair.TLSCert.Raw) {
			return nil
		}
		return errors.New("certificate mismatch")
	}

	probeTLS := func(endpoint string, clientKeyPair *tlsgen.CertKeyPair) error {
		cert, err := tls.X509KeyPair(clientKeyPair.Cert, clientKeyPair.Key)
		if err != nil {
			return err
		}
		tlsCfg := &tls.Config{
			Certificates: []tls.Certificate{cert},
			RootCAs:      x509.NewCertPool(),
			// Under TLS 1.3, the server verifies the client's certificate after the
			// client has already sent its Finished message, so Dial returns success
			// and the rejection alert only surfaces on the connection's first use.
			// Pin to 1.2, where the rejection is synchronous, to keep testing
			// VerifyCertificate rather than TLS 1.3's handshake timing.
			MaxVersion: tls.VersionTLS12,
		}
		tlsCfg.RootCAs.AppendCertsFromPEM(ca.CertBytes())

		conn, err := tls.Dial("tcp", endpoint, tlsCfg)
		if err != nil {
			return err
		}
		_ = conn.Close()
		return nil
	}

	gRPCServer, err := grpcconn.NewServer("127.0.0.1:", grpcconn.ServerConfig{
		HealthCheckEnabled: true,
		SecOpts: grpcconn.SecureOptions{
			ClientRootCAs:     [][]byte{ca.CertBytes()},
			Key:               serverKeyPair.Key,
			Certificate:       serverKeyPair.Cert,
			UseTLS:            true,
			VerifyCertificate: verifyFunc,
		},
	})
	require.NoError(t, err)
	go func() { _ = gRPCServer.Start() }()
	t.Cleanup(func() { _ = gRPCServer.Stop(context.Background()) })

	t.Run("Success path", func(t *testing.T) {
		t.Parallel()
		err := probeTLS(gRPCServer.Address(), authorizedClientKeyPair)
		require.NoError(t, err)
	})

	t.Run("Failure path", func(t *testing.T) {
		t.Parallel()
		err := probeTLS(gRPCServer.Address(), notAuthorizedClientKeyPair)
		require.EqualError(t, err, "remote error: tls: bad certificate")
	})
}

// TestNewSecureGRPCServer and TestNewServerVersionRange trust the server certificate
// itself; here the client also trusts the certificate authority that signed it
func TestWithSignedRootCertificates(t *testing.T) {
	t.Parallel()

	org := testOrgs[0]
	certPEMBlock, keyPEMBlock := org.serverCerts[0].certPEM, org.serverCerts[0].keyPEM
	caPEMBlock := org.rootCA

	// create our listener
	lis := createListener(t)
	testAddress := lis.Addr().String()

	srv, err := grpcconn.NewServerFromListener(lis, grpcconn.ServerConfig{
		HealthCheckEnabled: true,
		SecOpts: grpcconn.SecureOptions{
			UseTLS:      true,
			Certificate: certPEMBlock,
			Key:         keyPEMBlock,
		},
	})
	require.NoError(t, err, "failed to create new grpc server")
	// register the GRPC test server
	testpb.RegisterEmptyServiceServer(srv.Server(), &emptyServiceServer{})

	// start the server
	go func() { _ = srv.Start() }()
	t.Cleanup(func() { _ = srv.Stop(context.Background()) })

	// create a CertPool
	certPoolServer, err := createCertPool([][]byte{certPEMBlock})
	require.NoError(t, err, "failed to load root certificates into pool")
	creds := credentials.NewClientTLSFromCert(certPoolServer, "")

	waitServerReady(t, testAddress, grpc.WithTransportCredentials(creds))

	// invoke the EmptyCall service
	_, err = invokeEmptyCall(testAddress, grpc.WithTransportCredentials(creds))
	require.NoError(t, err, "Expected client to connect with server cert only")

	// now use the CA certificate
	certPoolCA := x509.NewCertPool()
	if !certPoolCA.AppendCertsFromPEM(caPEMBlock) {
		t.Fatal("Failed to append certificate to client credentials")
	}
	creds = credentials.NewClientTLSFromCert(certPoolCA, "")

	// invoke the EmptyCall service
	_, err = invokeEmptyCall(testAddress, grpc.WithTransportCredentials(creds))
	require.NoError(t, err, "client failed to invoke the EmptyCall")
}

// here we'll use certificates signed by intermediate certificate authorities
func TestWithSignedIntermediateCertificates(t *testing.T) {
	t.Parallel()

	child := testOrgs[0].childOrgs[0]
	certPEMBlock, keyPEMBlock := child.serverCerts[0].certPEM, child.serverCerts[0].keyPEM
	intermediatePEMBlock := child.rootCA

	// create our listener
	lis := createListener(t)
	testAddress := lis.Addr().String()

	srv, err := grpcconn.NewServerFromListener(lis, grpcconn.ServerConfig{
		HealthCheckEnabled: true,
		SecOpts: grpcconn.SecureOptions{
			UseTLS:      true,
			Certificate: certPEMBlock,
			Key:         keyPEMBlock,
		},
	})
	// check for error
	require.NoError(t, err, "Failed to return new GRPC server")

	// register the GRPC test server
	testpb.RegisterEmptyServiceServer(srv.Server(), &emptyServiceServer{})

	// start the server
	go func() { _ = srv.Start() }()
	t.Cleanup(func() { _ = srv.Stop(context.Background()) })

	// create a CertPool
	certPoolServer, err := createCertPool([][]byte{certPEMBlock})
	require.NoError(t, err, "failed to load root certificates into pool")
	creds := credentials.NewClientTLSFromCert(certPoolServer, "")

	waitServerReady(t, testAddress, grpc.WithTransportCredentials(creds))

	// invoke the EmptyCall service
	_, err = invokeEmptyCall(testAddress, grpc.WithTransportCredentials(creds))

	// client should be able to connect with Go 1.9
	require.NoError(t, err, "Expected client to connect with server cert only")

	// now use the CA certificate
	// create a CertPool for use by the client with the intermediate root CA
	certPoolCA, err := createCertPool([][]byte{intermediatePEMBlock})
	require.NoError(t, err, "failed to load root certificates into pool")

	creds = credentials.NewClientTLSFromCert(certPoolCA, "")

	// invoke the EmptyCall service
	_, err = invokeEmptyCall(testAddress, grpc.WithTransportCredentials(creds))
	require.NoError(t, err, "client failed to invoke the EmptyCall service")
}

// utility function for testing client / server communication using TLS
func runMutualAuth(t *testing.T, servers []testServer, trustedClients, unTrustedClients []*tls.Config) error {
	t.Helper()
	// loop through all the test servers
	for i := range servers {
		// create listener
		lis := createListener(t)
		srvAddr := lis.Addr().String()

		// create GRPCServer
		srv, err := grpcconn.NewServerFromListener(lis, servers[i].config)
		if err != nil {
			return err
		}

		// MutualTLSRequired should be true
		if !srv.MutualTLSRequired() {
			return errors.New("mTLS must be used")
		}

		// register the GRPC test server and start the GRPCServer
		testpb.RegisterEmptyServiceServer(srv.Server(), &emptyServiceServer{})
		go func() { _ = srv.Start() }()
		t.Cleanup(func() { _ = srv.Stop(context.Background()) })

		// should be ready
		waitServerReady(t, srvAddr, grpc.WithTransportCredentials(credentials.NewTLS(trustedClients[0])))

		// loop through all the trusted clients
		for j := range trustedClients {
			// invoke the EmptyCall service
			_, err = invokeEmptyCall(srvAddr, grpc.WithTransportCredentials(credentials.NewTLS(trustedClients[j])))
			// we expect success from trusted clients
			if err != nil {
				return err
			}
			t.Logf("Trusted client%d successfully connected to %s", j, srvAddr)
		}

		// loop through all the untrusted clients
		for k := range unTrustedClients {
			// invoke the EmptyCall service
			_, err = invokeEmptyCall(
				srvAddr,
				grpc.WithTransportCredentials(credentials.NewTLS(unTrustedClients[k])),
			)
			// we expect failure from untrusted clients
			if err == nil {
				return errors.Errorf("Untrusted client %d should not have been able to connect to %s", k, srvAddr)
			}
			t.Logf("Untrusted client%d was correctly rejected by %s", k, srvAddr)
		}
	}

	return nil
}

func TestMutualAuth(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name             string
		servers          []testServer
		trustedClients   []*tls.Config
		unTrustedClients []*tls.Config
	}{
		{
			name:             "ClientAuthRequiredWithSingleOrg",
			servers:          testOrgs[0].testServers([][]byte{}),
			trustedClients:   testOrgs[0].trustedClients([][]byte{}),
			unTrustedClients: testOrgs[1].trustedClients([][]byte{testOrgs[0].rootCA}),
		},
		{
			name:             "ClientAuthRequiredWithChildClientOrg",
			servers:          testOrgs[0].testServers([][]byte{testOrgs[0].childOrgs[0].rootCA}),
			trustedClients:   testOrgs[0].childOrgs[0].trustedClients([][]byte{testOrgs[0].rootCA}),
			unTrustedClients: testOrgs[0].childOrgs[1].trustedClients([][]byte{testOrgs[0].rootCA}),
		},
		{
			name: "ClientAuthRequiredWithMultipleChildClientOrgs",
			servers: testOrgs[0].testServers(append([][]byte{},
				testOrgs[0].childOrgs[0].rootCA,
				testOrgs[0].childOrgs[1].rootCA,
			)),
			trustedClients: append(append([]*tls.Config{},
				testOrgs[0].childOrgs[0].trustedClients([][]byte{testOrgs[0].rootCA})...),
				testOrgs[0].childOrgs[1].trustedClients([][]byte{testOrgs[0].rootCA})...),
			unTrustedClients: testOrgs[1].trustedClients([][]byte{testOrgs[0].rootCA}),
		},
		{
			name:             "ClientAuthRequiredWithDifferentServerAndClientOrgs",
			servers:          testOrgs[0].testServers([][]byte{testOrgs[1].rootCA}),
			trustedClients:   testOrgs[1].trustedClients([][]byte{testOrgs[0].rootCA}),
			unTrustedClients: testOrgs[0].childOrgs[1].trustedClients([][]byte{testOrgs[0].rootCA}),
		},
		{
			name:             "ClientAuthRequiredWithDifferentServerAndChildClientOrgs",
			servers:          testOrgs[1].testServers([][]byte{testOrgs[0].childOrgs[0].rootCA}),
			trustedClients:   testOrgs[0].childOrgs[0].trustedClients([][]byte{testOrgs[1].rootCA}),
			unTrustedClients: testOrgs[1].childOrgs[0].trustedClients([][]byte{testOrgs[1].rootCA}),
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			t.Logf("Running test %s ...", test.name)
			err := runMutualAuth(t, test.servers, test.trustedClients, test.unTrustedClients)
			require.NoError(t, err)
		})
	}
}

func TestSetClientRootCAs(t *testing.T) {
	t.Parallel()

	// get the config for one of our Org1 test servers
	serverConfig := testOrgs[0].testServers([][]byte{})[0].config
	lis := createListener(t)
	address := lis.Addr().String()

	// create a GRPCServer
	srv, err := grpcconn.NewServerFromListener(lis, serverConfig)
	require.NoError(t, err, "failed to create GRPCServer")

	// register the GRPC test server and start the GRPCServer
	testpb.RegisterEmptyServiceServer(srv.Server(), &emptyServiceServer{})
	go func() { _ = srv.Start() }()
	t.Cleanup(func() { _ = srv.Stop(context.Background()) })

	// Org1
	clientConfigOrg1 := testOrgs[0].trustedClients([][]byte{})[0]

	// should be ready
	waitServerReady(t, address, grpc.WithTransportCredentials(credentials.NewTLS(clientConfigOrg1)))
	clientConfigOrg1Child1 := testOrgs[0].childOrgs[0].trustedClients([][]byte{testOrgs[0].rootCA})[0]
	clientConfigOrg1Child2 := testOrgs[0].childOrgs[1].trustedClients([][]byte{testOrgs[0].rootCA})[0]
	clientConfigsOrg1Children := []*tls.Config{clientConfigOrg1Child1, clientConfigOrg1Child2}
	org1ChildRootCAs := [][]byte{testOrgs[0].childOrgs[0].rootCA, testOrgs[0].childOrgs[1].rootCA}
	// Org2
	clientConfigOrg2Child1 := testOrgs[1].childOrgs[0].trustedClients([][]byte{testOrgs[0].rootCA})[0]
	clientConfigOrg2Child2 := testOrgs[1].childOrgs[1].trustedClients([][]byte{testOrgs[0].rootCA})[0]
	clientConfigsOrg2Children := []*tls.Config{clientConfigOrg2Child1, clientConfigOrg2Child2}
	org2ChildRootCAs := [][]byte{testOrgs[1].childOrgs[0].rootCA, testOrgs[1].childOrgs[1].rootCA}

	// initially set client CAs to Org1 children
	err = srv.SetClientRootCAs(org1ChildRootCAs)
	require.NoError(t, err, "SetClientRootCAs failed")

	// clientConfigsOrg1Children are currently trusted
	for _, clientConfig := range clientConfigsOrg1Children {
		// we expect success as these are trusted clients
		_, err = invokeEmptyCall(address, grpc.WithTransportCredentials(credentials.NewTLS(clientConfig)))
		require.NoError(t, err, "trusted client should have connected")
	}

	// clientConfigsOrg2Children are currently not trusted
	for _, clientConfig := range clientConfigsOrg2Children {
		// we expect failure as these are now untrusted clients
		_, err = invokeEmptyCall(address, grpc.WithTransportCredentials(credentials.NewTLS(clientConfig)))
		require.Error(t, err, "untrusted client should not have been able to connect")
	}

	// now set client CAs to Org2 children
	err = srv.SetClientRootCAs(org2ChildRootCAs)
	require.NoError(t, err, "SetClientRootCAs failed")

	// now reverse trusted and not trusted
	// clientConfigsOrg1Children are currently trusted
	for _, clientConfig := range clientConfigsOrg2Children {
		// we expect success as these are trusted clients
		_, err = invokeEmptyCall(address, grpc.WithTransportCredentials(credentials.NewTLS(clientConfig)))
		require.NoError(t, err, "trusted client should have connected")
	}

	// clientConfigsOrg2Children are currently not trusted
	for _, clientConfig := range clientConfigsOrg1Children {
		// we expect failure as these are now untrusted clients
		_, err = invokeEmptyCall(address, grpc.WithTransportCredentials(credentials.NewTLS(clientConfig)))
		require.Error(t, err, "untrusted client should not have connected")
	}
}

func TestUpdateTLSCert(t *testing.T) {
	t.Parallel()

	ca, err := tlsgen.NewCA()
	require.NoError(t, err)
	// notLocalhost carries no IP SAN, so a client dialing 127.0.0.1 rejects it.
	notLocalhost, err := ca.NewServerCertKeyPair("notlocalhost")
	require.NoError(t, err)
	localhost, err := ca.NewServerCertKeyPair("localhost", "127.0.0.1")
	require.NoError(t, err)

	cfg := grpcconn.ServerConfig{
		HealthCheckEnabled: true,
		SecOpts: grpcconn.SecureOptions{
			UseTLS:      true,
			Key:         notLocalhost.Key,
			Certificate: notLocalhost.Cert,
		},
	}

	// create our listener
	lis := createListener(t)
	testAddress := lis.Addr().String()

	srv, err := grpcconn.NewServerFromListener(lis, cfg)
	require.NoError(t, err)
	testpb.RegisterEmptyServiceServer(srv.Server(), &emptyServiceServer{})

	go func() { _ = srv.Start() }()
	t.Cleanup(func() { _ = srv.Stop(context.Background()) })

	certPool := x509.NewCertPool()
	certPool.AppendCertsFromPEM(ca.CertBytes())

	probeServer := func() error {
		_, err = invokeEmptyCall(
			testAddress,
			grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{RootCAs: certPool})),
		)
		return err
	}

	// bootstrap TLS certificate has a SAN of "notlocalhost" so it should fail
	err = probeServer()
	require.Error(t, err)
	require.Contains(t, err.Error(), "transport: authentication handshake failed: tls: failed to verify certificate: x509: cannot validate certificate for 127.0.0.1 because it doesn't contain any IP SANs")

	// new TLS certificate has a SAN of "127.0.0.1" so it should succeed
	tlsCert, err := tls.X509KeyPair(localhost.Cert, localhost.Key)
	require.NoError(t, err)
	srv.SetServerCertificate(tlsCert)
	err = probeServer()
	require.NoError(t, err)

	// revert back to the old certificate, should fail.
	tlsCert, err = tls.X509KeyPair(notLocalhost.Cert, notLocalhost.Key)
	require.NoError(t, err)
	srv.SetServerCertificate(tlsCert)

	err = probeServer()
	require.Error(t, err)
	require.Contains(t, err.Error(), "transport: authentication handshake failed: tls: failed to verify certificate: x509: cannot validate certificate for 127.0.0.1 because it doesn't contain any IP SANs")
}

func TestCipherSuites(t *testing.T) {
	t.Parallel()

	// The server's default set. Referenced, not copied: this list used to be a hand-kept
	// duplicate, and it silently went stale the moment DefaultTLSCipherSuites changed.
	defaultCipherSuites := grpcconn.DefaultTLSCipherSuites
	// TLS 1.2 suites deliberately NOT in the default set, so a client offering only these
	// must fail to handshake. Includes the static-RSA suites, which the default set dropped
	// for having no forward secrecy.
	otherCipherSuites := []uint16{
		tls.TLS_RSA_WITH_RC4_128_SHA,
		tls.TLS_RSA_WITH_3DES_EDE_CBC_SHA,
		tls.TLS_RSA_WITH_AES_128_CBC_SHA,
		tls.TLS_RSA_WITH_AES_256_CBC_SHA,
		tls.TLS_RSA_WITH_AES_128_CBC_SHA256,
		tls.TLS_RSA_WITH_AES_128_GCM_SHA256,
		tls.TLS_RSA_WITH_AES_256_GCM_SHA384,
		tls.TLS_ECDHE_ECDSA_WITH_RC4_128_SHA,
		tls.TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA,
		tls.TLS_ECDHE_ECDSA_WITH_AES_256_CBC_SHA,
		tls.TLS_ECDHE_RSA_WITH_RC4_128_SHA,
		tls.TLS_ECDHE_RSA_WITH_3DES_EDE_CBC_SHA,
		tls.TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA,
		tls.TLS_ECDHE_RSA_WITH_AES_256_CBC_SHA,
		tls.TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA256,
		tls.TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA256,
	}
	org := testOrgs[0]
	certPEM, keyPEM := org.serverCerts[0].certPEM, org.serverCerts[0].keyPEM
	certPool, err := createCertPool([][]byte{org.rootCA})
	require.NoError(t, err)

	serverConfig := grpcconn.ServerConfig{
		HealthCheckEnabled: true,
		SecOpts: grpcconn.SecureOptions{
			Certificate: certPEM,
			Key:         keyPEM,
			UseTLS:      true,
		},
	}

	tests := []struct {
		name          string
		clientCiphers []uint16
		success       bool
	}{
		{
			name:    "server default / client all",
			success: true,
		},
		{
			name:          "server default / client match",
			clientCiphers: defaultCipherSuites,
			success:       true,
		},
		{
			name:          "server default / client no match",
			clientCiphers: otherCipherSuites,
			success:       false,
		},
	}

	// create our listener
	lis := createListener(t)
	testAddress := lis.Addr().String()
	srv, err := grpcconn.NewServerFromListener(lis, serverConfig)
	require.NoError(t, err)
	go func() { _ = srv.Start() }()

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			// CipherSuites only constrains TLS 1.2; a TLS 1.3 peer negotiates its own
			// fixed set regardless (see DefaultTLSCipherSuites), so pin the version to
			// keep this a cipher-suite test rather than a version-negotiation one.
			tlsConfig := &tls.Config{
				RootCAs:      certPool,
				CipherSuites: test.clientCiphers,
				MaxVersion:   tls.VersionTLS12,
			}
			_, err := tls.Dial("tcp", testAddress, tlsConfig)
			if test.success {
				require.NoError(t, err)
			} else {
				require.Error(t, err, "expected handshake failure")
				require.Contains(t, err.Error(), "handshake failure")
			}
		})
	}
}

func TestServerInterceptors(t *testing.T) {
	t.Parallel()
	lis := createListener(t)
	msg := "error from interceptor"

	// set up interceptors
	usiCount := uint32(0)
	ssiCount := uint32(0)
	usi1 := func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (resp any, err error) {
		atomic.AddUint32(&usiCount, 1)
		return handler(ctx, req)
	}
	usi2 := func(_ context.Context, _ any, _ *grpc.UnaryServerInfo, _ grpc.UnaryHandler) (resp any, err error) {
		atomic.AddUint32(&usiCount, 1)
		return nil, status.Error(codes.Aborted, msg)
	}
	ssi1 := func(srv any, ss grpc.ServerStream, _ *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		atomic.AddUint32(&ssiCount, 1)
		return handler(srv, ss)
	}
	ssi2 := func(_ any, _ grpc.ServerStream, _ *grpc.StreamServerInfo, _ grpc.StreamHandler) error {
		atomic.AddUint32(&ssiCount, 1)
		return status.Error(codes.Aborted, msg)
	}

	srvConfig := grpcconn.ServerConfig{HealthCheckEnabled: true}
	srvConfig.UnaryInterceptors = append(srvConfig.UnaryInterceptors, usi1)
	srvConfig.UnaryInterceptors = append(srvConfig.UnaryInterceptors, usi2)
	srvConfig.StreamInterceptors = append(srvConfig.StreamInterceptors, ssi1)
	srvConfig.StreamInterceptors = append(srvConfig.StreamInterceptors, ssi2)

	srv, err := grpcconn.NewServerFromListener(lis, srvConfig)
	require.NoError(t, err, "failed to create gRPC server")
	testpb.RegisterEmptyServiceServer(srv.Server(), &emptyServiceServer{})
	go func() { _ = srv.Start() }()
	t.Cleanup(func() { _ = srv.Stop(context.Background()) })

	_, err = invokeEmptyCall(
		lis.Addr().String(),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	require.Error(t, err)
	require.Equal(t, status.Convert(err).Message(), msg, "Expected error from second usi")
	require.Equal(t, uint32(2), atomic.LoadUint32(&usiCount), "Expected both usi handlers to be invoked")

	_, err = invokeEmptyStream(
		lis.Addr().String(),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	require.Error(t, err)
	require.Equal(t, status.Convert(err).Message(), msg, "Expected error from second ssi")
	require.Equal(t, uint32(2), atomic.LoadUint32(&ssiCount), "Expected both ssi handlers to be invoked")
}

func createListener(t *testing.T) net.Listener {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err, "listen failed")
	t.Cleanup(func() {
		_ = lis.Close()
	})
	return lis
}

// TestServerConfigMessageSize pins the two rules for the server's message limits: a zero
// field falls back to the package default (a 5-byte echo goes through), and a set field is
// honored (the same echo is refused). Asserted through a real RPC because grpc.MaxRecvMsgSize
// is an opaque ServerOption -- reading the struct back would prove nothing about server.go.
func TestServerConfigMessageSize(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		config  grpcconn.ServerConfig
		wantErr string
	}{
		{
			name:   "unset falls back to the package default",
			config: grpcconn.ServerConfig{HealthCheckEnabled: true},
		},
		{
			name:    "explicit recv limit is honored",
			config:  grpcconn.ServerConfig{HealthCheckEnabled: true, MaxRecvMsgSize: 1},
			wantErr: "received message larger than max",
		},
		{
			name:   "generous explicit limits pass",
			config: grpcconn.ServerConfig{HealthCheckEnabled: true, MaxRecvMsgSize: 1024, MaxSendMsgSize: 1024},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			lis := createListener(t)
			address := lis.Addr().String()
			srv, err := grpcconn.NewServerFromListener(lis, test.config)
			require.NoError(t, err)
			testpb.RegisterEchoServiceServer(srv.Server(), &echoServer{})
			go func() { _ = srv.Start() }()
			t.Cleanup(func() { _ = srv.Stop(context.Background()) })
			waitServerReady(t, address, grpc.WithTransportCredentials(insecure.NewCredentials()))

			conn, err := grpc.NewClient(address, grpc.WithTransportCredentials(insecure.NewCredentials()))
			require.NoError(t, err)
			t.Cleanup(func() { _ = conn.Close() })

			ctx, cancel := context.WithTimeout(t.Context(), testTimeout)
			t.Cleanup(cancel)
			echo := &testpb.Echo{Payload: []byte{0, 0, 0, 0, 0}}
			resp, err := testpb.NewEchoServiceClient(conn).EchoCall(ctx, echo)

			if test.wantErr == "" {
				require.NoError(t, err)
				require.True(t, proto.Equal(echo, resp))
				return
			}
			require.ErrorContains(t, err, test.wantErr)
		})
	}
}

// SetClientRootCAs is exported and reachable on a server created without TLS,
// where the server's tls field is nil and there is no configuration to add authorities to.
func TestSetClientRootCAsNoTLS(t *testing.T) {
	t.Parallel()

	lis := createListener(t)
	srv, err := grpcconn.NewServerFromListener(lis, grpcconn.ServerConfig{})
	require.NoError(t, err, "failed to create GRPCServer")
	require.False(t, srv.TLSEnabled())

	err = srv.SetClientRootCAs(nil)
	require.Error(t, err)
	require.ErrorContains(t, err, "TLS is not enabled")
}

// Without TLS there is no certificate, so ReportCertExpiry leaves the gauge alone.
func TestReportCertExpiryWithoutTLS(t *testing.T) {
	t.Parallel()
	srv, err := grpcconn.NewServer("127.0.0.1:0", grpcconn.ServerConfig{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = srv.Stop(context.Background()) })
	g := &vmock.Gauge{}
	srv.ReportCertExpiry(g)
	require.Zero(t, g.SetCallCount())
}
