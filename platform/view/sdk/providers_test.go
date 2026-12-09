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

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/config/configtest"
	vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/disabled"
	dbdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/memory"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/multiplexed"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/sqlite"
)

func newMuxDriver(p vdriver.ConfigService, drivers ...dbdriver.NamedDriver[dbdriver.Driver]) multiplexed.Driver {
	return newMultiplexedDriver(struct {
		dig.In
		Config  vdriver.ConfigService
		Drivers []dbdriver.NamedDriver[dbdriver.Driver] `group:"fsc-db-drivers"`
	}{
		Config:  p,
		Drivers: drivers,
	})
}

func newKMSDriverFrom(p vdriver.ConfigService, drivers ...vdriver.NamedKMSDriver) (vdriver.KMSDriver, error) {
	return newKMSDriver(struct {
		dig.In
		Config  vdriver.ConfigService
		Drivers []vdriver.NamedKMSDriver `group:"fsc-kms-drivers"`
	}{
		Config:  p,
		Drivers: drivers,
	})
}

type fakeKMSDriver struct {
	vdriver.KMSDriver
}

func TestNewTracerProvider(t *testing.T) {
	t.Parallel()

	t.Run("success with default config", func(t *testing.T) {
		t.Parallel()
		p := configtest.ProviderFrom(t, "")
		tp, err := newTracerProvider(&disabled.Provider{}, p)
		require.NoError(t, err)
		assert.NotNil(t, tp.Base)
		assert.NotNil(t, tp.Backed)
		assert.NotNil(t, tp.Default)
	})

	t.Run("error with invalid tls config", func(t *testing.T) {
		t.Parallel()
		p := configtest.ProviderFrom(t, `
fsc:
  tracing:
    provider: otlp
    otlp:
      tls:
        enabled: true
        cert:
          file: non-existent-cert.crt
`)
		_, err := newTracerProvider(&disabled.Provider{}, p)
		require.Error(t, err)
	})
}

func TestNewMultiplexedDriver(t *testing.T) {
	t.Parallel()

	p := configtest.ProviderFrom(t, "")
	namedDriver := memory.NewNamedDriver(sqlite.NewDBProvider())
	d := newMuxDriver(p, namedDriver)
	assert.NotNil(t, d)
}

func TestNewKMSDriver(t *testing.T) {
	t.Parallel()

	t.Run("default to file driver success", func(t *testing.T) {
		t.Parallel()
		p := configtest.ProviderFrom(t, "")
		mockDriver := &fakeKMSDriver{}
		d, err := newKMSDriverFrom(p, vdriver.NamedKMSDriver{Name: "file", Driver: mockDriver})
		require.NoError(t, err)
		require.NotNil(t, d)
		assert.Equal(t, mockDriver, d)
	})

	t.Run("custom driver success", func(t *testing.T) {
		t.Parallel()
		p := configtest.ProviderFrom(t, `
fsc:
  identity:
    type: vault
`)
		mockDriver := &fakeKMSDriver{}
		d, err := newKMSDriverFrom(p,
			vdriver.NamedKMSDriver{Name: "file", Driver: &fakeKMSDriver{}},
			vdriver.NamedKMSDriver{Name: "vault", Driver: mockDriver},
		)
		require.NoError(t, err)
		require.NotNil(t, d)
		assert.Equal(t, mockDriver, d)
	})

	t.Run("driver not found error", func(t *testing.T) {
		t.Parallel()
		p := configtest.ProviderFrom(t, `
fsc:
  identity:
    type: hsm
`)
		_, err := newKMSDriverFrom(p, vdriver.NamedKMSDriver{Name: "file", Driver: &fakeKMSDriver{}})
		require.EqualError(t, err, "unknown fsc.identity.type [hsm]")
	})
}
