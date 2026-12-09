/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package grpcconn_test

import (
	"crypto/tls"
	"crypto/x509"
	"net"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging/loggingtest"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
)

func TestCreds(t *testing.T) {
	t.Parallel()

	org := testOrgs[0]
	certPool := x509.NewCertPool()
	ok := certPool.AppendCertsFromPEM(org.rootCA)
	if !ok {
		t.Fatalf("failed to create certPool")
	}
	cert, err := tls.X509KeyPair(org.serverCerts[0].certPEM, org.serverCerts[0].keyPEM)
	require.NoError(t, err, "failed to load TLS certificate")

	tlsConfig := &tls.Config{
		Certificates: []tls.Certificate{cert},
	}

	config := grpcconn.NewTLSConfig(tlsConfig)

	logger, recorder := loggingtest.NewTestLogger(t)

	creds := grpcconn.NewServerTransportCredentials(config, logger)
	_, _, err = creds.ClientHandshake(t.Context(), "", nil)
	require.EqualError(t, err, grpcconn.ErrClientHandshakeNotImplemented.Error())
	//lint:ignore SA1019: creds.OverrideServerName is deprecated: use grpc.WithAuthority instead. Will be supported throughout 1.x.
	err = creds.OverrideServerName("") //nolint:all
	require.EqualError(t, err, grpcconn.ErrOverrideHostnameNotSupported.Error())
	//lint:ignore SA1019: creds.Info().SecurityVersion is deprecated: please use Peer.AuthInfo.
	require.Equal(t, "1.2", creds.Info().SecurityVersion) //nolint:all
	require.Equal(t, "tls", creds.Info().SecurityProtocol)

	lis := createListener(t)
	_, port, err := net.SplitHostPort(lis.Addr().String())
	require.NoError(t, err)
	addr := net.JoinHostPort("localhost", port)

	handshake := func(wg *sync.WaitGroup) {
		defer wg.Done()
		conn, err := lis.Accept()
		if err != nil {
			t.Logf("failed to accept connection [%s]", err)
		}
		_, _, err = creds.ServerHandshake(conn)
		if err != nil {
			t.Logf("ServerHandshake error [%s]", err)
		}
	}

	wg := &sync.WaitGroup{}
	wg.Add(1)
	go handshake(wg)
	_, err = tls.Dial("tcp", addr, &tls.Config{RootCAs: certPool})
	wg.Wait()
	require.NoError(t, err)

	wg = &sync.WaitGroup{}
	wg.Add(1)
	go handshake(wg)
	_, err = tls.Dial("tcp", addr, &tls.Config{
		RootCAs:    certPool,
		MaxVersion: tls.VersionTLS10,
	})
	wg.Wait()
	require.True(t,
		strings.Contains(err.Error(), "tls: no supported versions satisfy MinVersion and MaxVersion") || // go1.17
			strings.Contains(err.Error(), "protocol version not supported"), // go1.18
	)
	require.Contains(t, recorder.Messages()[0], "TLS handshake failed with error")
}

func TestNewTLSConfig(t *testing.T) {
	t.Parallel()
	tlsConfig := &tls.Config{}

	config := grpcconn.NewTLSConfig(tlsConfig)

	require.NotEmpty(t, config, "TLSConfig is not empty")
}

func TestConfig(t *testing.T) {
	t.Parallel()
	config := grpcconn.NewTLSConfig(&tls.Config{
		ServerName: "bueno",
	})

	configCopy := config.Config()

	certPool := x509.NewCertPool()
	config.SetClientCAs(certPool)

	require.NotEqual(t, config.Config(), &configCopy, "TLSConfig should have new certs")
}

func TestAddRootCA(t *testing.T) {
	t.Parallel()

	caPEM := testOrgs[0].rootCA

	cert := &x509.Certificate{
		EmailAddresses: []string{"test@foobar.com"},
	}

	expectedCertPool := x509.NewCertPool()
	ok := expectedCertPool.AppendCertsFromPEM(caPEM)
	if !ok {
		t.Fatalf("failed to create expected certPool")
	}

	expectedCertPool.AddCert(cert)

	certPool := x509.NewCertPool()
	ok = certPool.AppendCertsFromPEM(caPEM)
	if !ok {
		t.Fatalf("failed to create certPool")
	}

	tlsConfig := &tls.Config{
		ClientCAs: certPool,
	}
	config := grpcconn.NewTLSConfig(tlsConfig)

	require.Equal(t, config.Config().ClientCAs, certPool)

	config.AddClientRootCA(cert)

	//lint:ignore SA1019: config.Config().ClientCAs.Subjects has been deprecated since Go 1.18: if s was returned by [SystemCertPool], Subjects will not include the system roots.
	require.Equal(t, config.Config().ClientCAs.Subjects(), expectedCertPool.Subjects(), "The CertPools should be equal") //nolint:all
}

func TestSetClientCAs(t *testing.T) {
	t.Parallel()
	tlsConfig := &tls.Config{
		Certificates: []tls.Certificate{},
	}
	config := grpcconn.NewTLSConfig(tlsConfig)

	require.Empty(t, config.Config().ClientCAs, "No CertPool should be defined")

	certPool := x509.NewCertPool()
	config.SetClientCAs(certPool)

	require.NotNil(t, config.Config().ClientCAs, "The CertPools' should not be the same")
}
