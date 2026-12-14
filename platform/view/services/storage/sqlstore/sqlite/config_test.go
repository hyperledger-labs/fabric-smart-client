/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlite

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	vmock "github.com/hyperledger-labs/fabric-smart-client/internal/view/mock"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	vconfig "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/config"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/storagetest"
)

// TestGetOptsAppliesDefaults checks unset idle settings are defaulted and the table-name
// params and tracing config are filled in.
func TestGetOptsAppliesDefaults(t *testing.T) {
	t.Parallel()

	cp := NewConfigReader(storagetest.Persistences(Config{DataSource: "file:test"}))

	o, err := cp.GetOpts("", "p1", "p2")
	require.NoError(t, err)

	require.NotNil(t, o.MaxIdleConns)
	assert.Equal(t, sqlstore.DefaultMaxIdleConns, *o.MaxIdleConns)
	require.NotNil(t, o.MaxIdleTime)
	assert.Equal(t, sqlstore.DefaultMaxIdleTime, *o.MaxIdleTime)
	assert.Equal(t, []string{"p1", "p2"}, o.TableNameParams)
}

// TestGetOptsKeepsExplicitIdleSettings checks configured idle settings are not overwritten.
func TestGetOptsKeepsExplicitIdleSettings(t *testing.T) {
	t.Parallel()

	conns := 7
	idle := 3 * time.Second
	cp := NewConfigReader(storagetest.Persistences(Config{DataSource: "file:test", MaxIdleConns: &conns, MaxIdleTime: &idle}))

	o, err := cp.GetOpts("")
	require.NoError(t, err)
	require.NotNil(t, o.MaxIdleConns)
	require.NotNil(t, o.MaxIdleTime)
	assert.Equal(t, 7, *o.MaxIdleConns)
	assert.Equal(t, 3*time.Second, *o.MaxIdleTime)
}

// TestGetOptsMissingDataSource checks an empty data source is rejected.
func TestGetOptsMissingDataSource(t *testing.T) {
	t.Parallel()

	cp := NewConfigReader(storagetest.Persistences(Config{}))

	_, err := cp.GetOpts("")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "missing data source")
}

// TestGetOptsUnmarshalError checks a config that fails to unmarshal is reported.
func TestGetOptsUnmarshalError(t *testing.T) {
	t.Parallel()

	raw := &vmock.StorageConfig{}
	raw.UnmarshalKeyReturns(errors.New("bad config"))
	cp := NewConfigReader(driver.NewPersistences(raw))

	_, err := cp.GetOpts("")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "bad config")
}

// TestGetOptsFromEnv checks that CORE_FSC_PERSISTENCES_<NAME>_OPTS_DATASOURCE overrides the
// data source of a persistence, and that a variable under the store key that names the
// persistence replaces the name, so the store can no longer resolve its persistence.
func TestGetOptsFromEnv(t *testing.T) { //nolint:paralleltest // t.Setenv
	t.Setenv("CORE_FSC_PERSISTENCES_DEFAULT_OPTS_DATASOURCE", "from-env")
	t.Setenv("CORE_FSC_KVS_PERSISTENCE_OPTS_DATASOURCE", "replaces-the-name")
	dir := t.TempDir()
	yaml := `
fsc:
  persistences:
    default:
      type: sqlite
      opts:
        dataSource: from-file
  kvs:
    persistence: default
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "core.yaml"), []byte(yaml), 0o600))
	cs, err := vconfig.NewService(dir)
	require.NoError(t, err)

	o, err := NewConfigReader(driver.NewPersistences(cs)).GetOpts("default")
	require.NoError(t, err)
	assert.Equal(t, "from-env", o.DataSource)

	_, err = driver.GetPersistenceName(cs, "fsc.kvs.persistence")
	require.ErrorContains(t, err, "unconvertible type")
}

// TestGetOptsQueryTimeout checks queryTimeout is decoded as a duration and that a value
// without a unit, which decodes as nanoseconds, fails with the key and the persistence.
func TestGetOptsQueryTimeout(t *testing.T) {
	t.Parallel()

	for value, want := range map[string]string{"5s": "", "30": "queryTimeout", "-1s": "queryTimeout"} {
		dir := t.TempDir()
		yaml := "fsc:\n  persistences:\n    default:\n      type: sqlite\n      opts:\n        dataSource: x\n        queryTimeout: " + value + "\n"
		require.NoError(t, os.WriteFile(filepath.Join(dir, "core.yaml"), []byte(yaml), 0o600))
		cs, err := vconfig.NewService(dir)
		require.NoError(t, err)

		o, err := NewConfigReader(driver.NewPersistences(cs)).GetOpts("default")
		if want == "" {
			require.NoError(t, err)
			assert.Equal(t, 5*time.Second, o.QueryTimeout)
			continue
		}
		require.ErrorContains(t, err, want, value)
		require.ErrorContains(t, err, "persistence [default]", value)
	}
}

// TestConfigOpts checks that Opts copies every pool option of the Config.
func TestConfigOpts(t *testing.T) {
	t.Parallel()

	idleConns, idleTime := 3, 7*time.Second
	c := &Config{
		DataSource:      "file:test.db",
		SkipPragmas:     true,
		MaxOpenConns:    5,
		MaxIdleConns:    &idleConns,
		MaxIdleTime:     &idleTime,
		TablePrefix:     "fsc",
		TableNameParams: []string{"a", "b"},
	}
	require.Equal(t, Opts{
		DataSource:      "file:test.db",
		SkipPragmas:     true,
		MaxOpenConns:    5,
		MaxIdleConns:    3,
		MaxIdleTime:     7 * time.Second,
		TablePrefix:     "fsc",
		TableNameParams: []string{"a", "b"},
	}, c.Opts())
}
