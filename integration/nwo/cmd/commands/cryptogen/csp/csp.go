/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package csp

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/x509"
	"encoding/asn1"
	"encoding/pem"
	"io"
	"math/big"
	"os"
	"path/filepath"
	"strings"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
)

// Key algorithms accepted by GeneratePrivateKey. ECDSA is also the default,
// selected by passing "".
const (
	ECDSA   = "ecdsa"
	MLDSA44 = "mldsa44"
	MLDSA65 = "mldsa65"
	MLDSA87 = "mldsa87"
)

// LoadPrivateKey loads a private key from a file in keystorePath.  It looks
// for a file ending in "_sk" and expects a PEM-encoded PKCS8 EC or ML-DSA
// private key.
func LoadPrivateKey(keystorePath string) (crypto.Signer, error) {
	var signer crypto.Signer

	walkFunc := func(path string, _ os.FileInfo, _ error) error {
		if !strings.HasSuffix(path, "_sk") {
			return nil
		}

		rawKey, err := os.ReadFile(path)
		if err != nil {
			return err
		}

		signer, err = parsePrivateKeyPEM(rawKey)
		if err != nil {
			return errors.WithMessage(err, path)
		}

		return nil
	}

	err := filepath.Walk(keystorePath, walkFunc)
	if err != nil {
		return nil, err
	}

	return signer, err
}

func parsePrivateKeyPEM(rawKey []byte) (crypto.Signer, error) {
	block, _ := pem.Decode(rawKey)
	if block == nil {
		return nil, errors.New("bytes are not PEM encoded")
	}

	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, errors.WithMessage(err, "pem bytes are not PKCS8 encoded ")
	}

	return signerFromPrivateKey(key)
}

// signerFromPrivateKey wraps a parsed PKCS8 private key in the crypto.Signer
// this package returns from GeneratePrivateKey and LoadPrivateKey: an
// ECDSASigner for an EC key, to keep Fabric's Low-S normalization, or the
// *mldsa.PrivateKey itself, which already implements crypto.Signer.
func signerFromPrivateKey(key crypto.PrivateKey) (crypto.Signer, error) {
	switch priv := key.(type) {
	case *ecdsa.PrivateKey:
		return &ECDSASigner{PrivateKey: priv}, nil
	case *mldsa.PrivateKey:
		return priv, nil
	default:
		return nil, errors.New("pem bytes do not contain an EC or ML-DSA private key")
	}
}

// GeneratePrivateKey creates a private key and stores it in keystorePath.
// alg selects the key algorithm: ECDSA (P-256 curve), MLDSA44, MLDSA65, or
// MLDSA87; "" means ECDSA.
func GeneratePrivateKey(keystorePath, alg string) (crypto.Signer, error) {
	raw, err := generateRawPrivateKey(alg)
	if err != nil {
		return nil, err
	}

	pkcs8Encoded, err := x509.MarshalPKCS8PrivateKey(raw)
	if err != nil {
		return nil, errors.WithMessage(err, "failed to marshal private key")
	}

	pemEncoded := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8Encoded})

	// NOTICE: we use 0644 to be able to use this secret keys inside docker containers
	// when orchestrating networks' bootstrap.
	// Use more restrictive permissions for secret keys, in production.
	keyFile := filepath.Join(keystorePath, "priv_sk")
	err = os.WriteFile(keyFile, pemEncoded, 0o644)
	if err != nil {
		return nil, errors.WithMessagef(err, "failed to save private key to file %s", keyFile)
	}

	return signerFromPrivateKey(raw)
}

// ValidateAlgorithm reports an error if alg is not "" (which selects ECDSA)
// and not one of ECDSA, MLDSA44, MLDSA65, MLDSA87.
func ValidateAlgorithm(alg string) error {
	switch alg {
	case "", ECDSA, MLDSA44, MLDSA65, MLDSA87:
		return nil
	default:
		return errors.Errorf("unsupported key algorithm %q, must be one of: %q, %q, %q, %q", alg, ECDSA, MLDSA44, MLDSA65, MLDSA87)
	}
}

// generateRawPrivateKey generates a fresh private key for alg.
func generateRawPrivateKey(alg string) (crypto.PrivateKey, error) {
	var (
		priv crypto.PrivateKey
		err  error
	)
	switch alg {
	case "", ECDSA:
		priv, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	case MLDSA44:
		priv, err = mldsa.GenerateKey(mldsa.MLDSA44())
	case MLDSA65:
		priv, err = mldsa.GenerateKey(mldsa.MLDSA65())
	case MLDSA87:
		priv, err = mldsa.GenerateKey(mldsa.MLDSA87())
	default:
		return nil, ValidateAlgorithm(alg)
	}
	if err != nil {
		return nil, errors.WithMessage(err, "failed to generate private key")
	}
	return priv, nil
}

// ECDSASigner implements the crypto.Signer interface for ECDSA keys.  The
// Sign method ensures signatures are created with Low S values since Fabric
// normalizes all signatures to Low S.
// See https://github.com/bitcoin/bips/blob/master/bip-0146.mediawiki#low_s
// for more detail.
type ECDSASigner struct {
	PrivateKey *ecdsa.PrivateKey
}

// Public returns the ecdsa.PublicKey associated with PrivateKey.
func (e *ECDSASigner) Public() crypto.PublicKey {
	return &e.PrivateKey.PublicKey
}

// Sign signs the digest and ensures that signatures use the Low S value.
func (e *ECDSASigner) Sign(rand io.Reader, digest []byte, _ crypto.SignerOpts) ([]byte, error) {
	r, s, err := ecdsa.Sign(rand, e.PrivateKey, digest)
	if err != nil {
		return nil, err
	}

	// ensure Low S signatures
	sig := toLowS(
		e.PrivateKey.PublicKey,
		ECDSASignature{
			R: r,
			S: s,
		},
	)

	// return marshaled signature
	return asn1.Marshal(sig)
}

/*
*
When using ECDSA, both (r,s) and (r, -s mod n) are valid signatures.  In order
to protect against signature malleability attacks, Fabric normalizes all
signatures to a canonical form where s is at most half the order of the curve.
In order to make signatures compliant with what Fabric expects, toLowS creates
signatures in this canonical form.
*/
func toLowS(key ecdsa.PublicKey, sig ECDSASignature) ECDSASignature {
	// calculate half order of the curve
	halfOrder := new(big.Int).Div(key.Curve.Params().N, big.NewInt(2))
	// check if s is greater than half order of curve
	if sig.S.Cmp(halfOrder) == 1 {
		// Set s to N - s so that s will be less than or equal to half order
		sig.S.Sub(key.Params().N, sig.S)
	}
	return sig
}

type ECDSASignature struct {
	R, S *big.Int
}
