/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package websocket_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/comm"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/comm/host/websocket"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/comm/host/websocket/routing"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/comm/host/websocket/ws"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	host "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/disabled"
)

func TestMain(m *testing.M) {
	spec := os.Getenv("FABRIC_LOGGING_SPEC")
	if len(spec) == 0 {
		spec = os.Getenv("FSC_LOGSPEC")
	}
	if len(spec) == 0 {
		spec = "error"
	}
	if err := logging.Init(logging.Config{
		LogSpec: spec,
	}); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}

func TestP2PLayerTestRound(t *testing.T) {
	t.Parallel()
	initiator, node := setupTwoNodes(t)

	comm.P2PLayerTestRound(t, initiator, node)
}

func TestSessionsTestRound(t *testing.T) {
	t.Parallel()
	initiator, node := setupTwoNodes(t)
	<-time.After(1 * time.Second)
	comm.SessionsTestRound(t, initiator, node)
}

func TestSessionsForMPCTestRound(t *testing.T) {
	t.Parallel()
	initiator, node := setupTwoNodes(t)
	<-time.After(1 * time.Second)
	comm.SessionsForMPCTestRound(t, initiator, node)
}

func TestSessionsMultipleMessagesTestRound(t *testing.T) {
	t.Parallel()
	initiator, node := setupTwoNodes(t)
	<-time.After(1 * time.Second)
	comm.SessionsMultipleMessagesTestRound(t, initiator, node)
}

func TestMTLSCallerIdentityBinding(t *testing.T) {
	t.Parallel()
	initiator, node := setupTwoNodes(t)
	ctx := t.Context()
	initiator.Start(ctx)
	node.Start(ctx)
	defer func() { _ = initiator.Stop(context.Background()) }()
	defer func() { _ = node.Stop(context.Background()) }()

	session, err := initiator.NewSession("caller-view", "ctx", node.Address, []byte(node.ID))
	require.NoError(t, err)
	require.NotNil(t, session)

	require.NoError(t, session.Send(ctx, []byte("ping")))

	masterSession, err := node.MasterSession()
	require.NoError(t, err)

	msg := <-masterSession.Receive()
	require.NotNil(t, msg)
	require.Equal(t, []byte("ping"), msg.Payload)

	responder, err := node.NewResponderSession(msg.SessionID, msg.ContextID, msg.FromEndpoint, msg.FromPKID, view.Identity(msg.FromPKID), nil)
	require.NoError(t, err)
	require.True(t, responder.Info().Caller.Equal(view.Identity(msg.FromPKID)))

	maliciousCaller := view.Identity([]byte("malicious-caller"))
	_, err = node.NewResponderSession(msg.SessionID, msg.ContextID, msg.FromEndpoint, msg.FromPKID, maliciousCaller, nil)
	require.Error(t, err)
	require.True(t, responder.Info().Caller.Equal(view.Identity(msg.FromPKID)))

	require.NoError(t, responder.Send(ctx, []byte("pong")))
	reply := <-session.Receive()
	require.NotNil(t, reply)
	require.Equal(t, []byte("pong"), reply.Payload)
}

