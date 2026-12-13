/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package multiplexed

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	vmock "github.com/hyperledger-labs/fabric-smart-client/internal/view/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/memory"
)

func TestNewDriver(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		namedDrivers  []driver.NamedDriver[driver.Driver]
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
			namedDrivers: []driver.NamedDriver[driver.Driver]{
				{Name: "postgres", Driver: &vmock.StorageDriver{}},
			},
			expectedCount: 1,
			checkDrivers: func(t *testing.T, d Driver) {
				t.Helper()
				require.Contains(t, d.drivers, driver.PersistenceType("postgres"))
			},
		},
		{
			name: "multiple named drivers",
			namedDrivers: []driver.NamedDriver[driver.Driver]{
				{Name: "postgres", Driver: &vmock.StorageDriver{}},
				{Name: "sqlite", Driver: &vmock.StorageDriver{}},
			},
			expectedCount: 2,
			checkDrivers: func(t *testing.T, d Driver) {
				t.Helper()
				require.Contains(t, d.drivers, driver.PersistenceType("postgres"))
				require.Contains(t, d.drivers, driver.PersistenceType("sqlite"))
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			config := &vmock.StorageConfig{}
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

		mockDriver := &vmock.StorageDriver{}
		mockDriver.NewKVSReturns(&vmock.KeyValueStore{}, nil)

		config := &vmock.StorageConfig{}
		config.IsSetReturns(true)
		config.UnmarshalKeyStub = func(_ string, v any) error {
			if ptr, ok := v.(*driver.PersistenceType); ok {
				*ptr = "postgres"
			}
			return nil
		}

		d := NewDriver(config, driver.NamedDriver[driver.Driver]{Name: "postgres", Driver: mockDriver})
		kvs, err := d.NewKVS(t.Context(), driver.StoreSpec{Persistence: "test-persistence"})

		require.NoError(t, err)
		require.NotNil(t, kvs)
	})

	t.Run("success with params", func(t *testing.T) {
		t.Parallel()

		mockDriver := &vmock.StorageDriver{}
		mockDriver.NewKVSReturns(&vmock.KeyValueStore{}, nil)

		config := &vmock.StorageConfig{}
		config.IsSetReturns(true)
		config.UnmarshalKeyStub = func(_ string, v any) error {
			if ptr, ok := v.(*driver.PersistenceType); ok {
				*ptr = "postgres"
			}
			return nil
		}

		d := NewDriver(config, driver.NamedDriver[driver.Driver]{Name: "postgres", Driver: mockDriver})
		kvs, err := d.NewKVS(t.Context(), driver.StoreSpec{Persistence: "test-persistence", Scope: []string{"param1", "param2"}})

		require.NoError(t, err)
		require.NotNil(t, kvs)
		require.False(t, d.FellBackToMemory())
	})

	t.Run("defaults to memory without persistence name and default block", func(t *testing.T) {
		t.Parallel()

		mockDriver := &vmock.StorageDriver{}
		mockDriver.NewKVSReturns(&vmock.KeyValueStore{}, nil)

		config := &vmock.StorageConfig{}

		d := NewDriver(config, driver.NamedDriver[driver.Driver]{Name: memory.Persistence, Driver: mockDriver})
		require.False(t, d.FellBackToMemory())
		kvs, err := d.NewKVS(t.Context(), driver.StoreSpec{})

		require.NoError(t, err)
		require.NotNil(t, kvs)
		require.True(t, d.FellBackToMemory())
	})

	t.Run("error from config", func(t *testing.T) {
		t.Parallel()

		config := &vmock.StorageConfig{}
		config.IsSetReturns(true)
		config.UnmarshalKeyReturns(errors.New("config error"))

		d := NewDriver(config)
		kvs, err := d.NewKVS(t.Context(), driver.StoreSpec{Persistence: "test-persistence"})

		require.Error(t, err)
		require.Nil(t, kvs)
		require.Contains(t, err.Error(), "config error")
	})

	t.Run("driver not found", func(t *testing.T) {
		t.Parallel()

		config := &vmock.StorageConfig{}
		config.IsSetReturns(true)
		config.UnmarshalKeyStub = func(_ string, v any) error {
			if ptr, ok := v.(*driver.PersistenceType); ok {
				*ptr = "postgres"
			}
			return nil
		}

		// Intentionally not providing any drivers
		d := NewDriver(config)
		kvs, err := d.NewKVS(t.Context(), driver.StoreSpec{Persistence: "test-persistence"})

		require.Error(t, err)
		require.Nil(t, kvs)
		require.Contains(t, err.Error(), "driver postgres not found")
	})

	t.Run("error from driver", func(t *testing.T) {
		t.Parallel()

		mockDriver := &vmock.StorageDriver{}
		mockDriver.NewKVSReturns(nil, errors.New("driver error"))

		config := &vmock.StorageConfig{}
		config.IsSetReturns(true)
		config.UnmarshalKeyStub = func(_ string, v any) error {
			if ptr, ok := v.(*driver.PersistenceType); ok {
				*ptr = "postgres"
			}
			return nil
		}

		d := NewDriver(config, driver.NamedDriver[driver.Driver]{Name: "postgres", Driver: mockDriver})
		kvs, err := d.NewKVS(t.Context(), driver.StoreSpec{Persistence: "test-persistence"})

		require.Error(t, err)
		require.Nil(t, kvs)
		require.Contains(t, err.Error(), "driver error")
	})
}

