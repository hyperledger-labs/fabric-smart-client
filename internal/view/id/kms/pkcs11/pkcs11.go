//go:build pkcs11

/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package pkcs11

import (
	"crypto"
	"crypto/x509"

	"github.com/hyperledger/fabric-lib-go/bccsp"
	"github.com/hyperledger/fabric-lib-go/bccsp/pkcs11"
	"github.com/hyperledger/fabric-lib-go/bccsp/signer"
	"github.com/hyperledger/fabric-lib-go/bccsp/sw"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
)

// hsmKey opens t and returns the private key of cert in it.
func hsmKey(t token, cert *x509.Certificate) (crypto.Signer, error) {
	csp, err := pkcs11.New(pkcs11.PKCS11Opts{
		Security: 256,
		Hash:     "SHA2",
		Library:  t.library,
		Label:    t.label,
		Pin:      t.pin,
	}, sw.NewDummyKeyStore())
	if err != nil {
		return nil, errors.Wrapf(err, "failed opening PKCS#11 token [%s] with library [%s]", t.label, t.library)
	}
	pub, err := csp.KeyImport(cert, &bccsp.X509PublicKeyImportOpts{Temporary: true})
	if err != nil {
		return nil, errors.Wrap(err, "failed importing the fsc.identity public key")
	}
	key, err := csp.GetKey(pub.SKI())
	if err != nil {
		return nil, errors.Wrapf(err, "no key for the fsc.identity certificate in PKCS#11 token [%s]", t.label)
	}
	return signer.New(csp, key)
}
