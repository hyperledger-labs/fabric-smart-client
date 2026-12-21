/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package postgrestest starts Postgres containers for tests: one per test package, shared
// through [NewTestDB], or one of a test's own through [StartPostgres]. Production code must not
// import it, as it links the Docker client.
//
// The integration harness uses it too: integration/nwo/fsc starts the Postgres containers of
// a topology with it, and the faultrecovery and mixedversion topologies configure their
// databases through [ContainerConfig]. That is why the package lives in the root module and the
// root module requires the Docker client.
package postgrestest

import (
	"bufio"
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/containerd/errdefs"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	dcli "github.com/moby/moby/client"
	_ "modernc.org/sqlite"

	"github.com/hyperledger-labs/fabric-smart-client/internal/tlsgen"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
)

const (
	// defaultImage is the image `make pull-images-database` pulls, at the Makefile's
	// POSTGRES_VERSION (TestImagePins in integration/nwo checks they match), under its fully
	// qualified name, which Docker and Podman both run from the local image.
	defaultImage         = "docker.io/library/postgres:18.7-alpine"
	defaultContainerName = "" // we let the container runtime select a name
	defaultDBName        = "fsc-postgres"
	defaultUser          = "pgx_md5"
	defaultPass          = "example"
	defaultHost          = "localhost"
	defaultPort          = "0" // we let the container runtime select a port
	defaultTimeout       = 30 * time.Second
)

// Logger receives the log lines of the Postgres container that StartPostgres starts.
type Logger interface {
	Debugf(format string, args ...any)
	Errorf(format string, args ...any)
}

// ContainerConfig contains the configuration data about a postgres container.
type ContainerConfig struct {
	Image     string
	Container string
	*DBConfig
	Binds []string
}

// DBConfig contains the configuration data about a postgres database.
type DBConfig struct {
	DBName string
	User   string
	Pass   string
	Host   string
	Port   string
}

// DataSource returns the contents of the DBConfig as data source string.
func (c *DBConfig) DataSource() string {
	return fmt.Sprintf("host=%s port=%s user=%s password=%s dbname=%s sslmode=disable", c.Host, c.Port, c.User, c.Pass, c.DBName)
}

// DefaultConfig returns a Postgres container configuration. The configuration entries can be set via option parameters.
// Its image is the Postgres image FSC tests against, under its fully qualified name; [StartPostgres] does not pull it.
func DefaultConfig(opts ...Option) *ContainerConfig {
	cfg := &ContainerConfig{
		Image:     defaultImage,
		Container: defaultContainerName,
		DBConfig: &DBConfig{
			DBName: defaultDBName,
			User:   defaultUser,
			Pass:   defaultPass,
			Host:   defaultHost,
			Port:   defaultPort,
		},
	}

	for _, opt := range opts {
		opt(cfg)
	}

	return cfg
}

// Option sets a field of a [ContainerConfig].
type Option func(*ContainerConfig)

// WithPort sets the Postgres port.
func WithPort(port string) Option {
	return func(c *ContainerConfig) {
		c.Port = port
	}
}

// WithHost sets the Postgres host.
func WithHost(host string) Option {
	return func(c *ContainerConfig) {
		c.Host = host
	}
}

// WithUser sets the Postgres user.
func WithUser(user string) Option {
	return func(c *ContainerConfig) {
		c.User = user
	}
}

// WithPassword sets the Postgres password.
func WithPassword(pw string) Option {
	return func(c *ContainerConfig) {
		c.Pass = pw
	}
}

// WithDBName sets the Postgres dbname.
func WithDBName(name string) Option {
	return func(c *ContainerConfig) {
		c.DBName = name
	}
}

// WithContainerName sets the container name.
func WithContainerName(name string) Option {
	return func(c *ContainerConfig) {
		c.Container = name
	}
}

// WithContainerImage sets the container image.
func WithContainerImage(name string) Option {
	return func(c *ContainerConfig) {
		c.Image = name
	}
}

// WithBinds sets the Docker container binds.
func WithBinds(binds ...string) Option {
	return func(c *ContainerConfig) {
		c.Binds = append(c.Binds, binds...)
	}
}

// tlsInitScript turns on TLS in a Postgres container, using the server key pair that EnableTLS
// mounts at /tmp/certs. Postgres runs it once, when it initializes the database.
const tlsInitScript = `#!/bin/bash
cp /tmp/certs/server.key /var/lib/postgresql/server.key
cp /tmp/certs/server.crt /var/lib/postgresql/server.crt
chmod 0600 /var/lib/postgresql/server.key
echo "ssl = on" >> "$PGDATA/postgresql.conf"
echo "ssl_cert_file = '/var/lib/postgresql/server.crt'" >> "$PGDATA/postgresql.conf"
echo "ssl_key_file = '/var/lib/postgresql/server.key'" >> "$PGDATA/postgresql.conf"
`

