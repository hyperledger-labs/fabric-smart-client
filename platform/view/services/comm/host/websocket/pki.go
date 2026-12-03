/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package websocket

import (
	"crypto/ecdsa"
	"crypto/mldsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
)

// PKIDSynthesizer computes the PKID the comm layer uses as a peer's
// cryptographic identifier.
type PKIDSynthesizer struct{}

// PublicKeyID returns the PKID of key. For a raw []byte it hashes the bytes
// directly; for an *ecdsa.PublicKey or a *mldsa.PublicKey it hashes the
// marshaled key, matching the PeerID derived from the same key's certificate
// (see peerIDFromCertificate in package ws). Any other key type is rejected.
func (PKIDSynthesizer) PublicKeyID(key any) ([]byte, error) {
	if d, ok := key.([]byte); ok {
		h := sha256.Sum256(d)
		return h[:], nil
	}
	switch key.(type) {
	case *ecdsa.PublicKey, *mldsa.PublicKey:
	default:
		return nil, errors.Errorf("unsupported key type [%T], expected *ecdsa.PublicKey or *mldsa.PublicKey", key)
	}
	id, err := pubKeyID(key)
	if err != nil {
		return nil, errors.Wrap(err, "failed to calculate ID of PK")
	}
	return id, nil
}

func pubKeyID(key any) ([]byte, error) {
	marshaledPubKey, err := x509.MarshalPKIXPublicKey(key)
	if err != nil {
		return nil, errors.Wrap(err, "failed to marshal PK")
	}

	h := sha256.Sum256(marshaledPubKey)
	buf := make([]byte, base64.StdEncoding.EncodedLen(len(h[:])))
	base64.StdEncoding.Encode(buf, h[:])
	return buf, nil
}
