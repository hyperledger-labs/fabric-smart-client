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

func newMuxDriver(t *testing.T, p driver.ConfigService, drivers ...vstore.NamedDriver[vstore.Driver]) multiplexed.Driver {
	t.Helper()
	d, err := newMuxDriverFrom(p, drivers...)
	require.NoError(t, err)
	return d
}

func newMuxDriverFrom(p driver.ConfigService, drivers ...vstore.NamedDriver[vstore.Driver]) (multiplexed.Driver, error) {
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
		tp, err := newTracerProvider(t.Context(), &disabled.Provider{}, cs)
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
		_, err := newTracerProvider(t.Context(), &disabled.Provider{}, cs)
		require.Error(t, err)
	})
}

func TestNewMultiplexedDriver(t *testing.T) {
	t.Parallel()

	cs := configtest.ServiceFrom(t, "")
	namedDriver := memory.NewNamedDriver(sqlite.NewDBProvider())
	d := newMuxDriver(t, cs, namedDriver)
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

// Two storage drivers, or two KMS drivers, of one name fail the node at startup with an error
// that names it; distinct names do not.
func TestDriverGroupsRejectDuplicateNames(t *testing.T) {
	t.Parallel()
	cs := configtest.ServiceFrom(t, "")

	t.Run("storage", func(t *testing.T) {
		t.Parallel()
		db := memory.NewNamedDriver(sqlite.NewDBProvider())
		_, err := newMuxDriverFrom(cs, db, vstore.NamedDriver[vstore.Driver]{Name: "other", Driver: db.Driver})
		require.NoError(t, err)
		_, err = newMuxDriverFrom(cs, db, db)
		require.EqualError(t, err, "two storage drivers are named ["+string(db.Name)+"] in the fsc-db-drivers group")
	})

	t.Run("kms", func(t *testing.T) {
		t.Parallel()
		kms := &fakeKMSDriver{}
		_, err := newKMSDriverFrom(cs, kmsdriver.NamedDriver{Name: "file", Driver: kms}, kmsdriver.NamedDriver{Name: "hsm", Driver: kms})
		require.NoError(t, err)
		_, err = newKMSDriverFrom(cs, kmsdriver.NamedDriver{Name: "file", Driver: kms}, kmsdriver.NamedDriver{Name: "file", Driver: kms})
		require.EqualError(t, err, "two KMS drivers are named [file] in the fsc-kms-drivers group")
	})
}
