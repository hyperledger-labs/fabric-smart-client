/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package multiplexed

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	dbdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	dbmock "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/memory"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/multiplexed/mock"
)

//go:generate counterfeiter -header ../../../../../scripts/mock-header.txt -o mock/driver.go --fake-name Driver github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver.Driver
//go:generate counterfeiter -header ../../../../../scripts/mock-header.txt -o mock/kvs.go --fake-name KeyValueStore github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver.KeyValueStore
//go:generate counterfeiter -header ../../../../../scripts/mock-header.txt -o mock/binding_store.go --fake-name BindingStore github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver.BindingStore
//go:generate counterfeiter -header ../../../../../scripts/mock-header.txt -o mock/signer_info_store.go --fake-name SignerInfoStore github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver.SignerInfoStore
//go:generate counterfeiter -header ../../../../../scripts/mock-header.txt -o mock/audit_info_store.go --fake-name AuditInfoStore github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver.AuditInfoStore

func TestNewDriver(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		namedDrivers  []dbdriver.NamedDriver[dbdriver.Driver]
		expectedCount int
		checkDrivers  func(*testing.T, Driver)
	}{
		{
			name:          "no named drivers",
			namedDrivers:  nil,
			expectedCount: 0,
		},
		{
			name: "single named driver",
			namedDrivers: []dbdriver.NamedDriver[dbdriver.Driver]{
				{Name: "postgres", Driver: &mock.Driver{}},
			},
			expectedCount: 1,
			checkDrivers: func(t *testing.T, d Driver) {
				t.Helper()
				require.Contains(t, d.drivers, dbdriver.PersistenceType("postgres"))
			},
		},
		{
			name: "multiple named drivers",
			namedDrivers: []dbdriver.NamedDriver[dbdriver.Driver]{
				{Name: "postgres", Driver: &mock.Driver{}},
				{Name: "sqlite", Driver: &mock.Driver{}},
			},
			expectedCount: 2,
			checkDrivers: func(t *testing.T, d Driver) {
				t.Helper()
				require.Contains(t, d.drivers, dbdriver.PersistenceType("postgres"))
				require.Contains(t, d.drivers, dbdriver.PersistenceType("sqlite"))
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			config := &dbmock.Config{}
			d := NewDriver(config, tt.namedDrivers...)

			require.NotNil(t, d)
			require.NotNil(t, d.drivers)
			require.Len(t, d.drivers, tt.expectedCount)
			require.NotNil(t, d.config)
			if tt.checkDrivers != nil {
				tt.checkDrivers(t, d)
			}
		})
	}
}

