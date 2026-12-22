/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package id

import (
	"encoding/pem"
	"os"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/id/canonical"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
)

// LoadIdentity reads the PEM-encoded certificate at certPath and returns it in
// the canonical form CanonicalIdentity produces. The first PEM block in the
// file must be the certificate; it fails if that block is not a parsable
// certificate.
func LoadIdentity(certPath string) ([]byte, error) {
	raw, err := readPemFile(certPath)
	if err != nil {
		return nil, err
	}
	return canonical.Cert(raw)
}

// CanonicalIdentity returns raw with its first PEM block re-encoded as a bare
// CERTIFICATE block of the parsed certificate's DER bytes, dropping PEM
// headers, surrounding text, further blocks and whitespace differences. This
// is the form LoadIdentity returns, so two encodings of the same certificate
// map to the same bytes. raw is returned unchanged if its first PEM block is
// not a parsable certificate.
func CanonicalIdentity(raw []byte) []byte {
	return canonical.Identity(raw)
}

func readFile(file string) ([]byte, error) {
	fileCont, err := os.ReadFile(file)
	if err != nil {
		return nil, errors.Wrapf(err, "could not read file %s", file)
	}

	return fileCont, nil
}

func readPemFile(file string) ([]byte, error) {
	bytes, err := readFile(file)
	if err != nil {
		return nil, errors.Wrapf(err, "reading from file %s failed", file)
	}

	b, _ := pem.Decode(bytes)
	if b == nil { // TODO: also check that the type is what we expect (cert vs key..)
		return nil, errors.Errorf("no pem content for file %s", file)
	}

	return bytes, nil
}