func setupTwoNodes(t *testing.T) (node1, node2 *comm.HostNode) {
	t.Helper()
	tlsFiles := generateTLSFiles(t)

	addresses := freeTCPAddresses(t, 2)
	aliceAddress := addresses[0]
	otherAddress := addresses[1]
	aliceCertPath := tlsFiles.aliceCert
	otherCertPath := tlsFiles.otherCert
	aliceID := mustPeerIDFromCert(t, aliceCertPath)
	otherID := mustPeerIDFromCert(t, otherCertPath)

	aliceConfig, err := websocket.NewConfigFromProperties(
		aliceAddress,
		tlsFiles.aliceKey,
		tlsFiles.aliceCert,
		[]string{tlsFiles.caCert},
		[]string{tlsFiles.caCert},
		true,
		100, nil,
	)
	require.NoError(t, err)
	aliceHost, err := newStaticRouteHostProvider(&routing.StaticIDRouter{
		aliceID: []host.PeerIPAddress{aliceAddress},
		otherID: []host.PeerIPAddress{otherAddress},
	}, aliceConfig).GetNewHost(t.Context())
	require.NoError(t, err)
	aliceNode, err := comm.NewNode(t.Context(), aliceHost, &disabled.Provider{})
	require.NoError(t, err)

	otherConfig, err := websocket.NewConfigFromProperties(
		otherAddress,
		tlsFiles.otherKey,
		tlsFiles.otherCert,
		[]string{tlsFiles.caCert},
		[]string{tlsFiles.caCert},
		true,
		100, nil,
	)
	require.NoError(t, err)
	other, err := newStaticRouteHostProvider(&routing.StaticIDRouter{
		aliceID: []host.PeerIPAddress{aliceAddress},
		otherID: []host.PeerIPAddress{otherAddress},
	}, otherConfig).GetNewHost(t.Context())
	require.NoError(t, err)
	otherNode, err := comm.NewNode(t.Context(), other, &disabled.Provider{})
	require.NoError(t, err)

	<-time.After(1 * time.Second)

	return &comm.HostNode{P2PNode: aliceNode, ID: aliceID, Address: aliceAddress},
		&comm.HostNode{P2PNode: otherNode, ID: otherID, Address: otherAddress}
}

func TestSessionsTwoNodesTestRound(t *testing.T) {
	t.Parallel()
	initiator, node1, node2 := setupThreeNodes(t)
	comm.SessionsNodesTestRound(t, initiator, []*comm.HostNode{node1, node2}, 50)
}