func TestDriver_NewBinding(t *testing.T) {
	t.Parallel()

	mockDriver := &vmock.StorageDriver{}
	mockDriver.NewBindingReturns(&vmock.BindingStore{}, nil)

	config := &vmock.StorageConfig{}
	config.IsSetReturns(true)
	config.UnmarshalKeyStub = func(_ string, v any) error {
		if ptr, ok := v.(*driver.PersistenceType); ok {
			*ptr = "sqlite"
		}
		return nil
	}

	t.Run("success", func(t *testing.T) {
		t.Parallel()

		mockDriver := &vmock.StorageDriver{}
		mockDriver.NewBindingReturns(&vmock.BindingStore{}, nil)

		d := NewDriver(config, driver.NamedDriver[driver.Driver]{Name: "sqlite", Driver: mockDriver})

		bs, err := d.NewBinding(t.Context(), driver.StoreSpec{Persistence: "test", Scope: []string{"param1"}})
		require.NoError(t, err)
		require.NotNil(t, bs)
	})

	t.Run("error from driver", func(t *testing.T) {
		t.Parallel()

		mockDriver := &vmock.StorageDriver{}
		mockDriver.NewBindingReturns(nil, errors.New("binding error"))

		d := NewDriver(config, driver.NamedDriver[driver.Driver]{Name: "sqlite", Driver: mockDriver})

		bs, err := d.NewBinding(t.Context(), driver.StoreSpec{Persistence: "test"})
		require.Error(t, err)
		require.Nil(t, bs)
	})
}

func TestDriver_NewSignerInfo(t *testing.T) {
	t.Parallel()

	config := &vmock.StorageConfig{}
	config.IsSetReturns(true)
	config.UnmarshalKeyStub = func(_ string, v any) error {
		if ptr, ok := v.(*driver.PersistenceType); ok {
			*ptr = "postgres"
		}
		return nil
	}

	t.Run("success", func(t *testing.T) {
		t.Parallel()

		mockDriver := &vmock.StorageDriver{}
		mockDriver.NewSignerInfoReturns(&vmock.SignerInfoStore{}, nil)

		d := NewDriver(config, driver.NamedDriver[driver.Driver]{Name: "postgres", Driver: mockDriver})

		sis, err := d.NewSignerInfo(t.Context(), driver.StoreSpec{Persistence: "test", Scope: []string{"param1"}})
		require.NoError(t, err)
		require.NotNil(t, sis)
	})

	t.Run("error from driver", func(t *testing.T) {
		t.Parallel()

		mockDriver := &vmock.StorageDriver{}
		mockDriver.NewSignerInfoReturns(nil, errors.New("signer error"))

		d := NewDriver(config, driver.NamedDriver[driver.Driver]{Name: "postgres", Driver: mockDriver})

		sis, err := d.NewSignerInfo(t.Context(), driver.StoreSpec{Persistence: "test"})
		require.Error(t, err)
		require.Nil(t, sis)
	})
}

func TestDriver_NewAuditInfo(t *testing.T) {
	t.Parallel()

	config := &vmock.StorageConfig{}
	config.IsSetReturns(true)
	config.UnmarshalKeyStub = func(_ string, v any) error {
		if ptr, ok := v.(*driver.PersistenceType); ok {
			*ptr = "memory"
		}
		return nil
	}

	t.Run("success", func(t *testing.T) {
		t.Parallel()

		mockDriver := &vmock.StorageDriver{}
		mockDriver.NewAuditInfoReturns(&vmock.AuditInfoStore{}, nil)

		d := NewDriver(config, driver.NamedDriver[driver.Driver]{Name: "memory", Driver: mockDriver})

		ais, err := d.NewAuditInfo(t.Context(), driver.StoreSpec{Persistence: "test", Scope: []string{"param1", "param2"}})
		require.NoError(t, err)
		require.NotNil(t, ais)
	})

	t.Run("error from driver", func(t *testing.T) {
		t.Parallel()

		mockDriver := &vmock.StorageDriver{}
		mockDriver.NewAuditInfoReturns(nil, errors.New("audit error"))

		d := NewDriver(config, driver.NamedDriver[driver.Driver]{Name: "memory", Driver: mockDriver})

		ais, err := d.NewAuditInfo(t.Context(), driver.StoreSpec{Persistence: "test"})
		require.Error(t, err)
		require.Nil(t, ais)
	})
}

func TestDriver_getDriver(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		persistence driver.PersistenceName
		undefined   bool
		driverType  driver.PersistenceType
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

			config := &vmock.StorageConfig{}
			config.IsSetReturns(!tt.undefined)
			if tt.configErr != nil {
				config.UnmarshalKeyReturns(tt.configErr)
			} else {
				config.UnmarshalKeyStub = func(_ string, v any) error {
					if ptr, ok := v.(*driver.PersistenceType); ok {
						*ptr = tt.driverType
					}
					return nil
				}
			}

			var namedDrivers []driver.NamedDriver[driver.Driver]
			if tt.registered {
				mockDriver := &vmock.StorageDriver{}
				driverName := tt.driverType
				if driverName == "" {
					driverName = memory.Persistence
				}
				namedDrivers = []driver.NamedDriver[driver.Driver]{{Name: driverName, Driver: mockDriver}}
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
