/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/config"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/postgres"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/sqlite"
)

// A Fabric store whose persistence has a type with no in-tree Fabric store driver, such as
// the type of a third-party view storage driver, fails Install, before the networks open
// their channels.
func TestStoresFailFastOnUnknownType(t *testing.T) {
	t.Parallel()
	for name, raw := range map[string]string{
		"endorse tx store": `
fsc:
  endorsetx:
    persistence: custom
  persistences:
    custom:
      type: custom-kvs
fabric:
  enabled: true
`,
		"metadata store": `
fsc:
  metadata:
    persistence: custom
  persistences:
    custom:
      type: custom-kvs
fabric:
  enabled: true
`,
		"envelope store": `
fsc:
  envelope:
    persistence: custom
  persistences:
    custom:
      type: custom-kvs
fabric:
  enabled: true
`,
		"vault": `
fsc:
  persistences:
    custom:
      type: custom-kvs
fabric:
  enabled: true
  testnet:
    default: true
    driver: fabric
    vault:
      persistence: custom
    channels:
      - name: default-channel
        default: true
`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			cfg, err := (&config.Provider{}).ProvideFromRaw([]byte(raw))
			require.NoError(t, err)
			s := compose(t, cfg, &storagePools{cfg: cfg}, &Module{})
			require.ErrorContains(t, s.Install(t.Context()), "fabric stores need an in-tree driver for persistence type [custom-kvs]")
		})
	}

	// An in-tree type passes the check: Install goes on and fails only on the view services
	// this test does not provide.
	t.Run("in-tree type", func(t *testing.T) {
		t.Parallel()
		cfg, err := (&config.Provider{}).ProvideFromRaw([]byte(`
fsc:
  persistences:
    default:
      type: memory
fabric:
  enabled: true
  testnet:
    default: true
    driver: fabric
`))
		require.NoError(t, err)
		err = compose(t, cfg, &storagePools{cfg: cfg}, &Module{}).Install(t.Context())
		require.Error(t, err)
		require.NotContains(t, err.Error(), "in-tree driver")
	})
}

// storagePools provides what the view SDK provides the in-tree Fabric store drivers: the
// storage configuration and the database pools.
type storagePools struct{ cfg vstore.Config }

func (p *storagePools) Install(c *dig.Container, _ vdriver.ConfigService) error {
	return errors.Join(
		c.Provide(func() vstore.Config { return p.cfg }),
		c.Provide(sqlite.NewDBProvider),
		c.Provide(postgres.NewDBProvider),
	)
}