func setupThreeNodes(t *testing.T) (alice, node1, node2 *comm.HostNode) {
	t.Helper()
	// Create TLS certificates for three nodes: alice, node1, node2
	dir := t.TempDir()

	// Create CA
	caPriv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	caTemplate := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "rest-test-ca"},
		NotBefore:             time.Now().Add(-time.Minute),
		NotAfter:              time.Now().Add(2 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caPriv.PublicKey, caPriv)
	require.NoError(t, err)

	caCertPath := filepath.Join(dir, "ca.pem")

	writePEM(t, caCertPath, "CERTIFICATE", caDER)

	makeNode := func(serial int64, cn, certName, keyName string) (string, string) {
		priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		require.NoError(t, err)

		certTemplate := &x509.Certificate{
			SerialNumber: big.NewInt(serial),
			Subject:      pkix.Name{CommonName: cn},
			NotBefore:    time.Now().Add(-time.Minute),
			NotAfter:     time.Now().Add(2 * time.Hour),
			KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
			ExtKeyUsage: []x509.ExtKeyUsage{
				x509.ExtKeyUsageServerAuth,
				x509.ExtKeyUsageClientAuth,
			},
			DNSNames:    []string{"localhost"},
			IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
		}
		certDER, err := x509.CreateCertificate(rand.Reader, certTemplate, caTemplate, &priv.PublicKey, caPriv)
		require.NoError(t, err)

		certPath := filepath.Join(dir, certName)
		writePEM(t, certPath, "CERTIFICATE", certDER)

		keyRaw, err := x509.MarshalPKCS8PrivateKey(priv)
		require.NoError(t, err)
		keyPath := filepath.Join(dir, keyName)
		writePEM(t, keyPath, "PRIVATE KEY", keyRaw)
		return certPath, keyPath
	}

	aliceCert, aliceKey := makeNode(2, "alice", "alice-cert.pem", "alice-key.pem")
	node1Cert, node1Key := makeNode(3, "node1", "node1-cert.pem", "node1-key.pem")
	node2Cert, node2Key := makeNode(4, "node2", "node2-cert.pem", "node2-key.pem")

	aliceID := mustPeerIDFromCert(t, aliceCert)
	node1ID := mustPeerIDFromCert(t, node1Cert)
	node2ID := mustPeerIDFromCert(t, node2Cert)

	addresses := freeTCPAddresses(t, 3)
	aliceAddress := addresses[0]
	node1Address := addresses[1]
	node2Address := addresses[2]

	aliceConfig, err := websocket.NewConfigFromProperties(
		aliceAddress,
		aliceKey,
		aliceCert,
		[]string{caCertPath},
		[]string{caCertPath},
		true,
		100, nil,
	)
	require.NoError(t, err)
	aliceHost, err := newStaticRouteHostProvider(&routing.StaticIDRouter{
		aliceID: []host.PeerIPAddress{aliceAddress},
		node1ID: []host.PeerIPAddress{node1Address},
		node2ID: []host.PeerIPAddress{node2Address},
	}, aliceConfig).GetNewHost(t.Context())
	require.NoError(t, err)
	aliceNode, err := comm.NewNode(t.Context(), aliceHost, &disabled.Provider{})
	require.NoError(t, err)

	node1Config, err := websocket.NewConfigFromProperties(
		node1Address,
		node1Key,
		node1Cert,
		[]string{caCertPath},
		[]string{caCertPath},
		true,
		100, nil,
	)
	require.NoError(t, err)
	node1Host, err := newStaticRouteHostProvider(&routing.StaticIDRouter{
		aliceID: []host.PeerIPAddress{aliceAddress},
		node1ID: []host.PeerIPAddress{node1Address},
		node2ID: []host.PeerIPAddress{node2Address},
	}, node1Config).GetNewHost(t.Context())
	require.NoError(t, err)
	node1Node, err := comm.NewNode(t.Context(), node1Host, &disabled.Provider{})
	require.NoError(t, err)

	node2Config, err := websocket.NewConfigFromProperties(
		node2Address,
		node2Key,
		node2Cert,
		[]string{caCertPath},
		[]string{caCertPath},
		true,
		100, nil,
	)
	require.NoError(t, err)
	node2Host, err := newStaticRouteHostProvider(&routing.StaticIDRouter{
		aliceID: []host.PeerIPAddress{aliceAddress},
		node1ID: []host.PeerIPAddress{node1Address},
		node2ID: []host.PeerIPAddress{node2Address},
	}, node2Config).GetNewHost(t.Context())
	require.NoError(t, err)
	node2Node, err := comm.NewNode(t.Context(), node2Host, &disabled.Provider{})
	require.NoError(t, err)

	<-time.After(1 * time.Second)

	return &comm.HostNode{P2PNode: aliceNode, ID: aliceID, Address: aliceAddress},
		&comm.HostNode{P2PNode: node1Node, ID: node1ID, Address: node1Address},
		&comm.HostNode{P2PNode: node2Node, ID: node2ID, Address: node2Address}
}

func freeTCPAddresses(t *testing.T, n int) []string {
	t.Helper()
	var listeners []net.Listener
	for range n {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		require.NoError(t, err)
		listeners = append(listeners, l)
	}
	var addresses []string
	for _, l := range listeners {
		addresses = append(addresses, l.Addr().String())
		_ = l.Close()
	}
	return addresses
}

func mustPeerIDFromCert(t *testing.T, certPath string) string {
	t.Helper()
	raw, err := os.ReadFile(certPath)
	require.NoError(t, err)
	block, _ := pem.Decode(raw)
	require.NotNil(t, block)
	cert, err := x509.ParseCertificate(block.Bytes)
	require.NoError(t, err)
	marshaledPK, err := x509.MarshalPKIXPublicKey(cert.PublicKey)
	require.NoError(t, err)
	h := sha256.Sum256(marshaledPK)
	return base64.StdEncoding.EncodeToString(h[:])
}

type staticRoutHostProvider struct {
	routes *routing.StaticIDRouter
	config websocket.Config
}

type generatedTLSFiles struct {
	caCert    string
	aliceCert string
	aliceKey  string
	otherCert string
	otherKey  string
}

