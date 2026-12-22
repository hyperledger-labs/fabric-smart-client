/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package server_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/tlsgen"
	vmock "github.com/hyperledger-labs/fabric-smart-client/internal/view/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/web/server"
)

const someURL = "/some-URL"

// tlsFixture holds a CA, server options that require a client certificate
// issued by it, and a client certificate that satisfies them.
type tlsFixture struct {
	ca         tlsgen.CA
	options    server.Options
	clientCert tls.Certificate
}

func newTLSFixture(t *testing.T) *tlsFixture {
	t.Helper()
	ca, err := tlsgen.NewCA()
	require.NoError(t, err)
	serverKeyPair, err := ca.NewServerCertKeyPair("127.0.0.1")
	require.NoError(t, err)
	clientKeyPair, err := ca.NewClientCertKeyPair()
	require.NoError(t, err)
	clientCert, err := tls.X509KeyPair(clientKeyPair.Cert, clientKeyPair.Key)
	require.NoError(t, err)

	return &tlsFixture{
		ca: ca,
		options: server.Options{
			ListenAddress: "127.0.0.1:0",
			TLS: grpcconn.SecureOptions{
				UseTLS:            true,
				Certificate:       serverKeyPair.Cert,
				Key:               serverKeyPair.Key,
				RequireClientCert: true,
				ClientRootCAs:     [][]byte{ca.CertBytes()},
			},
		},
		clientCert: clientCert,
	}
}

// client returns an HTTP client that trusts the fixture's CA and, if
// withClientCert is set, presents the fixture's client certificate.
func (f *tlsFixture) client(withClientCert bool) *http.Client {
	rootCAs := x509.NewCertPool()
	rootCAs.AppendCertsFromPEM(f.ca.CertBytes())
	tlsConfig := &tls.Config{RootCAs: rootCAs}
	if withClientCert {
		tlsConfig.Certificates = []tls.Certificate{f.clientCert}
	}
	return &http.Client{Transport: &http.Transport{TLSClientConfig: tlsConfig}}
}

// newServer returns a server for options that is stopped when t ends.
func newServer(t *testing.T, options server.Options) *server.Server {
	t.Helper()
	srv := server.NewServer(options)
	t.Cleanup(func() { _ = srv.Stop(context.Background()) })
	return srv
}

