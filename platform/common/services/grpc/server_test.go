/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package grpc_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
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

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/proto"
	commongrpc "github.com/hyperledger-labs/fabric-smart-client/platform/common/services/grpc"
	"github.com/hyperledger-labs/fabric-smart-client/platform/common/services/grpc/testpb"
	"github.com/hyperledger-labs/fabric-smart-client/platform/common/services/grpc/tlsgen"
	"github.com/hyperledger-labs/fabric-smart-client/platform/common/services/signature/signaturetest"
)

// Embedded certificates for testing
// The self-signed cert expires in 2028
var selfSignedKeyPEM = `-----BEGIN EC PRIVATE KEY-----
MHcCAQEEIMLemLh3+uDzww1pvqP6Xj2Z0Kc6yqf3RxyfTBNwRuuyoAoGCCqGSM49
AwEHoUQDQgAEDB3l94vM7EqKr2L/vhqU5IsEub0rviqCAaWGiVAPp3orb/LJqFLS
yo/k60rhUiir6iD4S4pb5TEb2ouWylQI3A==
-----END EC PRIVATE KEY-----
`

var selfSignedCertPEM = `-----BEGIN CERTIFICATE-----
MIIBdDCCARqgAwIBAgIRAKCiW5r6W32jGUn+l9BORMAwCgYIKoZIzj0EAwIwEjEQ
MA4GA1UEChMHQWNtZSBDbzAeFw0xODA4MjExMDI1MzJaFw0yODA4MTgxMDI1MzJa
MBIxEDAOBgNVBAoTB0FjbWUgQ28wWTATBgcqhkjOPQIBBggqhkjOPQMBBwNCAAQM
HeX3i8zsSoqvYv++GpTkiwS5vSu+KoIBpYaJUA+neitv8smoUtLKj+TrSuFSKKvq
IPhLilvlMRvai5bKVAjco1EwTzAOBgNVHQ8BAf8EBAMCBaAwEwYDVR0lBAwwCgYI
KwYBBQUHAwEwDAYDVR0TAQH/BAIwADAaBgNVHREEEzARgglsb2NhbGhvc3SHBH8A
AAEwCgYIKoZIzj0EAwIDSAAwRQIgOaYc3pdGf2j0uXRyvdBJq2PlK9FkgvsUjXOT
bQ9fWRkCIQCr1FiRRzapgtrnttDn3O2fhLlbrw67kClzY8pIIN42Qw==
-----END CERTIFICATE-----
`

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

var testOrgs = []testOrg{}

