/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package memory

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
)

func TestOpts(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		params []string
	}{
		{name: "no parameters", params: nil},
		{name: "with parameters", params: []string{"param1", "param2"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			opts := Opts(tc.params...)

			require.Equal(t, "file::memory:?cache=shared", opts.DataSource)
			require.False(t, opts.SkipPragmas)
			require.Equal(t, 10, opts.MaxOpenConns)
			require.Equal(t, sqlstore.DefaultMaxIdleConns, opts.MaxIdleConns)
			require.Equal(t, sqlstore.DefaultMaxIdleTime, opts.MaxIdleTime)
			require.Empty(t, opts.TablePrefix)
			require.Equal(t, tc.params, opts.TableNameParams)
		})
	}
}

func TestConfig(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		params []string
	}{
		{name: "no parameters", params: nil},
		{name: "with parameters", params: []string{"param1", "param2"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			cfg := Config(tc.params...)

			require.Equal(t, "file::memory:?cache=shared", cfg.DataSource)
			require.False(t, cfg.SkipPragmas)
			require.Equal(t, 10, cfg.MaxOpenConns)
			require.NotNil(t, cfg.MaxIdleConns)
			require.Equal(t, sqlstore.DefaultMaxIdleConns, *cfg.MaxIdleConns)
			require.NotNil(t, cfg.MaxIdleTime)
			require.Equal(t, sqlstore.DefaultMaxIdleTime, *cfg.MaxIdleTime)
			require.False(t, cfg.SkipCreateTable)
			require.Empty(t, cfg.TablePrefix)
			require.Equal(t, tc.params, cfg.TableNameParams)
		})
	}
}

func TestConfig_PointerIndependence(t *testing.T) {
	t.Parallel()

	cfg1 := Config()
	cfg2 := Config()

	require.NotSame(t, cfg1.MaxIdleConns, cfg2.MaxIdleConns)
	require.NotSame(t, cfg1.MaxIdleTime, cfg2.MaxIdleTime)

	*cfg1.MaxIdleConns = 100
	require.Equal(t, sqlstore.DefaultMaxIdleConns, *cfg2.MaxIdleConns)
}