// EnableTLS makes the container c serve TLS. It writes a new CA, a server key pair for
// c.Host signed by it, and an init script into dir, and binds them into c. It returns the
// path of the CA certificate a client verifies the server with. dir must stay in place until
// the container has started. Plaintext connections keep working, as Postgres accepts both.
func EnableTLS(c *ContainerConfig, dir string) (caPath string, err error) {
	ca, err := tlsgen.NewCA()
	if err != nil {
		return "", errors.Wrap(err, "failed to create CA")
	}
	serverKeyPair, err := ca.NewServerCertKeyPair(c.Host)
	if err != nil {
		return "", errors.Wrap(err, "failed to create server key pair")
	}

	scriptPath := filepath.Join(dir, "init-ssl.sh")
	caPath = filepath.Join(dir, "ca.crt")
	files := []struct {
		path string
		data []byte
		perm os.FileMode
	}{
		{filepath.Join(dir, "server.crt"), serverKeyPair.Cert, 0o644},
		{filepath.Join(dir, "server.key"), serverKeyPair.Key, 0o644},
		{scriptPath, []byte(tlsInitScript), 0o755},
		{caPath, ca.CertBytes(), 0o644},
	}
	for _, f := range files {
		if err := os.WriteFile(f.path, f.data, f.perm); err != nil {
			return "", errors.Wrapf(err, "failed to write %s", f.path)
		}
	}

	WithBinds(
		filepath.ToSlash(dir)+":/tmp/certs:ro",
		filepath.ToSlash(scriptPath)+":/docker-entrypoint-initdb.d/init-ssl.sh:ro",
	)(c)
	return caPath, nil
}

// ConfigFromEnv returns a Postgres container configuration based environment variables.
func ConfigFromEnv() *ContainerConfig {
	return DefaultConfig(
		WithContainerImage(getEnv("POSTGRES_IMAGE", defaultImage)),
		WithContainerName(getEnv("POSTGRES_CONTAINER", defaultContainerName)),
		WithDBName(getEnv("POSTGRES_DB", defaultDBName)),
		WithUser(getEnv("POSTGRES_USER", defaultUser)),
		WithPassword(getEnv("POSTGRES_PASSWORD", defaultPass)),
		WithHost(getEnv("POSTGRES_HOST", defaultHost)),
		WithPort(getEnv("POSTGRES_PORT", defaultPort)),
	)
}

// ConfigFromDataSource returns a Postgres container configuration based on a given postgres connection string,
// with the image of [DefaultConfig].
func ConfigFromDataSource(s string) (*ContainerConfig, error) {
	cfg := make(map[string]string, 6)
	for prop := range strings.SplitSeq(s, " ") {
		pair := strings.Split(prop, "=")
		k, v := pair[0], pair[1]
		cfg[k] = v
	}

	c := &DBConfig{
		DBName: cfg["dbname"],
		User:   cfg["user"],
		Pass:   cfg["password"],
		Host:   cfg["host"],
		Port:   cfg["port"],
	}
	if len(c.DBName) == 0 || len(c.Port) == 0 || len(c.Pass) == 0 || len(c.User) == 0 {
		return nil, errors.Errorf("incomplete datasource: %s", s)
	}

	return &ContainerConfig{
		Image:     defaultImage,
		Container: c.DBName,
		DBConfig:  c,
	}, nil
}

