/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package grpc_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/connectivity"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/hyperledger-labs/fabric-smart-client/internal/tlsgen"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/proto"
	viewgrpc "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpc"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpc/testpb"
)

const testTimeout = 1 * time.Second // conservative

type echoServer struct {
	testpb.UnimplementedEchoServiceServer
}

func (*echoServer) EchoCall(_ context.Context,
	echo *testpb.Echo,
) (*testpb.Echo, error) {
	return echo, nil
}

func TestNewGRPCClient_GoodConfig(t *testing.T) {
	t.Parallel()
	testCerts := newTestCerts(t)

	config := viewgrpc.ClientConfig{}
	client, err := viewgrpc.NewGRPCClient(config)
	require.NoError(t, err)
	require.Equal(t, tls.Certificate{}, client.Certificate())
	require.False(t, client.TLSEnabled())
	require.False(t, client.MutualTLSRequired())

	secOpts := viewgrpc.SecureOptions{
		UseTLS: false,
	}
	config.SecOpts = secOpts
	client, err = viewgrpc.NewGRPCClient(config)
	require.NoError(t, err)
	require.Equal(t, tls.Certificate{}, client.Certificate())
	require.False(t, client.TLSEnabled())
	require.False(t, client.MutualTLSRequired())

	secOpts = viewgrpc.SecureOptions{
		UseTLS:            true,
		ServerRootCAs:     [][]byte{testCerts.caPEM},
		RequireClientCert: false,
	}
	config.SecOpts = secOpts
	client, err = viewgrpc.NewGRPCClient(config)
	require.NoError(t, err)
	require.True(t, client.TLSEnabled())
	require.False(t, client.MutualTLSRequired())

	secOpts = viewgrpc.SecureOptions{
		Certificate:       testCerts.certPEM,
		Key:               testCerts.keyPEM,
		UseTLS:            true,
		ServerRootCAs:     [][]byte{testCerts.caPEM},
		RequireClientCert: true,
	}
	config.SecOpts = secOpts
	client, err = viewgrpc.NewGRPCClient(config)
	require.NoError(t, err)
	require.True(t, client.TLSEnabled())
	require.True(t, client.MutualTLSRequired())
	require.Equal(t, testCerts.clientCert, client.Certificate())
}

func TestNewGRPCClient_BadConfig(t *testing.T) {
	t.Parallel()
	testCerts := newTestCerts(t)

	// bad root cert
	config := viewgrpc.ClientConfig{
		SecOpts: viewgrpc.SecureOptions{
			UseTLS:        true,
			ServerRootCAs: [][]byte{[]byte(badPEM)},
		},
	}
	_, err := viewgrpc.NewGRPCClient(config)
	require.Error(t, err)
	// TLSConfig names which pool failed and why, rather than just "error adding root
	// certificate".
	require.Contains(t, err.Error(), "server root CAs")
	require.Contains(t, err.Error(), "not a valid PEM block")

	// missing key
	missing := "both Key and Certificate are required when using mutual TLS"
	config.SecOpts = viewgrpc.SecureOptions{
		Certificate:       []byte("cert"),
		UseTLS:            true,
		RequireClientCert: true,
	}
	_, err = viewgrpc.NewGRPCClient(config)
	require.Error(t, err)
	require.Equal(t, missing, err.Error())

	// missing cert
	config.SecOpts = viewgrpc.SecureOptions{
		Key:               []byte("key"),
		UseTLS:            true,
		RequireClientCert: true,
	}
	_, err = viewgrpc.NewGRPCClient(config)
	require.Error(t, err)
	require.Equal(t, missing, err.Error())

	// bad key
	failed := "failed loading TLS key pair"
	config.SecOpts = viewgrpc.SecureOptions{
		Certificate:       testCerts.certPEM,
		Key:               []byte(badPEM),
		UseTLS:            true,
		RequireClientCert: true,
	}
	_, err = viewgrpc.NewGRPCClient(config)
	require.Error(t, err)
	require.Contains(t, err.Error(), failed)

	// bad cert
	config.SecOpts = viewgrpc.SecureOptions{
		Certificate:       []byte(badPEM),
		Key:               testCerts.keyPEM,
		UseTLS:            true,
		RequireClientCert: true,
	}
	_, err = viewgrpc.NewGRPCClient(config)
	require.Error(t, err)
	require.Contains(t, err.Error(), failed)
}

