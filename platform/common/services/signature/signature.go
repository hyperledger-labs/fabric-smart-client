/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package signature signs and verifies messages through BCCSP, FSC's single
// point for ECDSA and ML-DSA (FIPS 204) key material. NewSigner and
// NewVerifier are the only place that decides whether a key is ECDSA or
// ML-DSA and how its signatures are hashed; other FSC code goes through
// them rather than calling BCCSP or crypto/ecdsa and crypto/mldsa directly.
package signature

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/mldsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/pem"
	"sync"

	"github.com/hyperledger/fabric-lib-go/bccsp"
	"github.com/hyperledger/fabric-lib-go/bccsp/sw"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/common/driver"
)

// provider is the software BCCSP instance every signer and verifier in this
// package imports keys into; it is created once, on first use.
var provider = sync.OnceValues(func() (bccsp.BCCSP, error) {
	return sw.NewDefaultSecurityLevelWithKeystore(sw.NewDummyKeyStore())
})

// hash applies this package's hash rule: ECDSA signs and verifies
// sha256(message); ML-DSA signs and verifies message unchanged.
func hash(ecdsaKey bool, message []byte) []byte {
	if !ecdsaKey {
		return message
	}
	digest := sha256.Sum256(message)
	return digest[:]
}

// signer implements driver.Signer over a key already imported into BCCSP.
type signer struct {
	csp   bccsp.BCCSP
	key   bccsp.Key
	ecdsa bool
}

// Sign signs message with the key given to NewSigner.
func (s *signer) Sign(message []byte) ([]byte, error) {
	sig, err := s.csp.Sign(s.key, hash(s.ecdsa, message), nil)
	if err != nil {
		return nil, errors.Wrap(err, "failed signing message")
	}
	return sig, nil
}

// verifier implements driver.Verifier over a key already imported into BCCSP.
type verifier struct {
	csp   bccsp.BCCSP
	key   bccsp.Key
	ecdsa bool
}

// Verify reports whether sigma is a valid signature of message by the key
// given to NewVerifier, returning an error for any mismatch.
func (v *verifier) Verify(message, sigma []byte) error {
	valid, err := v.csp.Verify(v.key, sigma, hash(v.ecdsa, message), nil)
	if err != nil {
		return errors.Wrap(err, "failed verifying signature")
	}
	if !valid {
		return errors.New("signature not valid")
	}
	return nil
}

// NewSigner returns a driver.Signer for the private key in keyPEM, a PEM
// block holding a PKCS#8-encoded *ecdsa.PrivateKey or *mldsa.PrivateKey.
// Signing goes through BCCSP: ECDSA signs sha256(message) and returns a
// low-S DER (r, s); ML-DSA signs message directly, so BCCSP rejects an
// empty message for an ML-DSA signer even though ECDSA accepts one. Any
// other key type, including a PEM block that is not PKCS#8 (e.g. SEC1
// "EC PRIVATE KEY"), is rejected.
func NewSigner(keyPEM []byte) (driver.Signer, error) {
	block, _ := pem.Decode(keyPEM)
	if block == nil {
		return nil, errors.New("failed decoding PEM block")
	}

	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, errors.Wrap(err, "failed parsing PKCS#8 private key")
	}

	csp, err := provider()
	if err != nil {
		return nil, errors.Wrap(err, "failed initializing bccsp")
	}

	switch key.(type) {
	case *ecdsa.PrivateKey:
		k, err := csp.KeyImport(block.Bytes, &bccsp.ECDSAPrivateKeyImportOpts{Temporary: true})
		if err != nil {
			return nil, errors.Wrap(err, "failed importing ECDSA private key")
		}
		return &signer{csp: csp, key: k, ecdsa: true}, nil
	case *mldsa.PrivateKey:
		k, err := csp.KeyImport(block.Bytes, &bccsp.MLDSAPrivateKeyImportOpts{Temporary: true})
		if err != nil {
			return nil, errors.Wrap(err, "failed importing ML-DSA private key")
		}
		return &signer{csp: csp, key: k, ecdsa: false}, nil
	default:
		return nil, errors.Errorf("unsupported private key type [%T], expected *ecdsa.PrivateKey or *mldsa.PrivateKey", key)
	}
}

// NewVerifier returns a driver.Verifier for pub, a *ecdsa.PublicKey or a
// *mldsa.PublicKey. Verification goes through BCCSP: ECDSA verifies a
// low-S DER (r, s) over sha256(message); ML-DSA verifies a signature over
// message directly, so BCCSP rejects an empty message for an ML-DSA
// verifier even though ECDSA accepts one. Any other key type is rejected.
func NewVerifier(pub crypto.PublicKey) (driver.Verifier, error) {
	csp, err := provider()
	if err != nil {
		return nil, errors.Wrap(err, "failed initializing bccsp")
	}

	switch pub := pub.(type) {
	case *ecdsa.PublicKey:
		k, err := csp.KeyImport(pub, &bccsp.ECDSAGoPublicKeyImportOpts{Temporary: true})
		if err != nil {
			return nil, errors.Wrap(err, "failed importing ECDSA public key")
		}
		return &verifier{csp: csp, key: k, ecdsa: true}, nil
	case *mldsa.PublicKey:
		k, err := csp.KeyImport(pub, &bccsp.MLDSAGoPublicKeyImportOpts{Temporary: true})
		if err != nil {
			return nil, errors.Wrap(err, "failed importing ML-DSA public key")
		}
		return &verifier{csp: csp, key: k, ecdsa: false}, nil
	default:
		return nil, errors.Errorf("unsupported public key type [%T], expected *ecdsa.PublicKey or *mldsa.PublicKey", pub)
	}
}