// StartPostgres spawns a Postgres container with the given ContainerConfig and Logger.
// It returns a function to terminate and cleanup the spawned Postgres container, a datasource string that
// allows to connect to the database. If an error occurs, the closeF is nil and the datasource string is empty.
// StartPostgres pulls no image: c.Image must already be present in the local container runtime.
//
// A test that only needs empty tables uses [NewTestDB] instead, which gives it a database of
// its own on a container its package shares. StartPostgres is for a test that needs a server
// of its own: one bound to files or certificates, started late or on a chosen port, stopped,
// restarted or reconfigured, and for the fixtures.
func StartPostgres(ctx context.Context, c *ContainerConfig, logger Logger) (func(), string, error) {
	if c == nil {
		return nil, "", errors.New("container config is nil")
	}

	cli, err := dcli.New(dcli.FromEnv)
	if err != nil {
		return nil, "", errors.Wrap(err, "can't get docker client")
	}

	// define postgres port inside the container
	postgresPort := network.MustParsePort("5432/tcp")

	containerCfg := &container.Config{
		Image: c.Image,
		// note that if c.Container is empty, the container runtime picks the container name (aka hostname)
		Hostname: c.Container,
		Tty:      false,
		Env: []string{
			"POSTGRES_DB=" + c.DBName,
			"POSTGRES_USER=" + c.User,
			"POSTGRES_PASSWORD=" + c.Pass,
		},
		ExposedPorts: network.PortSet{
			// we use the default postgres port
			postgresPort: struct{}{},
		},
		Healthcheck: &container.HealthConfig{
			Test:     []string{"CMD-SHELL", fmt.Sprintf("pg_isready -U %s -d %s", c.User, c.DBName)},
			Interval: time.Second,
			Timeout:  defaultTimeout,
			Retries:  10,
			// Failed checks during initdb must not count: on a loaded runner initdb
			// can outlast Retries*Interval and mark the container unhealthy even
			// though Postgres comes up a moment later. StartPeriod covers that
			// window; waitUntilHealth still bounds the wait with defaultTimeout.
			StartPeriod: defaultTimeout,
			// During StartPeriod Docker probes every StartInterval (default 5s).
			// Probe sooner so a ready container is not held for that floor.
			StartInterval: 250 * time.Millisecond,
		},
	}

	// define postgres port exposed by the container
	hostCfg := &container.HostConfig{
		Binds: c.Binds,
		PortBindings: network.PortMap{
			postgresPort: []network.PortBinding{
				{
					HostIP:   netip.MustParseAddr("127.0.0.1"),
					HostPort: c.Port, // if c.Port is empty or 0, the container runtime selects a free port
				},
			},
		},
	}

	resp, err := cli.ContainerCreate(ctx, dcli.ContainerCreateOptions{
		Name:       c.Container,
		Config:     containerCfg,
		HostConfig: hostCfg,
	})
	if err != nil {
		return nil, "", errors.Wrap(err, "can't create postgres container")
	}

	// define our close function that is returned to the caller
	closeFunc := func() { //nolint:contextcheck // documented below: a fresh context is used deliberately since the provided ctx may already be cancelled by the time t.Cleanup runs this
		// we use a fresh context here as the provided ctx may be canceled already.
		// this is particularly the case if ctx is provided by a test harness and closeFunc is called via t.Cleanup.
		cctx := context.Background()
		_, _ = cli.ContainerRemove(cctx, resp.ID, dcli.ContainerRemoveOptions{RemoveVolumes: true, Force: true})
		_ = waitUntilContainerRemoved(cctx, cli, resp.ID, defaultTimeout)
	}

	if _, err := cli.ContainerStart(ctx, resp.ID, dcli.ContainerStartOptions{}); err != nil {
		closeFunc()
		return nil, "", errors.Wrap(err, "can't start postgres container")
	}

	// read the actual exposed postgres port
	hostPort, err := getPostgresPort(ctx, cli, resp.ID)
	if err != nil {
		closeFunc()
		return nil, "", err
	}
	c.Port = hostPort

	// if a logger is provided, we kick of a logger goroutine that scans the container logs
	// and writes them into the logger
	startContainerLogger(ctx, cli, resp.ID, logger)

	// wait until healthy
	if err := waitUntilHealth(ctx, cli, resp.ID, defaultTimeout); err != nil {
		closeFunc()
		return nil, "", err
	}

	// wait until we can actually connect to the database
	if err := waitUntilPing(ctx, c.DataSource(), defaultTimeout); err != nil {
		closeFunc()
		return nil, "", err
	}

	return closeFunc, c.DataSource(), nil
}

// startContainerLogger forwards each line the container writes to stderr, where Postgres
// logs, to logger at Debug, until the container stops or a line is longer than 64 KiB.
// It does nothing if logger is nil. If the logs can't be read, it logs that at Error.
func startContainerLogger(ctx context.Context, cli dcli.APIClient, containerID string, logger Logger) {
	if logger == nil {
		return
	}

	go func() {
		reader, err := cli.ContainerLogs(ctx, containerID, dcli.ContainerLogsOptions{
			ShowStderr: true,
			Follow:     true,
		})
		if err != nil {
			logger.Errorf("can't show logs for container %s: %v", containerID, err)
			return
		}
		defer func() { _ = reader.Close() }()

		// The container has no TTY, so Docker prefixes each chunk of its output with a
		// header; StdCopy strips them.
		pr, pw := io.Pipe()
		defer func() { _ = pr.Close() }() // unblocks StdCopy if the scanner stops early
		go func() {
			_, err := stdcopy.StdCopy(io.Discard, pw, reader)
			_ = pw.CloseWithError(err)
		}()
		scanner := bufio.NewScanner(pr)
		for scanner.Scan() {
			logger.Debugf("%s", scanner.Text())
		}
	}()
}