func init() {
	// load up crypto material for test orgs
	for i := 1; i <= numOrgs; i++ {
		testOrg, err := loadOrg(i)
		if err != nil {
			log.Fatalf("Failed to load test organizations due to error: %s", err.Error())
		}
		testOrgs = append(testOrgs, testOrg)
	}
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

// string for cert filenames
var (
	orgCACert       = filepath.Join("testdata", "certs", "Org%d-cert.pem")
	orgServerKey    = filepath.Join("testdata", "certs", "Org%d-server%d-key.pem")
	orgServerCert   = filepath.Join("testdata", "certs", "Org%d-server%d-cert.pem")
	orgClientKey    = filepath.Join("testdata", "certs", "Org%d-client%d-key.pem")
	orgClientCert   = filepath.Join("testdata", "certs", "Org%d-client%d-cert.pem")
	childCACert     = filepath.Join("testdata", "certs", "Org%d-child%d-cert.pem")
	childServerKey  = filepath.Join("testdata", "certs", "Org%d-child%d-server%d-key.pem")
	childServerCert = filepath.Join("testdata", "certs", "Org%d-child%d-server%d-cert.pem")
	childClientKey  = filepath.Join("testdata", "certs", "Org%d-child%d-client%d-key.pem")
	childClientCert = filepath.Join("testdata", "certs", "Org%d-child%d-client%d-cert.pem")
)

type testServer struct {
	config commongrpc.ServerConfig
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
			commongrpc.ServerConfig{
				ConnectionTimeout:  250 * time.Millisecond,
				HealthCheckEnabled: true,
				SecOpts: commongrpc.SecureOptions{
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

// utility function to load crypto material for organizations
func loadOrg(parent int) (testOrg, error) {
	org := testOrg{}
	// load the CA
	caPEM, err := os.ReadFile(fmt.Sprintf(orgCACert, parent))
	if err != nil {
		return org, err
	}

	// loop through and load servers
	serverCerts := []serverCert{}
	for i := 1; i <= numServerCerts; i++ {
		keyPEM, err := os.ReadFile(fmt.Sprintf(orgServerKey, parent, i))
		if err != nil {
			return org, err
		}
		certPEM, err := os.ReadFile(fmt.Sprintf(orgServerCert, parent, i))
		if err != nil {
			return org, err
		}
		serverCerts = append(serverCerts, serverCert{keyPEM, certPEM})
	}

	// loop through and load clients
	clientCerts := []tls.Certificate{}
	for j := 1; j <= numServerCerts; j++ {
		clientCert, err := loadTLSKeyPairFromFile(fmt.Sprintf(orgClientKey, parent, j),
			fmt.Sprintf(orgClientCert, parent, j))
		if err != nil {
			return org, err
		}
		clientCerts = append(clientCerts, clientCert)
	}

	// loop through and load child orgs
	childOrgs := []testOrg{}
	for k := 1; k <= numChildOrgs; k++ {
		childOrg, err := loadChildOrg(parent, k)
		if err != nil {
			return org, err
		}
		childOrgs = append(childOrgs, childOrg)
	}

	return testOrg{caPEM, serverCerts, clientCerts, childOrgs}, nil
}

// utility function to load crypto material for child organizations
func loadChildOrg(parent, child int) (testOrg, error) {
	// load the CA
	caPEM, err := os.ReadFile(fmt.Sprintf(childCACert, parent, child))
	if err != nil {
		return testOrg{}, err
	}

	// loop through and load servers
	serverCerts := []serverCert{}
	for i := 1; i <= numServerCerts; i++ {
		keyPEM, err := os.ReadFile(fmt.Sprintf(childServerKey, parent, child, i))
		if err != nil {
			return testOrg{}, err
		}
		certPEM, err := os.ReadFile(fmt.Sprintf(childServerCert, parent, child, i))
		if err != nil {
			return testOrg{}, err
		}
		serverCerts = append(serverCerts, serverCert{keyPEM, certPEM})
	}

	// loop through and load clients
	clientCerts := []tls.Certificate{}
	for j := 1; j <= numServerCerts; j++ {
		clientCert, err := loadTLSKeyPairFromFile(
			fmt.Sprintf(childClientKey, parent, child, j),
			fmt.Sprintf(childClientCert, parent, child, j),
		)
		if err != nil {
			return testOrg{}, err
		}
		clientCerts = append(clientCerts, clientCert)
	}

	return testOrg{caPEM, serverCerts, clientCerts, []testOrg{}}, nil
}

// loadTLSKeyPairFromFile creates a tls.Certificate from PEM-encoded key and cert files
func loadTLSKeyPairFromFile(keyFile, certFile string) (tls.Certificate, error) {
	certPEMBlock, err := os.ReadFile(certFile)
	if err != nil {
		return tls.Certificate{}, err
	}

	keyPEMBlock, err := os.ReadFile(keyFile)
	if err != nil {
		return tls.Certificate{}, err
	}

	cert, err := tls.X509KeyPair(certPEMBlock, keyPEMBlock)
	if err != nil {
		return tls.Certificate{}, err
	}

	return cert, nil
}

func TestNewGRPCServerInvalidParameters(t *testing.T) {
	t.Parallel()

	// missing address
	_, err := commongrpc.NewGRPCServer(
		"",
		commongrpc.ServerConfig{
			HealthCheckEnabled: true,
			SecOpts:            commongrpc.SecureOptions{UseTLS: false},
		},
	)
	require.EqualError(t, err, "missing address parameter")

	// missing port
	_, err = commongrpc.NewGRPCServer(
		"abcdef",
		commongrpc.ServerConfig{
			HealthCheckEnabled: true,
			SecOpts:            commongrpc.SecureOptions{UseTLS: false},
		},
	)
	require.Error(t, err, "Expected error with missing port")
	require.Contains(t, err.Error(), "missing port in address")

	// bad port
	_, err = commongrpc.NewGRPCServer(
		"127.0.0.1:1BBB",
		commongrpc.ServerConfig{
			HealthCheckEnabled: true,
			SecOpts:            commongrpc.SecureOptions{UseTLS: false},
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
	_, err = commongrpc.NewGRPCServer(
		"hostdoesnotexist.localdomain:9050",
		commongrpc.ServerConfig{
			HealthCheckEnabled: true,
			SecOpts:            commongrpc.SecureOptions{UseTLS: false},
		},
	)
	// We cannot check for a specific error message due to the fact that some
	// systems will automatically resolve unknown host names to a "search"
	// address so we just check to make sure that an error was returned
	require.Error(t, err, "error expected")

	// address in use
	lis := createListener(t)
	_, err = commongrpc.NewGRPCServerFromListener(
		lis,
		commongrpc.ServerConfig{
			HealthCheckEnabled: true,
			SecOpts:            commongrpc.SecureOptions{UseTLS: false},
		},
	)
	require.NoError(t, err, "failed to create grpc server")

	_, err = commongrpc.NewGRPCServer(
		lis.Addr().String(),
		commongrpc.ServerConfig{
			HealthCheckEnabled: true,
			SecOpts:            commongrpc.SecureOptions{UseTLS: false},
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
	_, err = commongrpc.NewGRPCServerFromListener(
		lis,
		commongrpc.ServerConfig{
			HealthCheckEnabled: true,
			SecOpts:            commongrpc.SecureOptions{UseTLS: true, Key: []byte{}},
		},
	)
	require.EqualError(t, err, "serverConfig.SecOpts must contain both Key and Certificate when UseTLS is true")

	// missing server Key
	_, err = commongrpc.NewGRPCServerFromListener(
		lis,
		commongrpc.ServerConfig{
			HealthCheckEnabled: true,
			SecOpts: commongrpc.SecureOptions{
				UseTLS:      true,
				Certificate: []byte{},
			},
		},
	)
	require.EqualError(t, err, "serverConfig.SecOpts must contain both Key and Certificate when UseTLS is true")

	// bad server Key
	_, err = commongrpc.NewGRPCServerFromListener(
		lis,
		commongrpc.ServerConfig{
			HealthCheckEnabled: true,
			SecOpts: commongrpc.SecureOptions{
				UseTLS:      true,
				Certificate: []byte(selfSignedCertPEM),
				Key:         []byte{},
			},
		},
	)
	require.ErrorContains(t, err, "tls: failed to find any PEM data in key input")

	// bad server Certificate
	_, err = commongrpc.NewGRPCServerFromListener(
		lis,
		commongrpc.ServerConfig{
			HealthCheckEnabled: true,
			SecOpts: commongrpc.SecureOptions{
				UseTLS:      true,
				Certificate: []byte{},
				Key:         []byte(selfSignedKeyPEM),
			},
		},
	)
	require.ErrorContains(t, err, "tls: failed to find any PEM data in certificate input")

	srv, err := commongrpc.NewGRPCServerFromListener(
		lis,
		commongrpc.ServerConfig{
			HealthCheckEnabled: true,
			SecOpts: commongrpc.SecureOptions{
				UseTLS:            true,
				Certificate:       []byte(selfSignedCertPEM),
				Key:               []byte(selfSignedKeyPEM),
				RequireClientCert: true,
			},
		},
	)
	require.NoError(t, err)

	badRootCAs := [][]byte{[]byte(badPEM)}
	err = srv.SetClientRootCAs(badRootCAs)
	require.EqualError(t, err, "failed to set client root certificate(s): x509: malformed certificate")
}

func TestNewGRPCServer(t *testing.T) {
	t.Parallel()

	srv, err := commongrpc.NewGRPCServer(
		"127.0.0.1:0",
		commongrpc.ServerConfig{
			HealthCheckEnabled: true,
			SecOpts:            commongrpc.SecureOptions{UseTLS: false},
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
	defer srv.Stop()

	waitServerReady(t, testAddress, grpc.WithTransportCredentials(insecure.NewCredentials()))

	// invoke the EmptyCall service
	_, err = invokeEmptyCall(testAddress, grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err, "failed to invoke the EmptyCall service")
}

func TestNewGRPCServerFromListener(t *testing.T) {
	t.Parallel()

	// create our listener
	lis := createListener(t)
	testAddress := lis.Addr().String()

	srv, err := commongrpc.NewGRPCServerFromListener(
		lis,
		commongrpc.ServerConfig{
			HealthCheckEnabled: true,
			SecOpts:            commongrpc.SecureOptions{UseTLS: false},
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
	defer srv.Stop()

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

	srv, err := commongrpc.NewGRPCServerFromListener(lis, commongrpc.ServerConfig{
		ConnectionTimeout:  250 * time.Millisecond,
		HealthCheckEnabled: true,
		SecOpts: commongrpc.SecureOptions{
			UseTLS:      true,
			Certificate: []byte(selfSignedCertPEM),
			Key:         []byte(selfSignedKeyPEM),
		},
	},
	)
	require.NoError(t, err, "failed to create new grpc server")

	// make sure our properties are as expected
	assert.Equal(t, srv.Address(), testAddress)
	assert.Equal(t, srv.Listener().Addr().String(), testAddress)
	assert.True(t, srv.TLSEnabled())
	assert.False(t, srv.MutualTLSRequired())

	cert, err := tls.X509KeyPair([]byte(selfSignedCertPEM), []byte(selfSignedKeyPEM))
	require.NoError(t, err)
	require.Equal(t, srv.ServerCertificate(), cert)

	// register the GRPC test server
	testpb.RegisterEmptyServiceServer(srv.Server(), &emptyServiceServer{})

	// start the server
	go func() { _ = srv.Start() }()
	t.Cleanup(srv.Stop)

	// create the client credentials
	certPool := x509.NewCertPool()
	if !certPool.AppendCertsFromPEM([]byte(selfSignedCertPEM)) {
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

// TestNewGRPCServerVersionRange pins the rules server.go applies before building a
// listener's TLS config: an explicit MaxVersion wins, an unconfigured one defaults
// straight to TLS 1.3 rather than falling back through MinVersion, the combined range is
// validated at startup rather than left to fail every handshake later, and a listener
// serving an ML-DSA certificate refuses to start below a TLS 1.3 ceiling.
func TestNewGRPCServerVersionRange(t *testing.T) {
	t.Parallel()

	certPool := x509.NewCertPool()
	require.True(t, certPool.AppendCertsFromPEM([]byte(selfSignedCertPEM)))

	t.Run("minVersion alone does not invert the range", func(t *testing.T) {
		t.Parallel()
		lis := createListener(t)
		testAddress := lis.Addr().String()

		srv, err := commongrpc.NewGRPCServerFromListener(lis, commongrpc.ServerConfig{
			SecOpts: commongrpc.SecureOptions{
				UseTLS:      true,
				Certificate: []byte(selfSignedCertPEM),
				Key:         []byte(selfSignedKeyPEM),
				MinVersion:  tls.VersionTLS13,
			},
		})
		require.NoError(t, err)
		go func() { _ = srv.Start() }()
		t.Cleanup(srv.Stop)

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

		_, err := commongrpc.NewGRPCServerFromListener(lis, commongrpc.ServerConfig{
			SecOpts: commongrpc.SecureOptions{
				UseTLS:      true,
				Certificate: []byte(selfSignedCertPEM),
				Key:         []byte(selfSignedKeyPEM),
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
		srv, err := commongrpc.NewGRPCServerFromListener(lis, commongrpc.ServerConfig{
			SecOpts: commongrpc.SecureOptions{
				UseTLS:      true,
				Certificate: []byte(selfSignedCertPEM),
				Key:         []byte(selfSignedKeyPEM),
			},
		})
		require.NoError(t, err)
		go func() { _ = srv.Start() }()
		t.Cleanup(srv.Stop)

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

		srv, err := commongrpc.NewGRPCServerFromListener(lis, commongrpc.ServerConfig{
			SecOpts: commongrpc.SecureOptions{
				UseTLS:      true,
				Certificate: []byte(selfSignedCertPEM),
				Key:         []byte(selfSignedKeyPEM),
			},
		})
		require.NoError(t, err)
		go func() { _ = srv.Start() }()
		t.Cleanup(srv.Stop)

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
		srv, err := commongrpc.NewGRPCServerFromListener(lis, commongrpc.ServerConfig{
			SecOpts: commongrpc.SecureOptions{
				UseTLS:      true,
				Certificate: []byte(selfSignedCertPEM),
				Key:         []byte(selfSignedKeyPEM),
				MaxVersion:  tls.VersionTLS12,
			},
		})
		require.NoError(t, err)
		go func() { _ = srv.Start() }()
		t.Cleanup(srv.Stop)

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

		certPEM, keyPEM := signaturetest.NewKeyPair(t, signaturetest.MLDSA65)
		cert, err := tls.X509KeyPair(certPEM, keyPEM)
		require.NoError(t, err)

		srv, err := commongrpc.NewGRPCServerFromListener(lis, commongrpc.ServerConfig{
			SecOpts: commongrpc.SecureOptions{
				UseTLS:      true,
				Certificate: certPEM,
				Key:         keyPEM,
			},
		})
		require.NoError(t, err)
		go func() { _ = srv.Start() }()
		t.Cleanup(srv.Stop)

		// signaturetest's self-signed certificate carries no SAN and no validity window
		// (see signaturetest.NewKeyPair), so the client pins it by its raw bytes instead of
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

		certPEM, keyPEM := signaturetest.NewKeyPair(t, signaturetest.MLDSA65)

		_, err := commongrpc.NewGRPCServerFromListener(lis, commongrpc.ServerConfig{
			SecOpts: commongrpc.SecureOptions{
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

		srv, err := commongrpc.NewGRPCServerFromListener(lis, commongrpc.ServerConfig{
			SecOpts: commongrpc.SecureOptions{
				UseTLS:      true,
				Certificate: []byte(selfSignedCertPEM),
				Key:         []byte(selfSignedKeyPEM),
				MinVersion:  tls.VersionTLS12,
				MaxVersion:  tls.VersionTLS13,
			},
		})
		require.NoError(t, err)
		go func() { _ = srv.Start() }()
		t.Cleanup(srv.Stop)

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

	gRPCServer, err := commongrpc.NewGRPCServer("127.0.0.1:", commongrpc.ServerConfig{
		HealthCheckEnabled: true,
		SecOpts: commongrpc.SecureOptions{
			ClientRootCAs:     [][]byte{ca.CertBytes()},
			Key:               serverKeyPair.Key,
			Certificate:       serverKeyPair.Cert,
			UseTLS:            true,
			VerifyCertificate: verifyFunc,
		},
	})
	require.NoError(t, err)
	go func() { _ = gRPCServer.Start() }()
	t.Cleanup(gRPCServer.Stop)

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

// prior tests used self-signed certificates loaded by the GRPCServer and the test client
// here we'll use certificates signed by certificate authorities
func TestWithSignedRootCertificates(t *testing.T) {
	t.Parallel()

	// use Org1 testdata
	fileBase := "Org1"
	certPEMBlock, err := os.ReadFile(filepath.Join("testdata", "certs", fileBase+"-server1-cert.pem"))
	require.NoError(t, err, "failed to load test certificates")

	keyPEMBlock, err := os.ReadFile(filepath.Join("testdata", "certs", fileBase+"-server1-key.pem"))
	require.NoError(t, err, "failed to load test certificates: %v")

	caPEMBlock, err := os.ReadFile(filepath.Join("testdata", "certs", fileBase+"-cert.pem"))
	require.NoError(t, err, "failed to load test certificates")

	// create our listener
	lis := createListener(t)
	testAddress := lis.Addr().String()

	srv, err := commongrpc.NewGRPCServerFromListener(lis, commongrpc.ServerConfig{
		HealthCheckEnabled: true,
		SecOpts: commongrpc.SecureOptions{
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
	t.Cleanup(srv.Stop)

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

	// use Org1 testdata
	fileBase := "Org1"
	certPEMBlock, err := os.ReadFile(filepath.Join("testdata", "certs", fileBase+"-child1-server1-cert.pem"))
	require.NoError(t, err)

	keyPEMBlock, err := os.ReadFile(filepath.Join("testdata", "certs", fileBase+"-child1-server1-key.pem"))
	require.NoError(t, err)

	intermediatePEMBlock, err := os.ReadFile(filepath.Join("testdata", "certs", fileBase+"-child1-cert.pem"))
	require.NoError(t, err, "Failed to load test certificates")

	// create our listener
	lis := createListener(t)
	testAddress := lis.Addr().String()

	srv, err := commongrpc.NewGRPCServerFromListener(lis, commongrpc.ServerConfig{
		HealthCheckEnabled: true,
		SecOpts: commongrpc.SecureOptions{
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
	t.Cleanup(srv.Stop)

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
		srv, err := commongrpc.NewGRPCServerFromListener(lis, servers[i].config)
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
		t.Cleanup(srv.Stop)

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
	srv, err := commongrpc.NewGRPCServerFromListener(lis, serverConfig)
	require.NoError(t, err, "failed to create GRPCServer")

	// register the GRPC test server and start the GRPCServer
	testpb.RegisterEmptyServiceServer(srv.Server(), &emptyServiceServer{})
	go func() { _ = srv.Start() }()
	t.Cleanup(srv.Stop)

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

	readFile := func(path string) []byte {
		fName := filepath.Join("testdata", "dynamic_cert_update", path)
		data, err := os.ReadFile(fName)
		if err != nil {
			panic(errors.Errorf("Failed reading %s: %v", fName, err))
		}
		return data
	}
	loadBytes := func(prefix string) (key, cert, caCert []byte) {
		cert = readFile(filepath.Join(prefix, "server.crt"))
		key = readFile(filepath.Join(prefix, "server.key"))
		caCert = readFile("ca.crt")
		return key, cert, caCert
	}

	key, cert, caCert := loadBytes("notlocalhost")

	cfg := commongrpc.ServerConfig{
		HealthCheckEnabled: true,
		SecOpts: commongrpc.SecureOptions{
			UseTLS:      true,
			Key:         key,
			Certificate: cert,
		},
	}

	// create our listener
	lis := createListener(t)
	testAddress := lis.Addr().String()

	srv, err := commongrpc.NewGRPCServerFromListener(lis, cfg)
	require.NoError(t, err)
	testpb.RegisterEmptyServiceServer(srv.Server(), &emptyServiceServer{})

	go func() { _ = srv.Start() }()
	t.Cleanup(srv.Stop)

	certPool := x509.NewCertPool()
	certPool.AppendCertsFromPEM(caCert)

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
	certPath := filepath.Join("testdata", "dynamic_cert_update", "localhost", "server.crt")
	keyPath := filepath.Join("testdata", "dynamic_cert_update", "localhost", "server.key")
	tlsCert, err := tls.LoadX509KeyPair(certPath, keyPath)
	require.NoError(t, err)
	srv.SetServerCertificate(tlsCert)
	err = probeServer()
	require.NoError(t, err)

	// revert back to the old certificate, should fail.
	certPath = filepath.Join("testdata", "dynamic_cert_update", "notlocalhost", "server.crt")
	keyPath = filepath.Join("testdata", "dynamic_cert_update", "notlocalhost", "server.key")
	tlsCert, err = tls.LoadX509KeyPair(certPath, keyPath)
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
	defaultCipherSuites := commongrpc.DefaultTLSCipherSuites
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
	certPEM, err := os.ReadFile(filepath.Join("testdata", "certs", "Org1-server1-cert.pem"))
	require.NoError(t, err)
	keyPEM, err := os.ReadFile(filepath.Join("testdata", "certs", "Org1-server1-key.pem"))
	require.NoError(t, err)
	caPEM, err := os.ReadFile(filepath.Join("testdata", "certs", "Org1-cert.pem"))
	require.NoError(t, err)
	certPool, err := createCertPool([][]byte{caPEM})
	require.NoError(t, err)

	serverConfig := commongrpc.ServerConfig{
		HealthCheckEnabled: true,
		SecOpts: commongrpc.SecureOptions{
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
	srv, err := commongrpc.NewGRPCServerFromListener(lis, serverConfig)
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

	srvConfig := commongrpc.ServerConfig{HealthCheckEnabled: true}
	srvConfig.UnaryInterceptors = append(srvConfig.UnaryInterceptors, usi1)
	srvConfig.UnaryInterceptors = append(srvConfig.UnaryInterceptors, usi2)
	srvConfig.StreamInterceptors = append(srvConfig.StreamInterceptors, ssi1)
	srvConfig.StreamInterceptors = append(srvConfig.StreamInterceptors, ssi2)

	srv, err := commongrpc.NewGRPCServerFromListener(lis, srvConfig)
	require.NoError(t, err, "failed to create gRPC server")
	testpb.RegisterEmptyServiceServer(srv.Server(), &emptyServiceServer{})
	go func() { _ = srv.Start() }()
	t.Cleanup(srv.Stop)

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
		config  commongrpc.ServerConfig
		wantErr string
	}{
		{
			name:   "unset falls back to the package default",
			config: commongrpc.ServerConfig{HealthCheckEnabled: true},
		},
		{
			name:    "explicit recv limit is honored",
			config:  commongrpc.ServerConfig{HealthCheckEnabled: true, MaxRecvMsgSize: 1},
			wantErr: "received message larger than max",
		},
		{
			name:   "generous explicit limits pass",
			config: commongrpc.ServerConfig{HealthCheckEnabled: true, MaxRecvMsgSize: 1024, MaxSendMsgSize: 1024},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			lis := createListener(t)
			address := lis.Addr().String()
			srv, err := commongrpc.NewGRPCServerFromListener(lis, test.config)
			require.NoError(t, err)
			testpb.RegisterEchoServiceServer(srv.Server(), &echoServer{})
			go func() { _ = srv.Start() }()
			t.Cleanup(srv.Stop)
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
// where gServer.tls is nil and there is no configuration to add authorities to.
func TestSetClientRootCAsNoTLS(t *testing.T) {
	t.Parallel()

	lis := createListener(t)
	srv, err := commongrpc.NewGRPCServerFromListener(lis, commongrpc.ServerConfig{})
	require.NoError(t, err, "failed to create GRPCServer")
	require.False(t, srv.TLSEnabled())

	err = srv.SetClientRootCAs(nil)
	require.Error(t, err)
	require.ErrorContains(t, err, "TLS is not enabled")
}
