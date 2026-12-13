/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/config/configtest"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	kmsdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/id/kms/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/disabled"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/memory"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/multiplexed"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/sqlite"
)

func newMuxDriver(p driver.ConfigService, drivers ...vstore.NamedDriver[vstore.Driver]) multiplexed.Driver {
	return newMultiplexedDriver(struct {
		dig.In
		Config  driver.ConfigService
		Drivers []vstore.NamedDriver[vstore.Driver] `group:"fsc-db-drivers"`
	}{
		Config:  p,
		Drivers: drivers,
	})
}

func newKMSDriverFrom(p driver.ConfigService, drivers ...kmsdriver.NamedDriver) (kmsdriver.Driver, error) {
	return newKMSDriver(struct {
		dig.In
		Config  driver.ConfigService
		Drivers []kmsdriver.NamedDriver `group:"fsc-kms-drivers"`
	}{
		Config:  p,
		Drivers: drivers,
	})
}

type fakeKMSDriver struct {
	kmsdriver.Driver
}

func TestNewTracerProvider(t *testing.T) {
	t.Parallel()

	t.Run("success with default config", func(t *testing.T) {
		t.Parallel()
		cs := configtest.ServiceFrom(t, "")
		tp, err := newTracerProvider(&disabled.Provider{}, cs)
		require.NoError(t, err)
		assert.NotNil(t, tp.Base)
		assert.NotNil(t, tp.Backed)
		assert.NotNil(t, tp.Default)
	})

	t.Run("error with invalid tls config", func(t *testing.T) {
		t.Parallel()
		cs := configtest.ServiceFrom(t, `
fsc:
  tracing:
    provider: otlp
    otlp:
      tls:
        enabled: true
        cert:
          file: non-existent-cert.crt
`)
		_, err := newTracerProvider(&disabled.Provider{}, cs)
		require.Error(t, err)
	})
}

func TestNewMultiplexedDriver(t *testing.T) {
	t.Parallel()

	cs := configtest.ServiceFrom(t, "")
	namedDriver := memory.NewNamedDriver(sqlite.NewDBProvider())
	d := newMuxDriver(cs, namedDriver)
	assert.NotNil(t, d)
}

func TestNewKMSDriver(t *testing.T) {
	t.Parallel()

	t.Run("default to file driver success", func(t *testing.T) {
		t.Parallel()
		cs := configtest.ServiceFrom(t, "")
		mockDriver := &fakeKMSDriver{}
		d, err := newKMSDriverFrom(cs, kmsdriver.NamedDriver{Name: "file", Driver: mockDriver})
		require.NoError(t, err)
		require.NotNil(t, d)
		assert.Equal(t, mockDriver, d)
	})

	t.Run("custom driver success", func(t *testing.T) {
		t.Parallel()
		cs := configtest.ServiceFrom(t, `
fsc:
  identity:
    type: vault
`)
		mockDriver := &fakeKMSDriver{}
		d, err := newKMSDriverFrom(cs,
			kmsdriver.NamedDriver{Name: "file", Driver: &fakeKMSDriver{}},
			kmsdriver.NamedDriver{Name: "vault", Driver: mockDriver},
		)
		require.NoError(t, err)
		require.NotNil(t, d)
		assert.Equal(t, mockDriver, d)
	})

	t.Run("driver not found error", func(t *testing.T) {
		t.Parallel()
		cs := configtest.ServiceFrom(t, `
fsc:
  identity:
    type: hsm
`)
		_, err := newKMSDriverFrom(cs, kmsdriver.NamedDriver{Name: "file", Driver: &fakeKMSDriver{}})
		require.EqualError(t, err, "unknown fsc.identity.type [hsm]")
	})
}