func TestNewConnection(t *testing.T) {
	t.Parallel()
	testCerts := newTestCerts(t)

	l := createListener(t)
	badAddress := l.Addr().String()

	certPool := x509.NewCertPool()
	ok := certPool.AppendCertsFromPEM(testCerts.caPEM)
	if !ok {
		t.Fatal("failed to create test root cert pool")
	}

	tests := []struct {
		name          string
		clientAddress string
		config        viewgrpc.ClientConfig
		serverTLS     *tls.Config
		success       bool
		errorMsg      string
	}{
		{
			name: "client / server same port",
			config: viewgrpc.ClientConfig{
				Timeout: testTimeout,
			},
			success: true,
		},
		{
			name:          "client / server wrong port",
			clientAddress: badAddress,
			config: viewgrpc.ClientConfig{
				Timeout: time.Second,
			},
			success:  false,
			errorMsg: "(connection refused|context deadline exceeded)",
		},
		{
			name:          "client / server wrong port but with asynchronous should succeed",
			clientAddress: badAddress,
			config: viewgrpc.ClientConfig{
				AsyncConnect: true,
				Timeout:      testTimeout,
			},
			success: true,
		},
		{
			name: "client TLS / server no TLS",
			config: viewgrpc.ClientConfig{
				SecOpts: viewgrpc.SecureOptions{
					Certificate:       testCerts.certPEM,
					Key:               testCerts.keyPEM,
					UseTLS:            true,
					ServerRootCAs:     [][]byte{testCerts.caPEM},
					RequireClientCert: true,
				},
				Timeout: time.Second,
			},
			success:  false,
			errorMsg: "(?s)context deadline exceeded.*tls: first record does not look like a TLS handshake",
		},
		{
			name: "client TLS / server TLS match",
			config: viewgrpc.ClientConfig{
				SecOpts: viewgrpc.SecureOptions{
					Certificate:   testCerts.certPEM,
					Key:           testCerts.keyPEM,
					UseTLS:        true,
					ServerRootCAs: [][]byte{testCerts.caPEM},
				},
				Timeout: testTimeout,
			},
			serverTLS: &tls.Config{
				Certificates: []tls.Certificate{testCerts.serverCert},
			},
			success: true,
		},
		{
			name: "client TLS / server TLS no server roots",
			config: viewgrpc.ClientConfig{
				SecOpts: viewgrpc.SecureOptions{
					Certificate:   testCerts.certPEM,
					Key:           testCerts.keyPEM,
					UseTLS:        true,
					ServerRootCAs: [][]byte{},
				},
				Timeout: testTimeout,
			},
			serverTLS: &tls.Config{
				Certificates: []tls.Certificate{testCerts.serverCert},
			},
			success:  false,
			errorMsg: "(?s)context deadline exceeded.*x509: (.*certificate is not trusted|certificate signed by unknown authority)",
		},
		{
			name: "client TLS / server TLS missing client cert",
			config: viewgrpc.ClientConfig{
				SecOpts: viewgrpc.SecureOptions{
					Certificate:   testCerts.certPEM,
					Key:           testCerts.keyPEM,
					UseTLS:        true,
					ServerRootCAs: [][]byte{testCerts.caPEM},
				},
				Timeout: testTimeout,
			},
			serverTLS: &tls.Config{
				Certificates: []tls.Certificate{testCerts.serverCert},
				ClientAuth:   tls.RequireAndVerifyClientCert,
				MaxVersion:   tls.VersionTLS12, // https://github.com/golang/go/issues/33368
			},
			success:  false,
			errorMsg: "(tls: bad certificate|handshake failure)",
		},
		{
			name: "client TLS / server TLS client cert",
			config: viewgrpc.ClientConfig{
				SecOpts: viewgrpc.SecureOptions{
					Certificate:       testCerts.certPEM,
					Key:               testCerts.keyPEM,
					UseTLS:            true,
					RequireClientCert: true,
					ServerRootCAs:     [][]byte{testCerts.caPEM},
				},
				Timeout: testTimeout,
			},
			serverTLS: &tls.Config{
				Certificates: []tls.Certificate{testCerts.serverCert},
				ClientAuth:   tls.RequireAndVerifyClientCert,
				ClientCAs:    certPool,
			},
			success: true,
		},
		{
			name: "server TLS pinning success",
			config: viewgrpc.ClientConfig{
				SecOpts: viewgrpc.SecureOptions{
					VerifyCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
						if bytes.Equal(rawCerts[0], testCerts.serverCert.Certificate[0]) {
							return nil
						}
						panic("mismatched certificate")
					},
					Certificate:       testCerts.certPEM,
					Key:               testCerts.keyPEM,
					UseTLS:            true,
					RequireClientCert: true,
					ServerRootCAs:     [][]byte{testCerts.caPEM},
				},
				Timeout: testTimeout,
			},
			serverTLS: &tls.Config{
				Certificates: []tls.Certificate{testCerts.serverCert},
				ClientAuth:   tls.RequireAndVerifyClientCert,
				ClientCAs:    certPool,
			},
			success: true,
		},
		{
			name: "server TLS pinning failure",
			config: viewgrpc.ClientConfig{
				SecOpts: viewgrpc.SecureOptions{
					VerifyCertificate: func(_ [][]byte, _ [][]*x509.Certificate) error {
						return errors.New("TLS certificate mismatch")
					},
					Certificate:       testCerts.certPEM,
					Key:               testCerts.keyPEM,
					UseTLS:            true,
					RequireClientCert: true,
					ServerRootCAs:     [][]byte{testCerts.caPEM},
				},
				Timeout: testTimeout,
			},
			serverTLS: &tls.Config{
				Certificates: []tls.Certificate{testCerts.serverCert},
				ClientAuth:   tls.RequireAndVerifyClientCert,
				ClientCAs:    certPool,
			},
			success:  false,
			errorMsg: "(?s)context deadline exceeded.*TLS certificate mismatch",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			lis := createListener(t)
			serverOpts := []grpc.ServerOption{}
			if test.serverTLS != nil {
				serverOpts = append(serverOpts, grpc.Creds(credentials.NewTLS(test.serverTLS)))
			}
			srv := grpc.NewServer(serverOpts...)
			t.Cleanup(srv.Stop)
			go func() {
				_ = srv.Serve(lis)
			}()
			client, err := viewgrpc.NewGRPCClient(test.config)
			require.NoError(t, err, "error creating client for test")
			address := lis.Addr().String()
			if test.clientAddress != "" {
				address = test.clientAddress
			}
			conn, err := client.NewConnection(t.Context(), address)
			if test.success {
				require.NoError(t, err)
				require.NotNil(t, conn)
			} else {
				t.Log(errors.WithStack(err))
				require.Regexp(t, test.errorMsg, err.Error())
			}
		})
	}
}

