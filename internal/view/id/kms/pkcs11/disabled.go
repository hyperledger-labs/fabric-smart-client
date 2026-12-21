//go:build !pkcs11

/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package pkcs11

import (
	"crypto"
	"crypto/x509"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
)

// errNotBuilt is what Load returns in a node built without the pkcs11 build tag.
var errNotBuilt = errors.New("fsc.identity.type [pkcs11] needs a node built with -tags pkcs11")

func hsmKey(token, *x509.Certificate) (crypto.Signer, error) {
	return nil, errNotBuilt
}