func generateTLSFiles(t *testing.T) generatedTLSFiles {
	t.Helper()
	dir := t.TempDir()

	caPriv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	caTemplate := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "rest-test-ca"},
		NotBefore:             time.Now().Add(-time.Minute),
		NotAfter:              time.Now().Add(2 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caPriv.PublicKey, caPriv)
	require.NoError(t, err)

	writePEM := func(path, typ string, raw []byte) {
		f, err := os.Create(path)
		require.NoError(t, err)
		defer func() { require.NoError(t, f.Close()) }()
		require.NoError(t, pem.Encode(f, &pem.Block{Type: typ, Bytes: raw}))
	}

	caCertPath := filepath.Join(dir, "ca.pem")
	writePEM(caCertPath, "CERTIFICATE", caDER)

	makeNode := func(serial int64, cn, certName, keyName string) (string, string) {
		priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		require.NoError(t, err)

		certTemplate := &x509.Certificate{
			SerialNumber: big.NewInt(serial),
			Subject:      pkix.Name{CommonName: cn},
			NotBefore:    time.Now().Add(-time.Minute),
			NotAfter:     time.Now().Add(2 * time.Hour),
			KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
			ExtKeyUsage: []x509.ExtKeyUsage{
				x509.ExtKeyUsageServerAuth,
				x509.ExtKeyUsageClientAuth,
			},
			DNSNames:    []string{"localhost"},
			IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
		}
		certDER, err := x509.CreateCertificate(rand.Reader, certTemplate, caTemplate, &priv.PublicKey, caPriv)
		require.NoError(t, err)

		certPath := filepath.Join(dir, certName)
		writePEM(certPath, "CERTIFICATE", certDER)

		keyRaw, err := x509.MarshalPKCS8PrivateKey(priv)
		require.NoError(t, err)
		keyPath := filepath.Join(dir, keyName)
		writePEM(keyPath, "PRIVATE KEY", keyRaw)
		return certPath, keyPath
	}

	aliceCert, aliceKey := makeNode(2, "alice", "alice-cert.pem", "alice-key.pem")
	otherCert, otherKey := makeNode(3, "other", "other-cert.pem", "other-key.pem")

	return generatedTLSFiles{
		caCert:    caCertPath,
		aliceCert: aliceCert,
		aliceKey:  aliceKey,
		otherCert: otherCert,
		otherKey:  otherKey,
	}
}

// Identity certificates without SANs still carry sessions. The client pins the server to the
// peer ID it dialed, so the host name in the dialed address is not what authenticates the
// server, and a certificate that names no host must not fail the handshake with "x509:
// certificate is not valid for any names".
func TestSessionWithIdentityCertificatesWithoutSANs(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	tlsFiles := generateThreeNodesTLSFiles(t, false)
	aliceNode, bobNode := setupTwoNodesFromTLS(t, tlsFiles.alice, tlsFiles.bob, tlsFiles.caCert)
	aliceNode.Start(ctx)
	bobNode.Start(ctx)
	defer func() { _ = aliceNode.Stop(context.Background()) }()
	defer func() { _ = bobNode.Stop(context.Background()) }()

	session, err := aliceNode.NewSession("alice-view", "ctx", bobNode.Address, []byte(bobNode.ID))
	require.NoError(t, err)
	require.NoError(t, session.Send(ctx, []byte("ping")))

	masterSession, err := bobNode.MasterSession()
	require.NoError(t, err)
	select {
	case msg := <-masterSession.Receive():
		require.Equal(t, []byte("ping"), msg.Payload)
	case <-time.After(10 * time.Second):
		t.Fatal("bob received nothing")
	}
}

