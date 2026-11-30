/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package tickets_test

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"time"

	"github.com/hyperledger-labs/fabric-smart-client/integration"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
)

// In this example's network every FSC node's TLS certificate comes from one
// CA. Each organization's existing system gets a client certificate of its
// own from that CA, so no system holds a node's TLS key. The file names are
// relative to each node's configuration directory, where tickets.api.clients
// points.
const (
	clientCertFile = "tickets-client.crt"
	clientKeyFile  = "tickets-client.key"
)

// issueClientCerts writes a client certificate and key for every FSC node's
// organization system into the node's configuration directory.
func issueClientCerts(ii *integration.Infrastructure) error {
	for _, r := range ii.FscPlatform.Peers {
		tlsDir := ii.FscPlatform.NodeLocalTLSDir(r.Peer)
		caCert, caKey, err := loadTLSCA(filepath.Join(tlsDir, "..", "..", "..", "tlsca"))
		if err != nil {
			return err
		}
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return errors.Wrap(err, "failed generating a client key")
		}
		serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
		if err != nil {
			return errors.Wrap(err, "failed generating a serial number")
		}
		tmpl := &x509.Certificate{
			SerialNumber: serial,
			Subject:      pkix.Name{CommonName: r.Name + "-system"},
			NotBefore:    time.Now().Add(-time.Minute),
			NotAfter:     time.Now().Add(24 * time.Hour),
			KeyUsage:     x509.KeyUsageDigitalSignature,
			ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, caCert, &key.PublicKey, caKey)
		if err != nil {
			return errors.Wrapf(err, "failed issuing the client certificate of [%s]", r.Name)
		}
		keyDER, err := x509.MarshalPKCS8PrivateKey(key)
		if err != nil {
			return errors.Wrap(err, "failed encoding the client key")
		}
		dir := ii.FscPlatform.NodeDir(r)
		if err := writePEM(filepath.Join(dir, clientCertFile), "CERTIFICATE", der); err != nil {
			return err
		}
		if err := writePEM(filepath.Join(dir, clientKeyFile), "PRIVATE KEY", keyDER); err != nil {
			return err
		}
	}
	return nil
}

// loadTLSCA reads the certificate and key cryptogen left in an
// organization's tlsca directory.
func loadTLSCA(dir string) (*x509.Certificate, crypto.Signer, error) {
	certs, _ := filepath.Glob(filepath.Join(dir, "*-cert.pem"))
	keys, _ := filepath.Glob(filepath.Join(dir, "*_sk"))
	if len(certs) != 1 || len(keys) != 1 {
		return nil, nil, errors.Errorf("expected one CA certificate and one key in [%s]", dir)
	}
	cert, err := x509.ParseCertificate(readPEM(certs[0]))
	if err != nil {
		return nil, nil, errors.Wrapf(err, "failed parsing [%s]", certs[0])
	}
	key, err := x509.ParsePKCS8PrivateKey(readPEM(keys[0]))
	if err != nil {
		return nil, nil, errors.Wrapf(err, "failed parsing [%s]", keys[0])
	}
	signer, ok := key.(crypto.Signer)
	if !ok {
		return nil, nil, errors.Errorf("[%s] holds no signing key", keys[0])
	}
	return cert, signer, nil
}

func readPEM(path string) []byte {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	block, _ := pem.Decode(raw)
	if block == nil {
		return nil
	}
	return block.Bytes
}

func writePEM(path, kind string, der []byte) error {
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der}), 0o600); err != nil {
		return errors.Wrapf(err, "failed writing [%s]", path)
	}
	return nil
}