func TestDriver_NewKVS(t *testing.T) {
	t.Parallel()

	t.Run("success without params", func(t *testing.T) {
		t.Parallel()

		mockDriver := &mock.Driver{}
		mockDriver.NewKVSReturns(&mock.KeyValueStore{}, nil)

		config := &dbmock.Config{}
		config.IsSetReturns(true)
		config.UnmarshalKeyStub = func(_ string, v any) error {
			if ptr, ok := v.(*dbdriver.PersistenceType); ok {
				*ptr = "postgres"
			}
			return nil
		}

		d := NewDriver(config, dbdriver.NamedDriver[dbdriver.Driver]{Name: "postgres", Driver: mockDriver})
		kvs, err := d.NewKVS(t.Context(), "test-persistence")

		require.NoError(t, err)
		require.NotNil(t, kvs)
	})

	t.Run("success with params", func(t *testing.T) {
		t.Parallel()

		mockDriver := &mock.Driver{}
		mockDriver.NewKVSReturns(&mock.KeyValueStore{}, nil)

		config := &dbmock.Config{}
		config.IsSetReturns(true)
		config.UnmarshalKeyStub = func(_ string, v any) error {
			if ptr, ok := v.(*dbdriver.PersistenceType); ok {
				*ptr = "postgres"
			}
			return nil
		}

		d := NewDriver(config, dbdriver.NamedDriver[dbdriver.Driver]{Name: "postgres", Driver: mockDriver})
		kvs, err := d.NewKVS(t.Context(), "test-persistence", "param1", "param2")

		require.NoError(t, err)
		require.NotNil(t, kvs)
		require.False(t, d.FellBackToMemory())
	})

	t.Run("defaults to memory without persistence name and default block", func(t *testing.T) {
		t.Parallel()

		mockDriver := &mock.Driver{}
		mockDriver.NewKVSReturns(&mock.KeyValueStore{}, nil)

		config := &dbmock.Config{}

		d := NewDriver(config, dbdriver.NamedDriver[dbdriver.Driver]{Name: memory.Persistence, Driver: mockDriver})
		require.False(t, d.FellBackToMemory())
		kvs, err := d.NewKVS(t.Context(), "")

		require.NoError(t, err)
		require.NotNil(t, kvs)
		require.True(t, d.FellBackToMemory())
	})

	t.Run("error from config", func(t *testing.T) {
		t.Parallel()

		config := &dbmock.Config{}
		config.IsSetReturns(true)
		config.UnmarshalKeyReturns(errors.New("config error"))

		d := NewDriver(config)
		kvs, err := d.NewKVS(t.Context(), "test-persistence")

		require.Error(t, err)
		require.Nil(t, kvs)
		require.Contains(t, err.Error(), "config error")
	})

	t.Run("driver not found", func(t *testing.T) {
		t.Parallel()

		config := &dbmock.Config{}
		config.IsSetReturns(true)
		config.UnmarshalKeyStub = func(_ string, v any) error {
			if ptr, ok := v.(*dbdriver.PersistenceType); ok {
				*ptr = "postgres"
			}
			return nil
		}

		// Intentionally not providing any drivers
		d := NewDriver(config)
		kvs, err := d.NewKVS(t.Context(), "test-persistence")

		require.Error(t, err)
		require.Nil(t, kvs)
		require.Contains(t, err.Error(), "driver postgres not found")
	})

	t.Run("error from driver", func(t *testing.T) {
		t.Parallel()

		mockDriver := &mock.Driver{}
		mockDriver.NewKVSReturns(nil, errors.New("driver error"))

		config := &dbmock.Config{}
		config.IsSetReturns(true)
		config.UnmarshalKeyStub = func(_ string, v any) error {
			if ptr, ok := v.(*dbdriver.PersistenceType); ok {
				*ptr = "postgres"
			}
			return nil
		}

		d := NewDriver(config, dbdriver.NamedDriver[dbdriver.Driver]{Name: "postgres", Driver: mockDriver})
		kvs, err := d.NewKVS(t.Context(), "test-persistence")

		require.Error(t, err)
		require.Nil(t, kvs)
		require.Contains(t, err.Error(), "driver error")
	})
}

func TestDriver_NewBinding(t *testing.T) {
	t.Parallel()

	mockDriver := &mock.Driver{}
	mockDriver.NewBindingReturns(&mock.BindingStore{}, nil)

	config := &dbmock.Config{}
	config.IsSetReturns(true)
	config.UnmarshalKeyStub = func(_ string, v any) error {
		if ptr, ok := v.(*dbdriver.PersistenceType); ok {
			*ptr = "sqlite"
		}
		return nil
	}

	t.Run("success", func(t *testing.T) {
		t.Parallel()

		mockDriver := &mock.Driver{}
		mockDriver.NewBindingReturns(&mock.BindingStore{}, nil)

		d := NewDriver(config, dbdriver.NamedDriver[dbdriver.Driver]{Name: "sqlite", Driver: mockDriver})

		bs, err := d.NewBinding(t.Context(), "test", "param1")
		require.NoError(t, err)
		require.NotNil(t, bs)
	})

	t.Run("error from driver", func(t *testing.T) {
		t.Parallel()

		mockDriver := &mock.Driver{}
		mockDriver.NewBindingReturns(nil, errors.New("binding error"))

		d := NewDriver(config, dbdriver.NamedDriver[dbdriver.Driver]{Name: "sqlite", Driver: mockDriver})

		bs, err := d.NewBinding(t.Context(), "test")
		require.Error(t, err)
		require.Nil(t, bs)
	})
}

