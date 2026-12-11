/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package canonical maps the encodings of an X.509 certificate identity to one form, so that
// two encodings of the same certificate compare equal. It imports no platform package, so
// both platform/view and platform/view/services/id use it.
package canonical

import (
	"crypto/x509"
	"encoding/pem"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
)

// Identity returns raw with its first PEM block re-encoded as a bare CERTIFICATE block of the
// parsed certificate's DER bytes, dropping PEM headers, surrounding text, further blocks and
// whitespace differences. raw is returned unchanged if its first PEM block is not a parsable
// certificate.
func Identity(raw []byte) []byte {
	out, err := Cert(raw)
	if err != nil {
		return raw
	}
	return out
}

// Cert returns the form Identity gives, or an error if the first PEM block of raw is not a
// parsable certificate.
func Cert(raw []byte) ([]byte, error) {
	cert, err := certFromPem(raw)
	if err != nil {
		return nil, err
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Bytes: cert.Raw, Type: "CERTIFICATE"})
	if pemBytes == nil {
		return nil, errors.New("encoding of identity failed")
	}
	return pemBytes, nil
}

func certFromPem(idBytes []byte) (*x509.Certificate, error) {
	if idBytes == nil {
		return nil, errors.New("getCertFromPem error: nil idBytes")
	}
	pemCert, _ := pem.Decode(idBytes)
	if pemCert == nil {
		return nil, errors.Errorf("getCertFromPem error: could not decode pem bytes [%v]", idBytes)
	}
	cert, err := x509.ParseCertificate(pemCert.Bytes)
	if err != nil {
		return nil, errors.Wrap(err, "getCertFromPem error: failed to parse x509 cert")
	}
	return cert, nil
}
