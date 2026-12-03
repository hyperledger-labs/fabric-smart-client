/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package file

import (
	"os"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/common/services/signature"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/id/kms/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/id/x509"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/view"
)

// probe is signed with the loaded signer and checked with the loaded
// verifier, to catch a key and certificate that do not belong together
// before the node starts using them.
var probe = []byte("fsc.identity key check")

func NewDriver() driver.NamedDriver {
	return driver.NamedDriver{
		Name:   "file",
		Driver: &Driver{},
	}
}

type Driver struct{}

func (*Driver) Load(configProvider driver.ConfigProvider) (view.Identity, driver.Signer, driver.Verifier, error) {
	certPath := configProvider.GetPath("fsc.identity.cert.file")
	keyPath := configProvider.GetPath("fsc.identity.key.file")

	idPEM, err := os.ReadFile(certPath)
	if err != nil {
		return nil, nil, nil, errors.Wrap(err, "failed loading SFC Node Identity")
	}
	keyPEM, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, nil, nil, errors.Wrapf(err, "failed reading file [%s]", keyPath)
	}

	cert, err := x509.PemDecodeCert(idPEM)
	if err != nil {
		return nil, nil, nil, errors.Wrap(err, "failed loading default verifier")
	}
	verifier, err := signature.NewVerifier(cert.PublicKey)
	if err != nil {
		return nil, nil, nil, errors.Wrap(err, "failed loading default verifier")
	}

	signer, err := signature.NewSigner(keyPEM)
	if err != nil {
		return idPEM, nil, verifier, errors.Wrap(err, "failed loading default signer")
	}

	sig, err := signer.Sign(probe)
	if err != nil {
		return idPEM, signer, verifier, errors.Wrap(err, "failed signing probe message")
	}
	if err := verifier.Verify(probe, sig); err != nil {
		return idPEM, signer, verifier, errors.Errorf("fsc.identity.key.file [%s] does not match fsc.identity.cert.file [%s]", keyPath, certPath)
	}

	return idPEM, signer, verifier, nil
}
