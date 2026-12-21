/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/config/configtest"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/id/kms/file"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/viewservice"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/driver"
	kmsdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/id/kms/driver"
)

// keyedDriver loads the identity the file driver loads and sets key as its Key.
type keyedDriver struct {
	kmsdriver.Driver
	key crypto.Signer
}

func (d keyedDriver) Load(ctx context.Context, c kmsdriver.Config) (*kmsdriver.Identity, error) {
	ident, err := d.Driver.Load(ctx, c)
	if err != nil {
		return nil, err
	}
	ident.Key = d.key
	return ident, nil
}

// The Key of the identity the KMS driver loads reaches the host provider as
// HostDeps.IdentityKey; the file driver leaves it nil.
func TestHostDepsCarryIdentityKey(t *testing.T) {
	t.Parallel()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	msp, err := filepath.Abs(filepath.Join("..", "services", "id", "testdata", "default"))
	require.NoError(t, err)

	for kms, want := range map[string]crypto.Signer{"file": nil, "keyed": key} {
		t.Run(kms, func(t *testing.T) {
			t.Parallel()
			registry := viewservice.NewServiceProvider()
			require.NoError(t, registry.RegisterService(configtest.ServiceFrom(t, "fsc:\n"+
				"  p2p:\n    type: fakenet\n"+
				"  identity:\n    type: "+kms+"\n"+
				"    cert:\n      file: "+filepath.Join(msp, "signcerts", "default.pem")+"\n"+
				"    key:\n      file: "+filepath.Join(msp, "keystore", "priv_sk")+"\n")))
			s := Compose(registry, &Module{})
			c := s.Container()
			require.NoError(t, c.Provide(func() KMSDriverEntry {
				return KMSDriverEntry{Driver: kmsdriver.NamedDriver{Name: "keyed", Driver: keyedDriver{Driver: file.NewDriver().Driver, key: key}}}
			}))
			var got HostDeps
			require.NoError(t, c.Provide(func() HostProviderEntry {
				return HostProviderEntry{Provider: HostProvider{Type: "fakenet", New: func(deps HostDeps) (driver.HostFactory, error) {
					got = deps
					return &stubHostFactory{}, nil
				}}}
			}))
			// Install may fail after the identity loads; the identity is what this checks.
			if err := s.Install(t.Context()); err != nil {
				require.NotContains(t, err.Error(), "failed loading identities")
			}
			require.NoError(t, c.Invoke(func(driver.HostFactory) {}))
			if want == nil {
				require.Nil(t, got.IdentityKey)
			} else {
				require.Same(t, want, got.IdentityKey)
			}
		})
	}
}
