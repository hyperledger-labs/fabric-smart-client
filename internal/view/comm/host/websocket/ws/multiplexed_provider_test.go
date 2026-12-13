/*
Copyright IBM Corp All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package ws

import (
	"bytes"
	"cmp"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	crand "crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace/noop"
	"go.uber.org/goleak"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/disabled"
)

const (
	totalMsg   = 100
	numStreams = 25
	snoozeTime = time.Second / 200
)

var (
	clientLogger = logging.MustGetLogger("client")
	serverLogger = logging.MustGetLogger("server")
)

func TestConnections(t *testing.T) { //nolint:tparallel,paralleltest
	testSetup(t)

	// let check that at the end of this test all our go routines are stopped
	t.Cleanup(func() {
		goleak.VerifyNone(t, goleak.IgnoreCurrent())
	})

	for _, insecureSkipVerify := range []bool{true, false} { //nolint:paralleltest
		mode := fmt.Sprintf("InsecureSkipVerify=%v", insecureSkipVerify)
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			p := NewMultiplexedProvider(noop.NewTracerProvider(), &disabled.Provider{}, 0)
			serverTLSConfig, clientTLSConfig, srcID := testMutualTLSConfigs(t, insecureSkipVerify)
			dst := serverPeerID(t, serverTLSConfig)

			var wg sync.WaitGroup

			// server
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				err := p.NewServerStream(w, r, func(s driver.P2PStream) {
					wg.Add(1)
					go func(srv driver.P2PStream) {
						defer wg.Done()
						serverLogger.Debugf("[server] new stream established with %v (ID=%v) sessionID=%v", srv.RemotePeerID(), srv.RemotePeerID(), srv.Hash())
						for {
							serverLogger.Debugf("[server] reading ...")
							answer, err := readMsg(srv)
							// deal with EOF
							if err != nil {
								if errors.Is(err, io.EOF) || errors.Is(err, context.Canceled) {
									return
								}
							}

							// ping
							assert.NoError(t, err)
							assert.Equal(t, []byte("ping"), answer)

							// pong
							serverLogger.Info("[server] sending pong ...")
							err = sendMsg(srv, []byte("pong"))
							assert.NoError(t, err)
						}
					}(s)
				})
				assert.NoError(t, err)
			}))
			srv.TLS = serverTLSConfig
			srv.StartTLS()
			t.Cleanup(srv.Close)

			srvEndpoint := strings.TrimPrefix(strings.TrimPrefix(srv.URL, "http://"), "https://")

			time.Sleep(snoozeTime)

			t.Run("client cannot connect", func(t *testing.T) { //nolint:paralleltest
				// we should have no clients at this point
				p.mu.RLock()
				require.Empty(t, p.clients)
				p.mu.RUnlock()

				// creating this client should fail
				infoWithInvalidHostAddress := driver.StreamInfo{
					RemotePeerID:      serverPeerID(t, serverTLSConfig),
					RemotePeerAddress: "localhost:1234", // some wrong server address
					ContextID:         "someContextID",
					SessionID:         "testSessionID",
				}

				client, err := p.NewClientStream(t.Context(), infoWithInvalidHostAddress, srcID, clientTLSConfig)
				require.Error(t, err)
				require.Nil(t, client)

				// we should have no clients
				p.mu.RLock()
				require.Empty(t, p.clients)
				p.mu.RUnlock()
			})

			t.Run("many clients connect sequentially", func(t *testing.T) { //nolint:paralleltest
				for i := range numStreams {
					testClientRun(t, p, srvEndpoint, dst, fmt.Sprintf("session-%d", i), srcID, clientTLSConfig)
				}
			})

			t.Run("many clients connect concurrently", func(t *testing.T) { //nolint:paralleltest
				errCh := make(chan error, numStreams*totalMsg*3)
				var wg sync.WaitGroup
				for i := range numStreams {
					wg.Add(1)
					go func(i int) {
						defer wg.Done()
						clientRun(p, srvEndpoint, dst, fmt.Sprintf("session-%d", i), srcID, clientTLSConfig, errCh)
					}(i)
				}
				wg.Wait()
				close(errCh)
				for err := range errCh {
					require.NoError(t, err)
				}
			})

			// we expect our client connection to still be open
			p.mu.RLock()
			require.Len(t, p.clients, 1)
			p.mu.RUnlock()

			wg.Wait()

			err := p.KillAll()
			require.NoError(t, err)

			p.mu.RLock()
			require.Empty(t, p.clients)
			p.mu.RUnlock()
		})
	}
}

func TestSendingOnClosedSubConnections(t *testing.T) { //nolint:paralleltest,tparallel
	testSetup(t)

	// let check that at the end of this test all our go routines are stopped
	t.Cleanup(func() {
		goleak.VerifyNone(t, goleak.IgnoreCurrent())
	})

	for _, insecureSkipVerify := range []bool{true, false} {
		mode := fmt.Sprintf("InsecureSkipVerify=%v", insecureSkipVerify)
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			p := NewMultiplexedProvider(noop.NewTracerProvider(), &disabled.Provider{}, 0)
			serverTLSConfig, clientTLSConfig, srcID := testMutualTLSConfigs(t, insecureSkipVerify)
			var wg sync.WaitGroup

			wait := make(chan struct{})

			// server
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				err := p.NewServerStream(w, r, func(s driver.P2PStream) {
					wg.Add(1)
					go func(srv driver.P2PStream) {
						defer wg.Done()
						serverLogger.Debugf("[server] new stream established with %v (ID=%v) sessionID=%v", srv.RemotePeerID(), srv.RemotePeerID(), srv.Hash())
						serverLogger.Debugf("[server] reading ...")

						// server receives first message
						answer, err := readMsg(srv)
						assert.NoError(t, err)
						assert.Equal(t, []byte("ping"), answer)

						// sends back a message
						err = sendMsg(srv, []byte("pong"))
						assert.NoError(t, err)

						// we wait for next orders
						<-wait

						// we send a few messages at a high rate; eventually we should receive a channel closed message
						assert.EventuallyWithT(t, func(c *assert.CollectT) {
							err = sendMsg(srv, []byte("pong again"))
							assert.ErrorIs(c, err, websocket.ErrCloseSent)
						}, 100*time.Millisecond, time.Nanosecond)
					}(s)
				})
				assert.NoError(t, err)
			}))
			srv.TLS = serverTLSConfig
			srv.StartTLS()
			t.Cleanup(srv.Close)

			srvEndpoint := strings.TrimPrefix(strings.TrimPrefix(srv.URL, "http://"), "https://")

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			info := driver.StreamInfo{
				RemotePeerID:      serverPeerID(t, serverTLSConfig),
				RemotePeerAddress: srvEndpoint,
				ContextID:         "someContextID",
				SessionID:         "someSessionID",
			}
			client, err := p.NewClientStream(ctx, info, srcID, clientTLSConfig)
			require.NoError(t, err)

			// send ping
			err = sendMsg(client, []byte("ping"))
			require.NoError(t, err)

			// expects pong
			answer, err := readMsg(client)
			require.NoError(t, err)
			require.Equal(t, []byte("pong"), answer)

			// now the client is actually done and closes the subconn
			err = client.Close()
			require.NoError(t, err)

			// now we use our superpowers to let the server send another message
			wait <- struct{}{}

			wg.Wait()

			err = p.KillAll()
			require.NoError(t, err)

			p.mu.RLock()
			require.Empty(t, p.clients)
			p.mu.RUnlock()
		})
	}
}

func TestRejectsPeerIDMismatch(t *testing.T) { //nolint:paralleltest,tparallel
	testSetup(t)
	t.Cleanup(func() {
		goleak.VerifyNone(t, goleak.IgnoreCurrent())
	})

	for _, insecureSkipVerify := range []bool{true, false} {
		mode := fmt.Sprintf("InsecureSkipVerify=%v", insecureSkipVerify)
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			p := NewMultiplexedProvider(noop.NewTracerProvider(), &disabled.Provider{}, 0)
			t.Cleanup(func() {
				_ = p.KillAll()
			})
			serverTLSConfig, clientTLSConfig, _ := testMutualTLSConfigs(t, insecureSkipVerify)

			received := make(chan struct{}, 1)
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				err := p.NewServerStream(w, r, func(_ driver.P2PStream) {
					received <- struct{}{}
				})
				assert.NoError(t, err)
			}))
			srv.TLS = serverTLSConfig
			srv.StartTLS()
			t.Cleanup(srv.Close)

			srvEndpoint := strings.TrimPrefix(strings.TrimPrefix(srv.URL, "http://"), "https://")
			info := driver.StreamInfo{
				RemotePeerID:      serverPeerID(t, serverTLSConfig),
				RemotePeerAddress: srvEndpoint,
				ContextID:         "ctx",
				SessionID:         "sess",
			}

			client, err := p.NewClientStream(t.Context(), info, driver.PeerID("invalid-peer-id"), clientTLSConfig)
			require.NoError(t, err)

			require.Eventually(t, func() bool {
				err := sendMsg(client, []byte("ping"))
				return err != nil
			}, 3*time.Second, 50*time.Millisecond)

			select {
			case <-received:
				t.Fatal("server accepted a stream with mismatched peer ID")
			default:
			}
		})
	}
}

// TestRejectsTLS12ClientHandshake asserts that the server-side TLS config's
// MinVersion: tls.VersionTLS13 (config.go) is actually enforced: a client
// that only offers TLS 1.2 must fail the handshake rather than being
// negotiated down.
func TestRejectsTLS12ClientHandshake(t *testing.T) { //nolint:paralleltest
	testSetup(t)
	t.Cleanup(func() {
		goleak.VerifyNone(t, goleak.IgnoreCurrent())
	})

	p := NewMultiplexedProvider(noop.NewTracerProvider(), &disabled.Provider{}, 0)
	t.Cleanup(func() {
		_ = p.KillAll()
	})
	serverTLSConfig, clientTLSConfig, srcID := testMutualTLSConfigs(t, false)

	received := make(chan struct{}, 1)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		err := p.NewServerStream(w, r, func(_ driver.P2PStream) {
			received <- struct{}{}
		})
		assert.NoError(t, err)
	}))
	srv.TLS = serverTLSConfig
	srv.StartTLS()
	t.Cleanup(srv.Close)

	srvEndpoint := strings.TrimPrefix(strings.TrimPrefix(srv.URL, "http://"), "https://")

	// force the client down to TLS 1.2; the server must reject the handshake
	tls12ClientConfig := clientTLSConfig.Clone()
	tls12ClientConfig.MinVersion = tls.VersionTLS12
	tls12ClientConfig.MaxVersion = tls.VersionTLS12

	info := driver.StreamInfo{
		RemotePeerID:      serverPeerID(t, serverTLSConfig),
		RemotePeerAddress: srvEndpoint,
		ContextID:         "ctx",
		SessionID:         "sess",
	}

	client, err := p.NewClientStream(t.Context(), info, srcID, tls12ClientConfig)
	require.Error(t, err)
	require.Nil(t, client)
	require.Contains(t, err.Error(), "protocol version not supported")

	select {
	case <-received:
		t.Fatal("server accepted a stream over a TLS 1.2 handshake")
	default:
	}

	p.mu.RLock()
	require.Empty(t, p.clients)
	p.mu.RUnlock()
}

func testSetup(_ *testing.T) {
	logSpec := cmp.Or(
		os.Getenv("FABRIC_LOGGING_SPEC"),
		"error",
	)

	if err := logging.Init(logging.Config{
		LogSpec: logSpec,
		Writer:  os.Stdout,
	}); err != nil {
		panic(err)
	}
}

// testClientRun creates a new client, sends ping messages, and asserts in the test goroutine.
// Use clientRun when calling from a spawned goroutine.
func testClientRun(t *testing.T, p *MultiplexedProvider, srvEndpoint string, dst driver.PeerID, sessionID string, src driver.PeerID, config *tls.Config) {
	t.Helper()
	errCh := make(chan error, totalMsg*2+2)
	clientRun(p, srvEndpoint, dst, sessionID, src, config, errCh)
	close(errCh)
	for err := range errCh {
		require.NoError(t, err)
	}

	p.mu.RLock()
	require.Len(t, p.clients, 1)
	p.mu.RUnlock()
}

// clientRun creates a new client and sends ping messages, collecting errors into errCh.
// Safe to call from goroutines: no testify assertions are made directly.
func clientRun(p *MultiplexedProvider, srvEndpoint string, dst driver.PeerID, sessionID string, src driver.PeerID, config *tls.Config, errCh chan<- error) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	info := driver.StreamInfo{
		RemotePeerID:      dst,
		RemotePeerAddress: srvEndpoint,
		ContextID:         "someContextID",
		SessionID:         sessionID,
	}
	client, err := p.NewClientStream(ctx, info, src, config)
	if err != nil {
		errCh <- err
		return
	}

	for range totalMsg {
		clientLogger.Info("[client] sending ping ...")
		if err = sendMsg(client, []byte("ping")); err != nil {
			errCh <- err
			continue
		}

		clientLogger.Info("[client] reading ...")
		answer, err := readMsg(client)
		if err != nil {
			errCh <- err
			continue
		}
		if !bytes.Equal(answer, []byte("pong")) {
			errCh <- errors.Errorf("expected pong, got %q", answer)
		}
	}

	if err = client.Close(); err != nil {
		errCh <- err
	}
}

// serverPeerID returns the peer ID of the certificate serverConfig presents, which a client
// must dial for the stream to open.
func serverPeerID(t *testing.T, serverConfig *tls.Config) driver.PeerID {
	t.Helper()
	cert, err := x509.ParseCertificate(serverConfig.Certificates[0].Certificate[0])
	require.NoError(t, err)
	id, err := peerIDFromCertificate(cert)
	require.NoError(t, err)
	return id
}

func testMutualTLSConfigs(t *testing.T, insecureSkipVerify bool) (serverConfig, clientConfig *tls.Config, clientID driver.PeerID) {
	t.Helper()

	caPriv, err := ecdsa.GenerateKey(elliptic.P256(), crand.Reader)
	require.NoError(t, err)
	serial := big.NewInt(1)
	caTemplate := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "test-ca"},
		NotBefore:             time.Now().Add(-time.Minute),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	caDER, err := x509.CreateCertificate(crand.Reader, caTemplate, caTemplate, &caPriv.PublicKey, caPriv)
	require.NoError(t, err)
	caCert, err := x509.ParseCertificate(caDER)
	require.NoError(t, err)

	newLeaf := func(sn int64, cn string, dnsNames []string, ext []x509.ExtKeyUsage) tls.Certificate {
		priv, err := ecdsa.GenerateKey(elliptic.P256(), crand.Reader)
		require.NoError(t, err)
		leafTpl := &x509.Certificate{
			SerialNumber: big.NewInt(sn),
			Subject:      pkix.Name{CommonName: cn},
			NotBefore:    time.Now().Add(-time.Minute),
			NotAfter:     time.Now().Add(time.Hour),
			KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
			ExtKeyUsage:  ext,
			DNSNames:     dnsNames,
			IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		}
		leafDER, err := x509.CreateCertificate(crand.Reader, leafTpl, caCert, &priv.PublicKey, caPriv)
		require.NoError(t, err)
		return tls.Certificate{
			Certificate: [][]byte{leafDER, caDER},
			PrivateKey:  priv,
		}
	}

	serverCert := newLeaf(2, "server", []string{"localhost"}, []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth})
	clientCert := newLeaf(3, "client", nil, []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth})

	clientX509Cert, err := x509.ParseCertificate(clientCert.Certificate[0])
	require.NoError(t, err)
	srcID, err := peerIDFromCertificate(clientX509Cert)
	require.NoError(t, err)

	caCertPool := x509.NewCertPool()
	caCertPool.AddCert(caCert)

	serverTLSConfig := &tls.Config{
		MinVersion:   tls.VersionTLS13,
		MaxVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{serverCert},
		ClientAuth:   tls.RequireAndVerifyClientCert,
		ClientCAs:    caCertPool,
	}
	clientTLSConfig := &tls.Config{
		MinVersion:   tls.VersionTLS13,
		MaxVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{clientCert},
		RootCAs:      caCertPool,
	}
	if insecureSkipVerify {
		clientTLSConfig.InsecureSkipVerify = true
		clientTLSConfig.VerifyPeerCertificate = func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			certs := make([]*x509.Certificate, len(rawCerts))
			for i, raw := range rawCerts {
				cert, err := x509.ParseCertificate(raw)
				if err != nil {
					return err
				}
				certs[i] = cert
			}
			intermediates := x509.NewCertPool()
			for _, cert := range certs[1:] {
				intermediates.AddCert(cert)
			}
			_, err := certs[0].Verify(x509.VerifyOptions{
				Roots:         caCertPool,
				Intermediates: intermediates,
				KeyUsages:     []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
			})
			return err
		}
	} else {
		clientTLSConfig.ServerName = "localhost"
	}

	return serverTLSConfig, clientTLSConfig, srcID
}

func sendMsg(stream driver.P2PStream, msg []byte) error {
	// write length frame
	lenBuf := make([]byte, binary.MaxVarintLen64)
	n := binary.PutUvarint(lenBuf, uint64(len(msg)))
	_, err := stream.Write(lenBuf[:n])
	if err != nil {
		return err
	}

	// write message
	_, err = stream.Write(msg)
	if err != nil {
		return err
	}

	return nil
}

func readMsg(stream driver.P2PStream) ([]byte, error) {
	// read length frame
	lenBuf := make([]byte, 0, binary.MaxVarintLen64)
	for range binary.MaxVarintLen64 {
		b := make([]byte, 1)
		if _, err := stream.Read(b); err != nil {
			return nil, err
		}
		lenBuf = append(lenBuf, b[0])
		if _, consumed := binary.Uvarint(lenBuf); consumed > 0 {
			break
		}
	}

	// read message
	n, _ := binary.Uvarint(lenBuf)
	msgBuf := make([]byte, n)
	_, err := stream.Read(msgBuf)
	if err != nil {
		return nil, err
	}

	return msgBuf, nil
}