func TestDriver_NewSignerInfo(t *testing.T) {
	t.Parallel()

	config := &dbmock.Config{}
	config.IsSetReturns(true)
	config.UnmarshalKeyStub = func(_ string, v any) error {
		if ptr, ok := v.(*dbdriver.PersistenceType); ok {
			*ptr = "postgres"
		}
		return nil
	}

	t.Run("success", func(t *testing.T) {
		t.Parallel()

		mockDriver := &mock.Driver{}
		mockDriver.NewSignerInfoReturns(&mock.SignerInfoStore{}, nil)

		d := NewDriver(config, dbdriver.NamedDriver[dbdriver.Driver]{Name: "postgres", Driver: mockDriver})

		sis, err := d.NewSignerInfo(t.Context(), "test", "param1")
		require.NoError(t, err)
		require.NotNil(t, sis)
	})

	t.Run("error from driver", func(t *testing.T) {
		t.Parallel()

		mockDriver := &mock.Driver{}
		mockDriver.NewSignerInfoReturns(nil, errors.New("signer error"))

		d := NewDriver(config, dbdriver.NamedDriver[dbdriver.Driver]{Name: "postgres", Driver: mockDriver})

		sis, err := d.NewSignerInfo(t.Context(), "test")
		require.Error(t, err)
		require.Nil(t, sis)
	})
}

func TestDriver_NewAuditInfo(t *testing.T) {
	t.Parallel()

	config := &dbmock.Config{}
	config.IsSetReturns(true)
	config.UnmarshalKeyStub = func(_ string, v any) error {
		if ptr, ok := v.(*dbdriver.PersistenceType); ok {
			*ptr = "memory"
		}
		return nil
	}

	t.Run("success", func(t *testing.T) {
		t.Parallel()

		mockDriver := &mock.Driver{}
		mockDriver.NewAuditInfoReturns(&mock.AuditInfoStore{}, nil)

		d := NewDriver(config, dbdriver.NamedDriver[dbdriver.Driver]{Name: "memory", Driver: mockDriver})

		ais, err := d.NewAuditInfo(t.Context(), "test", "param1", "param2")
		require.NoError(t, err)
		require.NotNil(t, ais)
	})

	t.Run("error from driver", func(t *testing.T) {
		t.Parallel()

		mockDriver := &mock.Driver{}
		mockDriver.NewAuditInfoReturns(nil, errors.New("audit error"))

		d := NewDriver(config, dbdriver.NamedDriver[dbdriver.Driver]{Name: "memory", Driver: mockDriver})

		ais, err := d.NewAuditInfo(t.Context(), "test")
		require.Error(t, err)
		require.Nil(t, ais)
	})
}

func TestDriver_getDriver(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		persistence dbdriver.PersistenceName
		undefined   bool
		driverType  dbdriver.PersistenceType
		configErr   error
		registered  bool
		expectErr   bool
		errContains string
	}{
		{
			name:        "returns configured driver",
			persistence: "test-persistence",
			driverType:  "postgres",
			registered:  true,
		},
		{
			name:       "defaults to memory without persistence name and default block",
			undefined:  true,
			registered: true,
		},
		{
			name:        "error for undefined persistence",
			persistence: "test-persistence",
			undefined:   true,
			expectErr:   true,
			errContains: "persistence [test-persistence] is not defined under fsc.persistences",
		},
		{
			name:        "error for persistence without type",
			persistence: "test-persistence",
			expectErr:   true,
			errContains: "fsc.persistences.test-persistence.type is not set",
		},
		{
			name:        "error from config",
			persistence: "test-persistence",
			configErr:   errors.New("config error"),
			expectErr:   true,
			errContains: "config error",
		},
		{
			name:        "driver not registered",
			persistence: "test-persistence",
			driverType:  "unregistered",
			registered:  false,
			expectErr:   true,
			errContains: "driver unregistered not found [test-persistence], registered drivers []",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			config := &dbmock.Config{}
			config.IsSetReturns(!tt.undefined)
			if tt.configErr != nil {
				config.UnmarshalKeyReturns(tt.configErr)
			} else {
				config.UnmarshalKeyStub = func(_ string, v any) error {
					if ptr, ok := v.(*dbdriver.PersistenceType); ok {
						*ptr = tt.driverType
					}
					return nil
				}
			}

			var namedDrivers []dbdriver.NamedDriver[dbdriver.Driver]
			if tt.registered {
				mockDriver := &mock.Driver{}
				driverName := tt.driverType
				if driverName == "" {
					driverName = memory.Persistence
				}
				namedDrivers = []dbdriver.NamedDriver[dbdriver.Driver]{{Name: driverName, Driver: mockDriver}}
			}

			d := NewDriver(config, namedDrivers...)
			dr, err := d.getDriver(tt.persistence)

			if tt.expectErr {
				require.Error(t, err)
				require.Nil(t, dr)
				require.Contains(t, err.Error(), tt.errContains)
			} else {
				require.NoError(t, err)
				require.NotNil(t, dr)
			}
		})
	}
}
