/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package file

import (
	"context"
	"os"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/id/x509"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/id/kms/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/sig"
)

// probe is signed with the loaded signer and checked with the loaded
// verifier, to catch a key and certificate that do not belong together
// before the node starts using them.
var probe = []byte("fsc.identity key check")

// NewDriver returns the file driver under the name "file".
func NewDriver() driver.NamedDriver {
	return driver.NamedDriver{
		Name:   "file",
		Driver: &Driver{},
	}
}

// Driver loads the default identity from the PEM certificate fsc.identity.cert.file and the
// PEM private key fsc.identity.key.file.
type Driver struct{}

// Load reads the certificate and the key and fails if the key does not sign what the
// certificate's public key verifies. It reads local files only and does not use ctx.
func (*Driver) Load(_ context.Context, c driver.Config) (*driver.Identity, error) {
	certPath := c.GetPath("fsc.identity.cert.file")
	keyPath := c.GetPath("fsc.identity.key.file")

	idPEM, err := os.ReadFile(certPath)
	if err != nil {
		return nil, errors.Wrap(err, "failed loading SFC Node Identity")
	}
	keyPEM, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, errors.Wrapf(err, "failed reading file [%s]", keyPath)
	}

	cert, err := x509.PemDecodeCert(idPEM)
	if err != nil {
		return nil, errors.Wrap(err, "failed loading default verifier")
	}
	verifier, err := sig.NewVerifier(cert.PublicKey)
	if err != nil {
		return nil, errors.Wrap(err, "failed loading default verifier")
	}

	signer, err := sig.NewSigner(keyPEM)
	if err != nil {
		return nil, errors.Wrap(err, "failed loading default signer")
	}

	signature, err := signer.Sign(probe)
	if err != nil {
		return nil, errors.Wrap(err, "failed signing probe message")
	}
	if err := verifier.Verify(probe, signature); err != nil {
		return nil, errors.Errorf("fsc.identity.key.file [%s] does not match fsc.identity.cert.file [%s]", keyPath, certPath)
	}

	return &driver.Identity{ID: idPEM, Signer: signer, Verifier: verifier}, nil
}
