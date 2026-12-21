/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package pkcs11 is the KMS driver that keeps the node's default identity key in an HSM,
// reached through PKCS#11. The HSM part builds only with the pkcs11 build tag; without it,
// Load returns an error.
package pkcs11

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"os"

	"github.com/hyperledger/fabric-lib-go/bccsp/utils"

	ix509 "github.com/hyperledger-labs/fabric-smart-client/internal/view/id/x509"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/id/kms/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/sig"
)

// probe is signed with the HSM key and checked with the certificate's public key, to catch a
// certificate whose key is not in the HSM token before the node starts using it.
var probe = []byte("fsc.identity key check")

// stringConfig reads the token's library, label and PIN, which driver.Config has no method
// for. The library is passed to the PKCS#11 loader as written, like Fabric's.
type stringConfig interface {
	GetString(key string) string
}

// NewDriver returns the PKCS#11 driver under the name "pkcs11". It reads the token's library,
// label and PIN from config.
func NewDriver(config stringConfig) driver.NamedDriver {
	return driver.NamedDriver{
		Name:   "pkcs11",
		Driver: &Driver{config: config},
	}
}

// Driver loads the default identity from the PEM certificate fsc.identity.cert.file and signs
// with the private key of that certificate in the token that fsc.identity.pkcs11.library,
// fsc.identity.pkcs11.label and fsc.identity.pkcs11.pin name. The key is found by the subject
// key identifier of the certificate's public key, the CKA_ID Fabric's PKCS#11 BCCSP gives the
// keys it generates. Only ECDSA keys are supported.
type Driver struct {
	config stringConfig
}

// Load reads the certificate, opens the token and fails if the token has no key that signs
// what the certificate's public key verifies, or if fsc.identity.key.file is set. It does not
// use ctx.
func (d *Driver) Load(_ context.Context, c driver.Config) (*driver.Identity, error) {
	certPath := c.GetPath("fsc.identity.cert.file")
	if keyPath := c.GetPath("fsc.identity.key.file"); keyPath != "" {
		return nil, errors.Errorf("fsc.identity.key.file [%s] must not be set with fsc.identity.type [pkcs11]: the key is in the HSM", keyPath)
	}
	idPEM, err := os.ReadFile(certPath)
	if err != nil {
		return nil, errors.Wrap(err, "failed loading FSC node identity")
	}
	cert, err := ix509.PemDecodeCert(idPEM)
	if err != nil {
		return nil, errors.Wrapf(err, "failed decoding fsc.identity.cert.file [%s]", certPath)
	}
	pub, ok := cert.PublicKey.(*ecdsa.PublicKey)
	if !ok {
		return nil, errors.Errorf("fsc.identity.cert.file [%s] holds a [%T] key: fsc.identity.type [pkcs11] supports ECDSA only", certPath, cert.PublicKey)
	}
	verifier, err := sig.NewVerifier(cert.PublicKey)
	if err != nil {
		return nil, errors.Wrap(err, "failed loading default verifier")
	}

	// hsmKey is in pkcs11.go, or in disabled.go without the pkcs11 build tag.
	key, err := hsmKey(token{
		library: d.config.GetString("fsc.identity.pkcs11.library"),
		label:   d.config.GetString("fsc.identity.pkcs11.label"),
		pin:     d.config.GetString("fsc.identity.pkcs11.pin"),
	}, cert)
	if err != nil {
		return nil, err
	}
	signer := &viewSigner{key: key, pub: pub}

	signature, err := signer.Sign(probe)
	if err != nil {
		return nil, errors.Wrap(err, "failed signing probe message with the HSM key")
	}
	if err := verifier.Verify(probe, signature); err != nil {
		return nil, errors.Errorf("the HSM key does not match fsc.identity.cert.file [%s]", certPath)
	}

	return &driver.Identity{ID: idPEM, Signer: signer, Verifier: verifier, Key: key}, nil
}

// token is the PKCS#11 library and the token in it that holds the key.
type token struct {
	library, label, pin string
}

// viewSigner signs a message the way sig.NewSigner does for ECDSA: a low-S DER signature of
// sha256(message). pub is the public key of key.
type viewSigner struct {
	key crypto.Signer
	pub *ecdsa.PublicKey
}

func (s *viewSigner) Sign(message []byte) ([]byte, error) {
	digest := sha256.Sum256(message)
	signature, err := s.key.Sign(rand.Reader, digest[:], crypto.SHA256)
	if err != nil {
		return nil, err
	}
	return utils.SignatureToLowS(s.pub, signature)
}