func waitUntilHealth(ctx context.Context, cli dcli.APIClient, containerID string, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	for {
		inspect, err := cli.ContainerInspect(ctx, containerID, dcli.ContainerInspectOptions{})
		if err != nil {
			return errors.Wrap(err, "inspect failed")
		}

		if inspect.Container.State.Health == nil {
			return errors.Errorf("no healthcheck defined in container %s", containerID)
		}

		switch inspect.Container.State.Health.Status {
		case container.Healthy:
			// yeah - our postgres container is ready
			return nil
		case container.Unhealthy:
			// :(
			return errors.Errorf("container %s unhealthy", containerID)
		default:
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// waitUntilPing waits until the database at the given data source is ready to respond to a ping.
func waitUntilPing(ctx context.Context, dataSource string, timeout time.Duration) error {
	db, err := sql.Open("pgx", dataSource)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	for {
		if err := db.PingContext(ctx); err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func waitUntilContainerRemoved(ctx context.Context, cli dcli.APIClient, containerID string, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	for {
		_, err := cli.ContainerInspect(ctx, containerID, dcli.ContainerInspectOptions{})
		if err != nil {
			// When the container is truly gone, Docker returns an error
			if errdefs.IsNotFound(err) {
				return nil // confirmed removed
			}
			return err // any other error is unexpected
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func getPostgresPort(ctx context.Context, cli dcli.APIClient, containerID string) (string, error) {
	inspection, err := cli.ContainerInspect(ctx, containerID, dcli.ContainerInspectOptions{})
	if err != nil {
		return "", err
	}

	// Look for the exposed port 5432/tcp
	portBindings := inspection.Container.NetworkSettings.Ports[network.MustParsePort("5432/tcp")]
	if len(portBindings) == 0 {
		return "", errors.New("port 5432 not mapped")
	}

	return portBindings[0].HostPort, nil
}

func getEnv(key, fallback string) string {
	return cmp.Or(os.Getenv(key), fallback)
}

// shared is the Postgres container of a test package, which NewTestDB starts on its first
// call and RunTests removes after the package's tests.
var shared struct {
	mu        sync.Mutex
	running   bool // RunTests is running the package's tests
	started   bool
	err       error
	terminate func()
	server    *DBConfig
	admin     *sql.DB
}

var testDBs atomic.Uint64

// RunTests runs m and then removes the Postgres container that [NewTestDB] started, if it
// started one, and returns m's exit code. A package whose tests call NewTestDB calls it from
// its TestMain:
//
//	func TestMain(m *testing.M) { os.Exit(postgrestest.RunTests(m)) }
func RunTests(m *testing.M) int {
	shared.mu.Lock()
	shared.running = true
	shared.mu.Unlock()

	code := m.Run()

	shared.mu.Lock()
	defer shared.mu.Unlock()
	if shared.admin != nil {
		_ = shared.admin.Close()
	}
	if shared.terminate != nil {
		shared.terminate()
	}
	return code
}

// NewTestDB returns the data source of a new, empty database on the package's shared
// Postgres container, configured by [ConfigFromEnv], and drops the database when tb finishes.
// The first call starts the container; it fails tb when the package's TestMain does not run
// its tests through [RunTests], which removes the container.
//
// Tables, schema_versions and advisory locks are separate per database. Roles are not: a test
// that creates one gives it a name no other test of the package uses, and a query on
// pg_stat_activity filters on datname = current_database().
func NewTestDB(tb testing.TB) string {
	tb.Helper()
	server, admin := sharedServer(tb)
	name := fmt.Sprintf("test_%d", testDBs.Add(1))
	if _, err := admin.ExecContext(tb.Context(), "CREATE DATABASE "+name); err != nil {
		tb.Fatalf("creating test database [%s]: %v", name, err)
	}
	tb.Cleanup(func() {
		//nolint:contextcheck // tb's context is done when its cleanups run
		if _, err := admin.ExecContext(context.Background(), "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
			tb.Errorf("dropping test database [%s]: %v", name, err)
		}
	})
	db := *server
	db.DBName = name
	return db.DataSource()
}

// sharedServer returns the configuration of the package's shared container and a connection
// to its default database, starting the container on the first call.
func sharedServer(tb testing.TB) (*DBConfig, *sql.DB) {
	tb.Helper()
	shared.mu.Lock()
	defer shared.mu.Unlock()
	if !shared.running {
		tb.Fatal("postgrestest.NewTestDB needs the package's TestMain to run its tests with postgrestest.RunTests")
	}
	if !shared.started {
		shared.started = true
		shared.err = startShared()
	}
	if shared.err != nil {
		tb.Fatalf("starting the shared Postgres container: %v", shared.err)
	}
	return shared.server, shared.admin
}

func startShared() error {
	c := ConfigFromEnv()
	// The container outlives the test that starts it, so its start takes no test's context.
	terminate, ds, err := StartPostgres(context.Background(), c, nil)
	if err != nil {
		return err
	}
	admin, err := sql.Open("pgx", ds)
	if err != nil {
		terminate()
		return errors.Wrap(err, "opening the shared container's default database")
	}
	shared.terminate, shared.server, shared.admin = terminate, c.DBConfig, admin
	return nil
}
