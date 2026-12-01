/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package x509

import (
	"crypto/ecdsa"
	"fmt"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/common/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/view"
)

type Deserializer struct{}

// DeserializeVerifier extracts an ECDSA public key from raw, a PEM-encoded
// public key or certificate, and returns a Verifier for it. It does NOT
// validate the key or certificate against any MSP or CA: any caller-supplied
// one deserializes successfully, including a self-signed certificate or a key
// generated a moment ago.
// This deserializer is registered unconditionally into the multiplex
// deserializer used by sig.Service, so its output must not be treated as an
// authorization decision on its own - callers must check the resulting
// identity against an explicit allow-list before trusting it.
func (*Deserializer) DeserializeVerifier(raw []byte) (driver.Verifier, error) {
	genericPublicKey, err := PemDecodeKey(raw)
	if err != nil {
		return nil, errors.Wrap(err, "failed parsing received public key")
	}
	publicKey, ok := genericPublicKey.(*ecdsa.PublicKey)
	if !ok {
		return nil, errors.New("expected *ecdsa.PublicKey")
	}

	return NewVerifier(publicKey), nil
}

func (*Deserializer) DeserializeSigner(_ []byte) (driver.Signer, error) {
	return nil, errors.New("not supported")
}

func (*Deserializer) Info(raw, _ []byte) (string, error) {
	cert, err := PemDecodeCert(raw)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("X509: [%s][%s]", view.Identity(raw).UniqueID(), cert.Subject.CommonName), nil
}