func TestSessionInfoSecurityGuarantees(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	// Simpler: Alice, Bob and Charlie all share the same CA.
	allTLSFiles := generateThreeNodesTLSFiles(t, true)
	aliceNode, bobNode := setupTwoNodesFromTLS(t, allTLSFiles.alice, allTLSFiles.bob, allTLSFiles.caCert)
	aliceNode.Start(ctx)
	bobNode.Start(ctx)
	defer func() { _ = aliceNode.Stop(context.Background()) }()
	defer func() { _ = bobNode.Stop(context.Background()) }()

	// Alice initiates a session to Bob
	session, err := aliceNode.NewSession("alice-view", "ctx-1", bobNode.Address, []byte(bobNode.ID))
	require.NoError(t, err)
	require.NoError(t, session.Send(ctx, []byte("hello bob")))

	masterSession, err := bobNode.MasterSession()
	require.NoError(t, err)

	msg := <-masterSession.Receive()
	require.NotNil(t, msg)

	responder, err := bobNode.NewResponderSession(msg.SessionID, msg.ContextID, msg.FromEndpoint, msg.FromPKID, view.Identity(msg.FromPKID), nil)
	require.NoError(t, err)

	info := responder.Info()
	// Claim 1: Caller is the authenticated identity of the remote peer (Alice)
	require.Equal(t, view.Identity(aliceNode.ID), info.Caller, "Caller identity mismatch")
	// Claim 2: RemotePKID is cryptographically verified and bound to transport identity
	require.Equal(t, []byte(aliceNode.ID), info.RemotePKID, "RemotePKID mismatch")

	charlieID := mustPeerIDFromCert(t, allTLSFiles.charlie.cert)
	charlieAddresses := freeTCPAddresses(t, 2)
	charlieConfig, err := websocket.NewConfigFromProperties(
		charlieAddresses[1],
		allTLSFiles.charlie.key,
		allTLSFiles.charlie.cert,
		[]string{allTLSFiles.caCert},
		[]string{allTLSFiles.caCert},
		true,
		100, nil,
	)
	require.NoError(t, err)
	charlieHost, err := newStaticRouteHostProvider(&routing.StaticIDRouter{
		charlieID:  []host.PeerIPAddress{charlieAddresses[0]},
		bobNode.ID: []host.PeerIPAddress{bobNode.Address},
	}, charlieConfig).GetNewHost(t.Context())
	require.NoError(t, err)

	charlieP2PNode, err := comm.NewNode(t.Context(), charlieHost, &disabled.Provider{})
	require.NoError(t, err)
	charlieP2PNode.Start(ctx)
	defer func() { _ = charlieP2PNode.Stop(context.Background()) }()

	// Charlie tries to hijack
	charlieSession, err := charlieP2PNode.NewResponderSession(msg.SessionID, msg.ContextID, bobNode.Address, []byte(bobNode.ID), nil, nil)
	require.NoError(t, err)
	// Charlie's Send might fail because Bob rejects the connection at the transport level (Identity Binding)
	_ = charlieSession.Send(ctx, []byte("i am alice"))

	// Bob should NOT receive Charlie's message in Alice's session
	select {
	case hijackedMsg := <-responder.Receive():
		t.Fatalf("Session hijacked! Received message from Charlie in Alice's session: %s", string(hijackedMsg.Payload))
	case <-time.After(1 * time.Second):
		// Success
	}
}

type nodeTLSFiles struct {
	cert string
	key  string
}

type threeNodesTLSFiles struct {
	caCert  string
	alice   nodeTLSFiles
	bob     nodeTLSFiles
	charlie nodeTLSFiles
}