// TestNewConnection_FailsFastWhenNothingListens checks that a blocking connection to a
// closed port fails on the first failed attempt instead of waiting out Timeout.
func TestNewConnection_FailsFastWhenNothingListens(t *testing.T) {
	t.Parallel()
	l := createListener(t)
	address := l.Addr().String()
	require.NoError(t, l.Close())

	client, err := viewgrpc.NewGRPCClient(viewgrpc.ClientConfig{Timeout: time.Minute})
	require.NoError(t, err)
	start := time.Now()
	_, err = client.NewConnection(t.Context(), address)
	require.ErrorContains(t, err, "connection attempt failed")
	require.Less(t, time.Since(start), 30*time.Second, "must not wait for Timeout")
}

// TestNewConnection_FailsFastWhenNameDoesNotResolve checks that a blocking connection to a
// name that does not resolve fails without waiting out Timeout. The .invalid top-level
// domain never resolves (RFC 2606).
func TestNewConnection_FailsFastWhenNameDoesNotResolve(t *testing.T) {
	t.Parallel()
	client, err := viewgrpc.NewGRPCClient(viewgrpc.ClientConfig{Timeout: time.Minute})
	require.NoError(t, err)
	start := time.Now()
	_, err = client.NewConnection(t.Context(), "peer0.org1.invalid:7051")
	require.ErrorContains(t, err, "connection attempt failed")
	require.Less(t, time.Since(start), 30*time.Second, "must not wait for Timeout")
}

