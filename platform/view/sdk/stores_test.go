/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/config/configtest"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/connstate"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/disabled"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/kvs"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/memory"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/multiplexed"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/migrate"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/sqlite"
)

// The view module's Init registers a store opener that calls every entry of the group,
// including one a wrapping SDK provided before installing the view SDK, and returns its error.
func TestStoreOpenerReachesEntriesProvidedBeforeInstall(t *testing.T) {
	t.Parallel()

	for _, want := range []error{nil, errors.New("open failed")} {
		c := dig.New()
		r := mockRegistry(t)
		NewBase(c, r)
		var opened int
		require.NoError(t, c.Provide(func() StoreOpenerEntry {
			return StoreOpenerEntry{Opener: StoreOpenerFunc(func(context.Context) error { opened++; return want })}
		}))
		require.NoError(t, c.Invoke(registerStoreOpeners))

		s, err := r.GetService(new(driver.StoreOpener))
		require.NoError(t, err)
		err = s.(driver.StoreOpener).OpenStores(t.Context())
		if want == nil {
			require.NoError(t, err)
		} else {
			require.ErrorIs(t, err, want)
		}
		require.Equal(t, 1, opened)
	}
}

// blockingStore has one step that blocks until release is closed.
type blockingStore struct{ running, release chan struct{} }

func (blockingStore) StoreName() string                  { return "readyz_block" }
func (blockingStore) CreateSchema(context.Context) error { return nil }
func (s blockingStore) Steps() []migrate.Step {
	return []migrate.Step{{Version: 1, Name: "block", Go: func(context.Context, migrate.Execer) error {
		close(s.running)
		<-s.release
		return nil
	}}}
}

// /readyz answers 503 with reason "migrating" while a store runs schema steps,
// and the gate stops reporting once the migration returns. Not parallel: Go
// runs it before the parallel tests, so no other store migrates meanwhile.
func TestReadyzMigrating(t *testing.T) { //nolint:paralleltest // reads package-level migration state
	db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "m.db"))
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	ws := &recordingWebServer{}
	mountHealth(ws, connstate.NewMetrics(&disabled.Provider{}), nil)
	get := func() (int, string) {
		rec := httptest.NewRecorder()
		ws.handlers["/readyz"].ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
		return rec.Code, rec.Body.String()
	}

	s := blockingStore{running: make(chan struct{}), release: make(chan struct{})}
	done := make(chan error, 1)
	go func() { done <- migrate.Migrate(t.Context(), db, migrate.SQLite, "", s) }()
	<-s.running
	code, body := get()
	require.Equal(t, http.StatusServiceUnavailable, code)
	require.JSONEq(t, `{"status":"not ready","reason":"migrating"}`, body)

	close(s.release)
	require.NoError(t, <-done)
	code, _ = get()
	require.Equal(t, http.StatusOK, code)
}

// storeOpeners calls every opener even if one fails, and joins their errors.
func TestStoreOpenersReportEveryStore(t *testing.T) {
	t.Parallel()
	c := dig.New()
	calls := 0
	for _, err := range []error{migrate.ErrPending, migrate.ErrSchemaTooNew} {
		require.NoError(t, c.Provide(func() StoreOpenerEntry {
			return StoreOpenerEntry{Opener: StoreOpenerFunc(func(context.Context) error { calls++; return err })}
		}))
	}
	err := storeOpenersIn(t, c).OpenStores(t.Context())
	require.Equal(t, 2, calls)
	require.ErrorIs(t, err, migrate.ErrPending)
	require.ErrorIs(t, err, migrate.ErrSchemaTooNew)
}

// storeOpenersIn returns the entries of the group in c.
func storeOpenersIn(t *testing.T, c *dig.Container) (s storeOpeners) {
	t.Helper()
	require.NoError(t, c.Invoke(func(in struct {
		dig.In
		Openers []driver.StoreOpener `group:"fsc-store-openers"`
	},
	) {
		s = in.Openers
	}))
	return s
}

// A view store that fails to open in Init does not fail Init: it is provided with its error, so
// the services that need it and the store opener, which node migrate calls, report that error,
// and the other stores still open.
func TestProvideViewStoresKeepsTheOpenError(t *testing.T) {
	t.Parallel()
	cs := configtest.ServiceFrom(t, `
fsc:
  kvs:
    cache:
      size: -5
`)
	c := dig.New()
	require.NoError(t, c.Provide(func() driver.ConfigService { return cs }))
	require.NoError(t, c.Provide(func() vstore.Config { return cs }))
	require.NoError(t, c.Provide(func() multiplexed.Driver {
		return multiplexed.NewDriver(cs, memory.NewNamedDriver(sqlite.NewDBProvider()))
	}))

	require.NoError(t, provideViewStores(t.Context(), c))

	require.ErrorContains(t, c.Invoke(func(*kvs.KVS) {}), "invalid cache size configuration")
	require.NoError(t, c.Invoke(func(vstore.BindingStore) {}))
	err := newViewStoreOpener(c).Opener.OpenStores(t.Context())
	require.ErrorContains(t, err, "invalid cache size configuration")
}