// generateThreeNodesTLSFiles issues three node certificates from one CA. withSANs adds
// localhost and 127.0.0.1 as SANs; without them the certificates carry only a common name, as
// Fabric MSP identity certificates often do.
func generateThreeNodesTLSFiles(t *testing.T, withSANs bool) threeNodesTLSFiles {
	t.Helper()
	dir := t.TempDir()
	caPriv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	caTemplate := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "rest-test-ca"},
		NotBefore:             time.Now().Add(-time.Minute),
		NotAfter:              time.Now().Add(2 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caPriv.PublicKey, caPriv)
	require.NoError(t, err)
	caCertPath := filepath.Join(dir, "ca.pem")
	writePEM(t, caCertPath, "CERTIFICATE", caDER)

	makeNode := func(cn string) nodeTLSFiles {
		priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		require.NoError(t, err)

		certTemplate := &x509.Certificate{
			SerialNumber: big.NewInt(2),
			Subject:      pkix.Name{CommonName: cn},
			NotBefore:    time.Now().Add(-time.Minute),
			NotAfter:     time.Now().Add(2 * time.Hour),
			KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
			ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		}
		if withSANs {
			certTemplate.DNSNames = []string{"localhost"}
			certTemplate.IPAddresses = []net.IP{net.ParseIP("127.0.0.1")}
		}
		certDER, err := x509.CreateCertificate(rand.Reader, certTemplate, caTemplate, &priv.PublicKey, caPriv)
		require.NoError(t, err)
		cPath := filepath.Join(dir, cn+".pem")
		writePEM(t, cPath, "CERTIFICATE", certDER)
		kRaw, err := x509.MarshalPKCS8PrivateKey(priv)
		require.NoError(t, err)
		kPath := filepath.Join(dir, cn+".key")
		writePEM(t, kPath, "PRIVATE KEY", kRaw)
		return nodeTLSFiles{cert: cPath, key: kPath}
	}

	return threeNodesTLSFiles{
		caCert:  caCertPath,
		alice:   makeNode("alice"),
		bob:     makeNode("bob"),
		charlie: makeNode("charlie"),
	}
}

func setupTwoNodesFromTLS(t *testing.T, alice, bob nodeTLSFiles, caCert string) (aliceNode, bobNode *comm.HostNode) {
	t.Helper()
	addrs := freeTCPAddresses(t, 2)
	aliceAddr := addrs[0]
	bobAddr := addrs[1]
	aliceID := mustPeerIDFromCert(t, alice.cert)
	bobID := mustPeerIDFromCert(t, bob.cert)
	routes := &routing.StaticIDRouter{
		aliceID: []host.PeerIPAddress{aliceAddr},
		bobID:   []host.PeerIPAddress{bobAddr},
	}
	aliceConfig, err := websocket.NewConfigFromProperties(aliceAddr, alice.key, alice.cert, []string{caCert}, []string{caCert}, true, 100, nil)
	require.NoError(t, err)
	aliceH, err := newStaticRouteHostProvider(routes, aliceConfig).GetNewHost(t.Context())
	require.NoError(t, err)
	aliceP2P, err := comm.NewNode(t.Context(), aliceH, &disabled.Provider{})
	require.NoError(t, err)
	bobConfig, err := websocket.NewConfigFromProperties(bobAddr, bob.key, bob.cert, []string{caCert}, []string{caCert}, true, 100, nil)
	require.NoError(t, err)
	bobH, err := newStaticRouteHostProvider(routes, bobConfig).GetNewHost(t.Context())
	require.NoError(t, err)
	bobP2P, err := comm.NewNode(t.Context(), bobH, &disabled.Provider{})
	require.NoError(t, err)
	return &comm.HostNode{P2PNode: aliceP2P, ID: aliceID, Address: aliceAddr},
		&comm.HostNode{P2PNode: bobP2P, ID: bobID, Address: bobAddr}
}

func writePEM(t *testing.T, path, typ string, raw []byte) {
	t.Helper()
	f, err := os.Create(path)
	require.NoError(t, err)
	defer func() { _ = f.Close() }()
	require.NoError(t, pem.Encode(f, &pem.Block{Type: typ, Bytes: raw}))
}

func newStaticRouteHostProvider(routes *routing.StaticIDRouter, config websocket.Config) *staticRoutHostProvider {
	return &staticRoutHostProvider{routes: routes, config: config}
}

func (*staticRoutHostProvider) ExtraCAs() [][]byte {
	return nil
}

func (p *staticRoutHostProvider) GetNewHost(context.Context) (host.P2PHost, error) {
	nodeID, _ := p.routes.ReverseLookup(p.config.ListenAddress())
	discovery := routing.NewServiceDiscovery(p.routes, routing.RoundRobin())
	return websocket.NewHost(nodeID, discovery, ws.NewMultiplexedProvider(noop.NewTracerProvider(), &disabled.Provider{}, 0), p.config, p)
}