func TestServer(t *testing.T) {
	t.Parallel()

	t.Run("rejects a client connecting without mutual TLS", func(t *testing.T) {
		t.Parallel()
		f := newTLSFixture(t)
		srv := newServer(t, f.options)
		require.NoError(t, srv.Start())

		resp, err := f.client(false).Get(fmt.Sprintf("https://%s%s", srv.Addr(), someURL)) //nolint:bodyclose // the handshake fails, so there is no body
		require.ErrorContains(t, err, "remote error: tls: certificate required")
		require.Nil(t, resp)
	})

	t.Run("hosts a secure endpoint for additional APIs when added", func(t *testing.T) {
		t.Parallel()
		f := newTLSFixture(t)
		srv := newServer(t, f.options)
		srv.RegisterHandler(someURL, textHandler("secure"), server.RequireClientCert)
		require.NoError(t, srv.Start())

		resp, err := f.client(true).Get(fmt.Sprintf("https://%s%s", srv.Addr(), someURL))
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()
		require.Equal(t, http.StatusOK, resp.StatusCode)
		require.Equal(t, "text/plain; charset=utf-8", resp.Header.Get("Content-Type"))
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.Equal(t, "secure", string(body))
	})

	t.Run("accepts clients without certificates when TLS is enabled without client authentication", func(t *testing.T) {
		t.Parallel()
		f := newTLSFixture(t)
		f.options.TLS.RequireClientCert = false
		f.options.TLS.ClientRootCAs = nil // no client CAs at all: NoClientCert
		srv := newServer(t, f.options)
		srv.RegisterHandler(someURL, textHandler("open"), server.NoClientAuth)
		require.NoError(t, srv.Start())

		resp, err := f.client(false).Get(fmt.Sprintf("https://%s%s", srv.Addr(), someURL))
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()
		require.Equal(t, http.StatusOK, resp.StatusCode)
	})

	for _, auth := range []server.ClientAuth{0, server.RequireClientCert, 42} {
		t.Run(fmt.Sprintf("refuses a client without a certificate for ClientAuth(%d)", int(auth)), func(t *testing.T) {
			t.Parallel()
			f := newTLSFixture(t)
			f.options.TLS.RequireClientCert = false
			f.options.TLS.ClientRootCAs = nil
			srv := newServer(t, f.options)
			srv.RegisterHandler(someURL, textHandler("secure"), auth)
			require.NoError(t, srv.Start())

			resp, err := f.client(false).Get(fmt.Sprintf("https://%s%s", srv.Addr(), someURL))
			require.NoError(t, err)
			defer func() { _ = resp.Body.Close() }()
			require.Equal(t, http.StatusUnauthorized, resp.StatusCode)
		})
	}

	t.Run("does not host an insecure endpoint for additional APIs by default when TLS is disabled", func(t *testing.T) {
		t.Parallel()
		f := newTLSFixture(t)
		f.options.TLS.UseTLS = false
		srv := newServer(t, f.options)
		require.NoError(t, srv.Start())

		resp, err := f.client(true).Get(fmt.Sprintf("http://%s%s", srv.Addr(), someURL))
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()
		require.Equal(t, http.StatusNotFound, resp.StatusCode)
	})

	t.Run("returns an error when listen fails", func(t *testing.T) {
		t.Parallel()
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		require.NoError(t, err)
		t.Cleanup(func() { _ = listener.Close() })

		f := newTLSFixture(t)
		f.options.ListenAddress = listener.Addr().String()
		srv := newServer(t, f.options)
		require.ErrorContains(t, srv.Start(), "bind: address already in use")
	})

	// Configuration from core.yaml is validated before it reaches this package; a
	// programmatic caller can still pass material that is missing or does not parse.
	t.Run("returns an error when a bad TLS configuration is provided", func(t *testing.T) {
		t.Parallel()
		f := newTLSFixture(t)
		f.options.TLS.Certificate = []byte("not a certificate")
		srv := newServer(t, f.options)
		require.ErrorContains(t, srv.Start(), "failed loading TLS key pair")
	})

	t.Run("returns an error when TLS is on without a certificate", func(t *testing.T) {
		t.Parallel()
		f := newTLSFixture(t)
		f.options.TLS.Certificate, f.options.TLS.Key = nil, nil
		srv := newServer(t, f.options)
		require.ErrorContains(t, srv.Start(), "failed loading TLS key pair")
	})

	t.Run("runs until signalled", func(t *testing.T) {
		t.Parallel()
		srv := newServer(t, newTLSFixture(t).options)
		signals, ready, done := runServer(srv)
		requireReceive(t, ready)

		signals <- syscall.SIGTERM
		require.NoError(t, requireReceive(t, done))
	})

	t.Run("does not close the ready channel when start fails", func(t *testing.T) {
		t.Parallel()
		f := newTLSFixture(t)
		f.options.TLS.Certificate = []byte("not a certificate")
		srv := newServer(t, f.options)
		_, ready, done := runServer(srv)

		require.ErrorContains(t, requireReceive(t, done), "failed loading TLS key pair")
		select {
		case <-ready:
			t.Fatal("ready channel closed although start failed")
		default:
		}
	})
}

// runServer calls srv.Run in a goroutine and returns its signal and ready
// channels and a channel that receives what Run returns.
func runServer(srv *server.Server) (chan<- os.Signal, <-chan struct{}, <-chan error) {
	signals := make(chan os.Signal, 1)
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- srv.Run(signals, ready) }()
	return signals, ready, done
}

// requireReceive returns the next value from ch, or the zero value once ch is
// closed. It fails t if neither happens within five seconds.
func requireReceive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(5 * time.Second):
		require.FailNow(t, "timed out waiting on channel")
		var zero T
		return zero
	}
}

// textHandler answers every request with 200 and text.
func textHandler(text string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(text))
	})
}

// Without TLS there is no certificate, so ReportCertExpiry leaves the gauge alone.
func TestReportCertExpiryWithoutTLS(t *testing.T) {
	t.Parallel()
	g := &vmock.Gauge{}
	newServer(t, server.Options{ListenAddress: "127.0.0.1:0"}).ReportCertExpiry(g)
	require.Zero(t, g.SetCallCount())
}