// TestNewConnection_AsyncConnectsAtOnce checks that an asynchronous connection is returned
// for an address nothing listens on, starts connecting without waiting for an RPC, and keeps
// the address as its target.
func TestNewConnection_AsyncConnectsAtOnce(t *testing.T) {
	t.Parallel()
	l := createListener(t)
	address := l.Addr().String()
	require.NoError(t, l.Close())

	async, err := viewgrpc.NewGRPCClient(viewgrpc.ClientConfig{Timeout: time.Minute, AsyncConnect: true})
	require.NoError(t, err)
	conn, err := async.NewConnection(t.Context(), address)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	require.Equal(t, address, conn.Target(), "the target is the address, which callers use as the endpoint's name")
	require.Eventually(t, func() bool { return conn.GetState() != connectivity.Idle }, 10*time.Second, 10*time.Millisecond,
		"an asynchronous connection starts connecting without waiting for an RPC")
}

// TestNewConnection_ContextEndsWait checks that a cancelled context ends a blocking
// connection's wait for readiness before Timeout passes.
func TestNewConnection_ContextEndsWait(t *testing.T) {
	t.Parallel()
	// A listener that never accepts, so the connection attempt hangs.
	l := createListener(t)

	client, err := viewgrpc.NewGRPCClient(viewgrpc.ClientConfig{Timeout: time.Minute})
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(200*time.Millisecond, cancel)
	start := time.Now()
	_, err = client.NewConnection(ctx, l.Addr().String())
	require.ErrorIs(t, err, context.Canceled)
	require.Less(t, time.Since(start), 30*time.Second, "must not wait for Timeout")
}

// TestNewConnection_TimeoutReportsDeadline checks that a connection that is still not
// ready when Timeout passes reports the deadline.
func TestNewConnection_TimeoutReportsDeadline(t *testing.T) {
	t.Parallel()
	// A listener that never accepts, so the connection attempt hangs.
	l := createListener(t)

	client, err := viewgrpc.NewGRPCClient(viewgrpc.ClientConfig{Timeout: 200 * time.Millisecond})
	require.NoError(t, err)
	_, err = client.NewConnection(t.Context(), l.Addr().String())
	require.ErrorIs(t, err, context.DeadlineExceeded)
}

// A client presents its keypair only when mutual TLS is asked for. Asserted directly rather
// than through a handshake: the alert a server sends for a *missing* client certificate and
// for an *unverifiable* one differ, and which one arrives varies by platform — so the alert
// text in TestNewConnection is not a reliable pin for this behaviour. It caught a regression
// here on Linux CI while passing on macOS.
func TestClientPresentsKeypairOnlyForMutualTLS(t *testing.T) {
	t.Parallel()
	testCerts := newTestCerts(t)
	dial := func(requireClientCert bool) *viewgrpc.Client {
		c, err := viewgrpc.NewGRPCClient(viewgrpc.ClientConfig{
			SecOpts: viewgrpc.SecureOptions{
				UseTLS:            true,
				Certificate:       testCerts.certPEM,
				Key:               testCerts.keyPEM,
				ServerRootCAs:     [][]byte{testCerts.caPEM},
				RequireClientCert: requireClientCert,
			},
		})
		require.NoError(t, err)
		return c
	}

	require.NotEmpty(t, dial(true).Certificate().Certificate,
		"mutual TLS must present the configured keypair")
	require.Empty(t, dial(false).Certificate().Certificate,
		"without RequireClientCert the keypair must be withheld, not offered to the server")
}

func TestNewConnection_TLSCertificateSANMismatch(t *testing.T) {
	t.Parallel()

	// Create a CA
	ca, err := tlsgen.NewCA()
	require.NoError(t, err)

	// Create a server certificate with a specific hostname
	serverCertKeyPair, err := ca.NewServerCertKeyPair("correct-hostname.example.com")
	require.NoError(t, err)

	serverCert, err := tls.X509KeyPair(serverCertKeyPair.Cert, serverCertKeyPair.Key)
	require.NoError(t, err)

	// Start a TLS server
	lis := createListener(t)

	serverTLS := &tls.Config{
		Certificates: []tls.Certificate{serverCert},
	}

	srv := grpc.NewServer(grpc.Creds(credentials.NewTLS(serverTLS)))
	t.Cleanup(srv.Stop)
	go func() {
		_ = srv.Serve(lis)
	}()

	// Create a client that will connect to the server
	// The client expects "correct-hostname.example.com" but will connect to 127.0.0.1
	// This should cause a SAN mismatch error
	client, err := viewgrpc.NewGRPCClient(viewgrpc.ClientConfig{
		SecOpts: viewgrpc.SecureOptions{
			UseTLS:        true,
			ServerRootCAs: [][]byte{ca.CertBytes()},
		},
		Timeout: 2 * time.Second,
	})
	require.NoError(t, err)

	address := lis.Addr().String()

	// This should fail with a certificate error, not a timeout
	conn, err := client.NewConnection(t.Context(), address)

	// Assert that we get an error
	require.Error(t, err)
	if conn != nil {
		_ = conn.Close()
	}

	// The error should contain certificate/x509/SAN information, not just "context deadline exceeded"
	errMsg := err.Error()
	t.Logf("Error message: %s", errMsg)

	// Before the fix, this would be "context deadline exceeded"
	// After the fix, it should contain certificate validation error details
	require.Contains(t, errMsg, "x509", "Error should contain x509 certificate validation details")
}

