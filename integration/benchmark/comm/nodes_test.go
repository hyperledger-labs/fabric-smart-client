/*
Copyright IBM Corp All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package comm

import (
	"crypto/ecdsa"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/hyperledger-labs/fabric-smart-client/internal/tlsgen"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/comm/host/websocket"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/comm/host/websocket/routing"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/comm/host/websocket/ws"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	commdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/host/libp2p"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/disabled"
)

// transport builds hosts of one P2P transport, as commtest.Bench takes them.
type transport struct {
	name     string
	newHosts func(tb testing.TB, n int) ([]commdriver.P2PHost, []commdriver.PeerIPAddress)
}

var transports = []transport{
	{name: "websocket", newHosts: websocketHosts},
	{name: "libp2p", newHosts: libP2PHosts},
}

// nodeKeys are the PEM files of a node's ECDSA P-256 key and its CA-issued certificate.
type nodeKeys struct {
	keyPath, certPath string
	pub               *ecdsa.PublicKey
}

// generateKeys writes a CA and n node key pairs, issued by that CA, into a temporary directory.
// libp2p uses only the keys; websocket uses the keys, the certificates and the CA for mutual TLS.
func generateKeys(tb testing.TB, n int) (caPath string, nodes []nodeKeys) {
	tb.Helper()
	dir := tb.TempDir()

	ca, err := tlsgen.NewCA()
	require.NoError(tb, err)
	caPath = filepath.Join(dir, "ca.pem")
	require.NoError(tb, os.WriteFile(caPath, ca.CertBytes(), 0o600))

	for i := range n {
		kp, err := ca.NewServerCertKeyPair("127.0.0.1")
		require.NoError(tb, err)
		k := nodeKeys{
			keyPath:  filepath.Join(dir, fmt.Sprintf("node%d-key.pem", i)),
			certPath: filepath.Join(dir, fmt.Sprintf("node%d-cert.pem", i)),
			pub:      kp.Public().(*ecdsa.PublicKey),
		}
		require.NoError(tb, os.WriteFile(k.keyPath, kp.Key, 0o600))
		require.NoError(tb, os.WriteFile(k.certPath, kp.Cert, 0o600))
		nodes = append(nodes, k)
	}
	return caPath, nodes
}

// freePorts returns n distinct TCP ports on 127.0.0.1 that were free when the call returned.
func freePorts(tb testing.TB, n int) []int {
	tb.Helper()
	ports := make([]int, n)
	listeners := make([]net.Listener, n)
	for i := range n {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		require.NoError(tb, err)
		listeners[i] = l
		ports[i] = l.Addr().(*net.TCPAddr).Port
	}
	for _, l := range listeners {
		require.NoError(tb, l.Close())
	}
	return ports
}

// websocketHosts builds n websocket hosts that authenticate each other with mutual TLS and find
// each other through a static ID router listing all of them.
func websocketHosts(tb testing.TB, n int) ([]commdriver.P2PHost, []commdriver.PeerIPAddress) {
	tb.Helper()
	caPath, keys := generateKeys(tb, n)
	ports := freePorts(tb, n)

	ids := make([]commdriver.PeerID, n)
	addresses := make([]commdriver.PeerIPAddress, n)
	router := routing.StaticIDRouter{}
	for i, k := range keys {
		id, err := websocket.PKIDSynthesizer{}.PublicKeyID(k.pub)
		require.NoError(tb, err)
		ids[i] = string(id)
		addresses[i] = fmt.Sprintf("127.0.0.1:%d", ports[i])
		router[ids[i]] = []commdriver.PeerIPAddress{addresses[i]}
	}

	hosts := make([]commdriver.P2PHost, n)
	for i, k := range keys {
		cfg, err := websocket.NewConfigFromProperties(addresses[i], k.keyPath, k.certPath, []string{caPath}, []string{caPath}, true, 100, nil)
		require.NoError(tb, err)
		discovery := routing.NewServiceDiscovery(&router, routing.RoundRobin())
		h, err := websocket.NewHost(ids[i], discovery, ws.NewMultiplexedProvider(noop.NewTracerProvider(), &disabled.Provider{}, 0), cfg, noExtraCAs{})
		require.NoError(tb, err)
		hosts[i] = h
	}
	return hosts, addresses
}

type noExtraCAs struct{}

func (noExtraCAs) ExtraCAs() [][]byte { return nil }

// libP2PHosts builds n libp2p hosts. Sessions are opened by address.
func libP2PHosts(tb testing.TB, n int) ([]commdriver.P2PHost, []commdriver.PeerIPAddress) {
	tb.Helper()
	_, keys := generateKeys(tb, n)
	ports := freePorts(tb, n)

	hosts := make([]commdriver.P2PHost, n)
	addresses := make([]commdriver.PeerIPAddress, n)
	for i, k := range keys {
		cfg := libp2pConfig{keyPath: k.keyPath, listen: fmt.Sprintf("/ip4/127.0.0.1/tcp/%d", ports[i])}
		h, err := libp2p.NewHostFactory(cfg, &disabled.Provider{}).NewHost(tb.Context())
		require.NoError(tb, err)
		hosts[i], addresses[i] = h, cfg.listen
	}
	return hosts, addresses
}

// libp2pConfig is the configuration of a libp2p host listening at listen with the key at
// keyPath; it sets no other key, so the host takes the connection manager defaults.
type libp2pConfig struct {
	driver.ConfigService
	keyPath, listen string
}

func (c libp2pConfig) GetString(key string) string {
	if key == "fsc.p2p.listenAddress" {
		return c.listen
	}
	return ""
}

func (c libp2pConfig) GetPath(string) string { return c.keyPath }
func (libp2pConfig) IsSet(string) bool       { return false }
