/*
Copyright IBM Corp All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package ws

import (
	"crypto/ecdsa"
	"crypto/mldsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"net/http"

	"github.com/gorilla/websocket"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/driver"
)

// expectedPeerIDFromRequest extracts the PeerID from the verified TLS certificate in the request.
// This is used as the cryptographic source of truth for identity binding.
// It relies on the fact that the underlying transport (mTLS) has already
// verified that the client possesses the private key corresponding to this public key.
func expectedPeerIDFromRequest(request *http.Request) (driver.PeerID, error) {
	if request == nil {
		return "", errors.New("missing TLS connection state")
	}
	return peerIDFromConnectionState(request.TLS)
}

// verifyServerPeerID checks that the server certificate verified during conn's TLS handshake
// belongs to expected, the peer ID the client dialed. It is the client-side counterpart of
// expectedPeerIDFromRequest: without it, any certificate that chains to a trusted CA would be
// accepted as the dialed peer. conn must be a TLS connection.
//
// [verifyServer] makes the same check during the handshake. The providers repeat it after the
// dial because the multiplexed provider reuses a cached connection for later streams without a
// new handshake, so a handshake-time check alone would not cover them. The binding holds only
// together with the cache key, which includes the verified peer ID.
func verifyServerPeerID(conn *websocket.Conn, expected driver.PeerID) error {
	tlsConn, ok := conn.NetConn().(*tls.Conn)
	if !ok {
		return errors.New("missing TLS connection state")
	}
	cs := tlsConn.ConnectionState()
	return checkPeerID(&cs, expected)
}

func checkPeerID(cs *tls.ConnectionState, expected driver.PeerID) error {
	actual, err := peerIDFromConnectionState(cs)
	if err != nil {
		return err
	}
	if actual != expected {
		return errors.Errorf("peer identity binding failed: dialed [%s], tls [%s]", expected, actual)
	}
	return nil
}

// verifyServer returns a copy of config that authenticates the server as expected during the
// TLS handshake: it verifies the certificate chain against config.RootCAs, at config.Time when
// set, and requires the certificate's public key to belong to expected, the peer ID being dialed. A
// server that fails either check is refused before the client sends the websocket upgrade
// request.
//
// It matches no host name: the peer ID pins the server's key, which a host name cannot add to,
// and identity certificates often name no host. ServerName is still sent as SNI. crypto/tls has
// no way to skip only the host name check, so the copy sets InsecureSkipVerify and does the
// chain verification itself in VerifyConnection. Call it once RootCAs is final: the copy
// verifies against the pool config holds at this call.
func verifyServer(config *tls.Config, expected driver.PeerID) *tls.Config {
	if config == nil {
		return nil
	}
	c := config.Clone()
	roots := c.RootCAs
	c.InsecureSkipVerify = true //nolint:gosec // VerifyConnection below checks the chain and the peer
	c.VerifyConnection = func(cs tls.ConnectionState) error {
		if len(cs.PeerCertificates) == 0 {
			return errors.New("server presented no certificate")
		}
		intermediates := x509.NewCertPool()
		for _, cert := range cs.PeerCertificates[1:] {
			intermediates.AddCert(cert)
		}
		opts := x509.VerifyOptions{
			Roots:         roots,
			Intermediates: intermediates,
			KeyUsages:     []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		}
		if c.Time != nil {
			opts.CurrentTime = c.Time()
		}
		if _, err := cs.PeerCertificates[0].Verify(opts); err != nil {
			return errors.Wrap(err, "failed to verify server certificate")
		}
		return checkPeerID(&cs, expected)
	}
	return c
}

func peerIDFromConnectionState(cs *tls.ConnectionState) (driver.PeerID, error) {
	if cs == nil {
		return "", errors.New("missing TLS connection state")
	}
	if len(cs.PeerCertificates) == 0 {
		return "", errors.New("missing verified TLS peer certificate")
	}
	return peerIDFromCertificate(cs.PeerCertificates[0])
}

// peerIDFromCertificate derives the PeerID cert's owner announces, for an
// *ecdsa.PublicKey or a *mldsa.PublicKey. Any other key type is rejected.
func peerIDFromCertificate(cert *x509.Certificate) (driver.PeerID, error) {
	if cert == nil {
		return "", errors.New("nil certificate")
	}

	switch cert.PublicKey.(type) {
	case *ecdsa.PublicKey, *mldsa.PublicKey:
	default:
		return "", errors.Errorf("unsupported public key type [%T], expected *ecdsa.PublicKey or *mldsa.PublicKey", cert.PublicKey)
	}

	marshaledPubKey, err := x509.MarshalPKIXPublicKey(cert.PublicKey)
	if err != nil {
		return "", errors.Wrap(err, "failed to marshal public key")
	}
	h := sha256.Sum256(marshaledPubKey)
	return base64.StdEncoding.EncodeToString(h[:]), nil
}