func TestSetServerRootCAs(t *testing.T) {
	t.Parallel()
	testCerts := newTestCerts(t)

	config := viewgrpc.ClientConfig{
		SecOpts: viewgrpc.SecureOptions{
			UseTLS:        true,
			ServerRootCAs: [][]byte{testCerts.caPEM},
		},
		Timeout: testTimeout,
	}
	client, err := viewgrpc.NewGRPCClient(config)
	require.NoError(t, err, "error creating base client")

	// set up test TLS server
	lis := createListener(t)
	address := lis.Addr().String()
	t.Logf("server listening on [%s]", lis.Addr().String())
	t.Logf("client will use [%s]", address)
	srv := grpc.NewServer(grpc.Creds(credentials.NewTLS(&tls.Config{
		Certificates: []tls.Certificate{testCerts.serverCert},
	})))
	t.Cleanup(srv.Stop)
	go func() {
		_ = srv.Serve(lis)
	}()

	// initial config should work
	t.Log("running initial good config")
	conn, err := client.NewConnection(t.Context(), address)
	require.NoError(t, err)
	require.NotNil(t, conn)
	if conn != nil {
		_ = conn.Close()
	}

	// no root testCerts
	t.Log("running bad config")
	err = client.SetServerRootCAs([][]byte{})
	require.NoError(t, err)
	// now connection should fail
	_, err = client.NewConnection(t.Context(), address)
	require.Error(t, err)

	// good root cert
	t.Log("running good config")
	err = client.SetServerRootCAs([][]byte{testCerts.caPEM})
	require.NoError(t, err)
	// now connection should succeed again
	conn, err = client.NewConnection(t.Context(), address)
	require.NoError(t, err)
	require.NotNil(t, conn)
	if conn != nil {
		_ = conn.Close()
	}

	// bad root cert
	t.Log("running bad root cert")
	err = client.SetServerRootCAs([][]byte{[]byte(badPEM)})
	require.Contains(t, err.Error(), "error adding root certificate")
}

func TestSetMessageSize(t *testing.T) {
	t.Parallel()

	// setup test server
	lis := createListener(t)
	address := lis.Addr().String()
	srv, err := viewgrpc.NewGRPCServerFromListener(lis, viewgrpc.ServerConfig{HealthCheckEnabled: true})
	require.NoError(t, err, "failed to create test server")
	testpb.RegisterEchoServiceServer(srv.Server(), &echoServer{})
	go func() { _ = srv.Start() }()
	t.Cleanup(func() { _ = srv.Stop(context.Background()) })

	waitServerReady(t, address, grpc.WithTransportCredentials(insecure.NewCredentials()))

	tests := []struct {
		name        string
		maxRecvSize int
		maxSendSize int
		failRecv    bool
		failSend    bool
	}{
		{
			name:     "defaults should pass",
			failRecv: false,
			failSend: false,
		},
		{
			name:        "non-defaults should pass",
			failRecv:    false,
			failSend:    false,
			maxRecvSize: 20,
			maxSendSize: 20,
		},
		{
			name:        "recv should fail",
			failRecv:    true,
			failSend:    false,
			maxRecvSize: 1,
		},
		{
			name:        "send should fail",
			failRecv:    false,
			failSend:    true,
			maxSendSize: 1,
		},
	}

	require.NoError(t, err, "error creating test client")
	// run tests
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			t.Log(test.name)
			// set up test client
			client, err := viewgrpc.NewGRPCClient(viewgrpc.ClientConfig{
				Timeout: testTimeout,
			})
			require.NoError(t, err)
			if test.maxRecvSize > 0 {
				client.SetMaxRecvMsgSize(test.maxRecvSize)
			}
			if test.maxSendSize > 0 {
				client.SetMaxSendMsgSize(test.maxSendSize)
			}
			conn, err := client.NewConnection(t.Context(), address)
			require.NoError(t, err)
			t.Cleanup(func() {
				_ = conn.Close
			})
			defer func() { _ = conn.Close() }()
			// create service client from conn
			svcClient := testpb.NewEchoServiceClient(conn)
			callCtx := t.Context()
			callCtx, cancel := context.WithTimeout(callCtx, testTimeout)
			t.Cleanup(cancel)
			// invoke service
			echo := &testpb.Echo{
				Payload: []byte{0, 0, 0, 0, 0},
			}
			resp, err := svcClient.EchoCall(callCtx, echo)
			if !test.failRecv && !test.failSend {
				require.NoError(t, err)
				require.True(t, proto.Equal(echo, resp))
			}
			if test.failSend {
				t.Logf("send error: %v", err)
				require.Contains(t, err.Error(), "trying to send message larger than max")
			}
			if test.failRecv {
				t.Logf("recv error: %v", err)
				require.Contains(t, err.Error(), "received message larger than max")
			}
		})
	}
}

// TestClientConfigMessageSize is TestSetMessageSize's declarative twin: the limits arrive in
// the ClientConfig instead of through SetMaxRecvMsgSize after the fact, because that is the
// only form a yaml-configured endpoint can express.
func TestClientConfigMessageSize(t *testing.T) {
	t.Parallel()

	lis := createListener(t)
	address := lis.Addr().String()
	srv, err := viewgrpc.NewGRPCServerFromListener(lis, viewgrpc.ServerConfig{HealthCheckEnabled: true})
	require.NoError(t, err)
	testpb.RegisterEchoServiceServer(srv.Server(), &echoServer{})
	go func() { _ = srv.Start() }()
	t.Cleanup(func() { _ = srv.Stop(context.Background()) })
	waitServerReady(t, address, grpc.WithTransportCredentials(insecure.NewCredentials()))

	tests := []struct {
		name    string
		config  viewgrpc.ClientConfig
		wantErr string
	}{
		{
			name:   "unset falls back to the package default",
			config: viewgrpc.ClientConfig{Timeout: testTimeout},
		},
		{
			name:    "explicit recv limit is honored",
			config:  viewgrpc.ClientConfig{Timeout: testTimeout, MaxRecvMsgSize: 1},
			wantErr: "received message larger than max",
		},
		{
			name:    "explicit send limit is honored",
			config:  viewgrpc.ClientConfig{Timeout: testTimeout, MaxSendMsgSize: 1},
			wantErr: "trying to send message larger than max",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			client, err := viewgrpc.NewGRPCClient(test.config)
			require.NoError(t, err)
			conn, err := client.NewConnection(t.Context(), address)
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

// TestCreateGRPCClientCarriesMessageSize proves the ConnectionConfig -> ClientConfig hop keeps
// the limits, which is the path every yaml-configured endpoint (Fabric peers and orderers,
// Fabric-x services) takes.
func TestCreateGRPCClientCarriesMessageSize(t *testing.T) {
	t.Parallel()

	lis := createListener(t)
	address := lis.Addr().String()
	srv, err := viewgrpc.NewGRPCServerFromListener(lis, viewgrpc.ServerConfig{HealthCheckEnabled: true})
	require.NoError(t, err)
	testpb.RegisterEchoServiceServer(srv.Server(), &echoServer{})
	go func() { _ = srv.Start() }()
	t.Cleanup(func() { _ = srv.Stop(context.Background()) })
	waitServerReady(t, address, grpc.WithTransportCredentials(insecure.NewCredentials()))

	client, err := viewgrpc.CreateGRPCClient(&viewgrpc.ConnectionConfig{
		Address:           address,
		ConnectionTimeout: testTimeout,
		MaxRecvMsgSize:    1,
	})
	require.NoError(t, err)
	conn, err := client.NewConnection(t.Context(), address)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	ctx, cancel := context.WithTimeout(t.Context(), testTimeout)
	t.Cleanup(cancel)
	_, err = testpb.NewEchoServiceClient(conn).EchoCall(ctx, &testpb.Echo{Payload: []byte{0, 0, 0, 0, 0}})
	require.ErrorContains(t, err, "received message larger than max")
}

// testCerts is a CA with one client and one server certificate it signed.
// certPEM and keyPEM are the client's, in PEM.
type testCerts struct {
	caPEM      []byte
	certPEM    []byte
	keyPEM     []byte
	clientCert tls.Certificate
	serverCert tls.Certificate
}

func newTestCerts(t *testing.T) testCerts {
	t.Helper()

	ca, err := tlsgen.NewCA()
	require.NoError(t, err)
	client, err := ca.NewClientCertKeyPair()
	require.NoError(t, err)
	server, err := ca.NewServerCertKeyPair("localhost", "127.0.0.1")
	require.NoError(t, err)

	// tlsgen issues server certificates for ten years. macOS rejects a TLS server
	// certificate valid longer than 825 days before it checks trust, so re-sign this
	// one for a year: otherwise TestNewConnection's "no server roots" case would fail
	// for the lifetime and no longer show that the client rejects an unknown CA.
	caBlock, _ := pem.Decode(ca.CertBytes())
	caCert, err := x509.ParseCertificate(caBlock.Bytes)
	require.NoError(t, err)
	template := *server.TLSCert
	template.NotAfter = time.Now().Add(365 * 24 * time.Hour)
	serverDER, err := x509.CreateCertificate(rand.Reader, &template, caCert, server.Public(), ca.Signer())
	require.NoError(t, err)
	serverPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: serverDER})

	certs := testCerts{caPEM: ca.CertBytes(), certPEM: client.Cert, keyPEM: client.Key}
	certs.clientCert, err = tls.X509KeyPair(client.Cert, client.Key)
	require.NoError(t, err)
	certs.serverCert, err = tls.X509KeyPair(serverPEM, server.Key)
	require.NoError(t, err)

	return certs
}

func TestDynamicClientTLSLoading(t *testing.T) {
	t.Parallel()
	ca1, err := tlsgen.NewCA()
	require.NoError(t, err)

	ca2, err := tlsgen.NewCA()
	require.NoError(t, err)

	clientKP, err := ca1.NewClientCertKeyPair()
	require.NoError(t, err)

	serverKP, err := ca2.NewServerCertKeyPair("127.0.0.1")
	require.NoError(t, err)

	client, err := viewgrpc.NewGRPCClient(viewgrpc.ClientConfig{
		AsyncConnect: true,
		Timeout:      time.Second * 1,
		SecOpts: viewgrpc.SecureOptions{
			UseTLS:        true,
			ServerRootCAs: [][]byte{ca1.CertBytes()},
			Certificate:   clientKP.Cert,
			Key:           clientKP.Key,
		},
	})
	require.NoError(t, err)

	server, err := viewgrpc.NewGRPCServer("127.0.0.1:0", viewgrpc.ServerConfig{
		HealthCheckEnabled: true,
		Logger:             logging.MustGetLogger(),
		SecOpts: viewgrpc.SecureOptions{
			UseTLS:      true,
			Key:         serverKP.Key,
			Certificate: serverKP.Cert,
		},
	})
	require.NoError(t, err)

	var wg sync.WaitGroup

	wg.Go(func() {
		_ = server.Start()
	})

	conn, err := client.NewConnection(t.Context(), server.Address())
	require.NoError(t, err)
	require.NotNil(t, conn)

	waitForConnState := func(state connectivity.State, succeedOrFail string) {
		deadline := time.Now().Add(time.Second * 30)
		for conn.GetState() != state {
			time.Sleep(time.Millisecond * 10)
			if time.Now().After(deadline) {
				t.Fatalf("Test timed out, waited for connection to %s", succeedOrFail)
			}
			if conn.GetState().String() == "IDLE" {
				conn.Connect()
			}
		}
	}

	// Poll the connection state to wait for it to fail
	waitForConnState(connectivity.TransientFailure, "fail")

	// Update the TLS root CAs with the good one. DynamicClientCredentials clones the config
	// on every handshake, so the change is picked up by the retry on an existing connection.
	require.NoError(t, client.SetServerRootCAs([][]byte{ca2.CertBytes()}))

	// Reset exponential back-off to make the test faster
	conn.ResetConnectBackoff()

	// Poll the connection state to wait for it to succeed
	waitForConnState(connectivity.Ready, "succeed")

	err = conn.Close()
	require.NoError(t, err)

	_ = server.Stop(context.Background())
	wg.Wait()
}
