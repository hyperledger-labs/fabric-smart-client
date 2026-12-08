/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package config

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	koanfyaml "github.com/knadh/koanf/parsers/yaml"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
)

type Opts struct {
	// Source has on purpose a different name from what we expect in the configuration file as signaled by the yaml tag.
	Source       string `yaml:"dataSource"`
	SkipPragmas  bool
	MaxOpenConns int
}

func TestReadFile(t *testing.T) {
	t.Parallel()

	p, err := NewProvider("./testdata")
	require.NoError(t, err)
	testBasics(t, p)
	testMerge(t, p)
}

func TestProvideFromRaw(t *testing.T) {
	t.Parallel()

	p, err := NewProvider("./testdata")
	require.NoError(t, err)

	// read content of ./testdata/core.yaml
	raw, err := os.ReadFile("./testdata/core.yaml")
	require.NoError(t, err)
	newProvider, err := p.ProvideFromRaw(raw)
	require.NoError(t, err)
	require.NoError(t, newProvider.SetConfigPath("./testdata/core.yaml"))

	// newProvider should pass the same tests as p
	testBasics(t, newProvider)
	testMerge(t, newProvider)
}

func TestEnvSubstitution(t *testing.T) { //nolint:paralleltest // t.Setenv
	t.Setenv("CORE_FSC_PERSISTENCES_MYDB_OPTS_DATASOURCE", "new data source")
	t.Setenv("CORE_STR", "new=string=with=characters.\\AND.CAPS")
	t.Setenv("CORE_NUMBER", "10")
	t.Setenv("CORE_DURATION", "10s")
	t.Setenv("CORE_PATH_RELATIVE", "newfile.name")
	t.Setenv("CORE_PATH_ABSOLUTE", "") // empty env vars are disregarded
	t.Setenv("CORE_NON_EXISTENT_KEY", "new")
	t.Setenv("CORE_NESTED_KEYS", "should not be able to replace for string")
	t.Setenv("CORE_CORE_ISFINE", "yes")
	t.Setenv("COREPACK_ENABLE_AUTO_PIN", "0")

	p, err := NewProvider("./testdata")
	require.NoError(t, err)

	path, _ := filepath.Abs("testdata/newfile.name")
	assert.Equal(t, "new=string=with=characters.\\AND.CAPS", p.GetString("str"))
	assert.Equal(t, 10, p.GetInt("number"))
	assert.Equal(t, 10*time.Second, p.GetDuration("duration"))
	assert.Equal(t, path, p.GetPath("path.relative"))
	assert.Equal(t, "/absolute/path/file.name", p.GetPath("path.absolute"))

	assert.Equal(t, "new data source", p.GetString("fsc.persistences.mydb.opts.datasource"))

	var db Opts
	assert.Equal(t, "sqlite", p.GetString("fsc.persistences.mydb.type"))

	err = p.UnmarshalKey("fsc.persistences.mydb.opts", &db)
	require.NoError(t, err)
	assert.Equal(t, "new data source", db.Source)
	assert.True(t, db.SkipPragmas)
	assert.Equal(t, 0, db.MaxOpenConns)
	err = p.UnmarshalKey("FSC.PerSistEnces.MyDb.opTs", &db)
	require.NoError(t, err)
	assert.Equal(t, "new data source", db.Source)
	assert.True(t, db.SkipPragmas)
	assert.Equal(t, 0, db.MaxOpenConns)

	// ensure other keys higher up the tree are not removed
	assert.True(t, p.GetBool("fsc.kvs.keyexists"))
	var c map[string]any
	err = p.UnmarshalKey("fsc.kvs", &c)
	require.NoError(t, err)
	require.NotNil(t, c["keyexists"])
	assert.True(t, c["keyexists"].(bool))

	assert.Equal(t, "new", p.GetString("non.existent.key"))
	assert.Equal(t, 1, p.GetInt("nested.keys.one"))
	assert.Equal(t, "yes", p.GetString("core.isFine"))
	assert.NotContains(t, p.Backend.Keys(), "corepack.enable.auto.pin")
}

func testMerge(t *testing.T, p *Provider) {
	t.Helper()
	newKey := p.GetString("newKey")
	assert.Empty(t, newKey)
	wg := sync.WaitGroup{}
	wg.Add(3)
	p.OnMergeConfig(&mergeConfigHandler{wg: &wg})

	merge1Raw, err := os.ReadFile("./testdata/merge1.yaml")
	require.NoError(t, err)
	require.NoError(t, p.MergeConfig(t.Context(), merge1Raw))

	newKey = p.GetString("newKey")
	assert.Equal(t, "hello world", newKey)

	testBasics(t, p)

	// add nested
	merge2Raw, err := os.ReadFile("./testdata/merge2.yaml")
	require.NoError(t, err)
	require.NoError(t, p.MergeConfig(t.Context(), merge2Raw))

	networkName := p.GetString(Join("fabric", "network1", "name"))
	assert.Equal(t, "pineapple", networkName)

	merge3Raw, err := os.ReadFile("./testdata/merge3.yaml")
	require.NoError(t, err)
	require.NoError(t, p.MergeConfig(t.Context(), merge3Raw))

	networkName = p.GetString(Join("fabric", "network1", "name"))
	assert.Equal(t, "pineapple", networkName)
	networkName = p.GetString(Join("fabric", "network2", "name"))
	assert.Equal(t, "strawberry", networkName)

	var s string
	require.NoError(t, p.UnmarshalKey(Join("fabric", "network1", "name"), &s))
	assert.Equal(t, "pineapple", s)
	require.NoError(t, p.UnmarshalKey(Join("fabric", "network2", "name"), &s))
	assert.Equal(t, "strawberry", s)

	testBasics(t, p)

	wg.Wait()
}

func testBasics(t *testing.T, p *Provider) {
	t.Helper()
	path, _ := filepath.Abs("testdata/file.name")

	assert.Equal(t, "a string", p.GetString("str"))
	assert.Equal(t, 5, p.GetInt("number"))
	assert.Equal(t, 5*time.Second, p.GetDuration("duration"))
	assert.Equal(t, path, p.GetPath("path.relative"))
	assert.Equal(t, "/absolute/path/file.name", p.GetPath("path.absolute"))
	assert.Equal(t, "/absolute/path/dir", p.GetPath("path.dir"))
	assert.Equal(t, "/absolute/path/dir/", p.GetPath("path.trailing"))

	assert.Empty(t, p.GetString("emptykey"))
	assert.True(t, p.GetBool("CAPITALS"))
	assert.True(t, p.GetBool("capitals"))

	var db Opts
	assert.Equal(t, "sqlite", p.GetString("fsc.persistences.mydb.type"))
	err := p.UnmarshalKey("fsc.persistences.mydb.opts", &db)
	require.NoError(t, err)
	assert.Equal(t, "ds", db.Source)
	assert.True(t, db.SkipPragmas)
	assert.Equal(t, 0, db.MaxOpenConns)
}

type mergeConfigHandler struct {
	wg *sync.WaitGroup
}

func (m *mergeConfigHandler) OnMergeConfig() {
	m.wg.Done()
}

type mockProvider struct {
	service any
}

func (m *mockProvider) GetService(_ any) (any, error) {
	return m.service, nil
}

func TestGetProvider(t *testing.T) {
	t.Parallel()
	p := &Provider{}
	mp := &mockProvider{service: p}
	assert.Equal(t, p, GetProvider(mp))

	assert.Panics(t, func() {
		GetProvider(&mockProvider{service: nil})
	})
	assert.Panics(t, func() {
		GetProvider(&mockProvider{service: "not a provider"})
	})
}

func TestGetPath(t *testing.T) {
	t.Parallel()

	p, err := NewProvider("./testdata")
	require.NoError(t, err)

	assert.Empty(t, p.GetPath("non.existent"))
	assert.Equal(t, filepath.Join(filepath.Dir(p.ConfigFileUsed()), "file.name"), p.GetPath("path.relative"))
}

func TestInvalidYAML(t *testing.T) {
	t.Parallel()

	raw := []byte("a: [unclosed")

	p, err := NewProvider("./testdata")
	require.NoError(t, err)
	require.Error(t, p.MergeConfig(t.Context(), raw))

	_, err = p.ProvideFromRaw(raw)
	require.ErrorContains(t, err, "failed to read configuration from raw")
}

func TestConfigPathEnv(t *testing.T) { //nolint:paralleltest // t.Setenv
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "core.yaml"), []byte("fsc:\n  id: from-env\n"), 0o600))

	t.Setenv("FSCNODE_CFG_PATH", dir)
	p, err := NewProvider("")
	require.NoError(t, err)
	assert.Equal(t, "from-env", p.ID())

	missing := filepath.Join(dir, "missing")
	t.Setenv("FSCNODE_CFG_PATH", missing)
	_, err = NewProvider("")
	require.ErrorContains(t, err, "FSCNODE_CFG_PATH "+missing+" does not exist")

	t.Setenv("FSCNODE_CFG_PATH", filepath.Join(dir, "core.yaml"))
	_, err = NewProvider("")
	require.ErrorContains(t, err, "does not exist")
}

func TestConfigFileWithCollidingKeys(t *testing.T) { //nolint:paralleltest // t.Setenv
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "core.yaml"), []byte("fsc:\n  Id: a\n  id: b\n"), 0o600))

	// The broken file must be reported, not skipped in favour of the valid one in the working directory.
	good := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(good, "core.yaml"), []byte("fsc:\n  id: from-good\n"), 0o600))
	t.Chdir(good)
	t.Setenv("FSCNODE_CFG_PATH", "")
	_, err := NewProvider(dir)
	require.ErrorContains(t, err, "configuration keys [fsc.Id] and [fsc.id] collide after lowercasing")
}

func TestEnvCollidingWithDottedKey(t *testing.T) { //nolint:paralleltest // t.Setenv
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "core.yaml"), []byte("fsc.id: a\n"), 0o600))
	t.Setenv("CORE_FSC_ID", "b")
	_, err := NewProvider(dir)
	require.ErrorContains(t, err, `configuration keys ["fsc.id"] and [fsc.id] collide after flattening`)
}

func TestMergeConfigRejectsCollisionWithLoadedKeys(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, loaded, merged, wantErr string
	}{
		{
			name:    "dotted merged over nested",
			loaded:  "fsc:\n  id: a\n",
			merged:  "fsc.id: b\n",
			wantErr: `configuration keys ["fsc.id"] and [fsc.id] collide after flattening`,
		},
		{
			name:    "nested merged over dotted",
			loaded:  "fsc.id: a\n",
			merged:  "fsc:\n  id: b\n",
			wantErr: `configuration keys ["fsc.id"] and [fsc.id] collide after flattening`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			p, err := (&Provider{}).ProvideFromRaw([]byte(tc.loaded))
			require.NoError(t, err)
			require.EqualError(t, p.MergeConfig(t.Context(), []byte(tc.merged)), tc.wantErr)
			assert.Equal(t, "a", p.GetString("fsc.id"))
		})
	}
}

func TestProviderMore(t *testing.T) { //nolint:paralleltest // t.Setenv
	t.Setenv("CORE_FSC_ID", "node1")
	p, err := NewProvider("./testdata")
	require.NoError(t, err)

	// Test ID
	assert.Equal(t, "node1", p.ID())

	// Test IsSet
	assert.True(t, p.IsSet("str"))
	assert.False(t, p.IsSet("non-existent"))

	// Test GetStringSlice
	mergeSliceRaw := []byte("slice: [a, b, c]")
	err = p.MergeConfig(t.Context(), mergeSliceRaw)
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "b", "c"}, p.GetStringSlice("slice"))

	// Test ConfigFileUsed: it returned the empty string for a provider built from a file,
	// which this pins. Nothing in-tree reads it yet — it is an exported accessor on
	// driver.ConfigService, so downstream callers are the consumers.
	assert.Equal(t, filepath.Join("testdata", "core.yaml"),
		filepath.Join(filepath.Base(filepath.Dir(p.ConfigFileUsed())), filepath.Base(p.ConfigFileUsed())))

	// Test String
	assert.NotEmpty(t, p.String())

	// Test TranslatePath (method)
	p.fullPath = "/tmp/config/core.yaml"
	assert.Equal(t, "/tmp/config/file.txt", p.TranslatePath("file.txt"))
	assert.Empty(t, p.TranslatePath(""))

	// Test MergeConfigEvent Message
	event := &MergeConfigEvent{}
	assert.Equal(t, MergeConfigEventTopic, event.Topic())
	assert.Nil(t, event.Message())
}

func TestProviderError(t *testing.T) {
	t.Parallel()
	_, err := NewProvider("./non-existent-path")
	require.Error(t, err)
}

func TestEnvConversions(t *testing.T) { //nolint:paralleltest // t.Setenv
	t.Setenv("CORE_ENV_INT", "123")
	t.Setenv("CORE_ENV_BOOL", "true")
	t.Setenv("CORE_ENV_FLOAT", "1.23")
	t.Setenv("CORE_ENV_MAP", "this should be ignored")

	raw := []byte(`
env:
  int: 1
  bool: false
  float: 0.1
  map:
    a: b
`)
	p, err := (&Provider{}).ProvideFromRaw(raw)
	require.NoError(t, err)

	require.Equal(t, 123, p.GetInt("env.int"))
	require.True(t, p.GetBool("env.bool"))
	// koanf doesn't have GetFloat, but we can unmarshal
	var floatVal float64
	err = p.UnmarshalKey("env.float", &floatVal)
	require.NoError(t, err)
	require.InEpsilon(t, 1.23, floatVal, 0.001)

	var mapVal map[string]any
	err = p.UnmarshalKey("env.map", &mapVal)
	require.NoError(t, err)
	require.Equal(t, "b", mapVal["a"])
}

func TestLowercaseParserRejectsCollidingKeys(t *testing.T) {
	t.Parallel()
	parser := LowercaseParser{Parser: koanfyaml.Parser()}

	for _, tc := range []struct {
		name    string
		yaml    string
		wantErr string
	}{
		{
			name:    "top level",
			yaml:    "Foo: 1\nfoo: 2\n",
			wantErr: "configuration keys [Foo] and [foo] collide after lowercasing",
		},
		{
			name:    "nested",
			yaml:    "fabric:\n  Network1:\n    driver: a\n  network1:\n    driver: b\n",
			wantErr: "configuration keys [fabric.Network1] and [fabric.network1] collide after lowercasing",
		},
		{
			name:    "mixed-case ancestor",
			yaml:    "Fabric:\n  Network1:\n    driver: a\n  network1:\n    driver: b\n",
			wantErr: "configuration keys [Fabric.Network1] and [Fabric.network1] collide after lowercasing",
		},
		{
			name:    "inside a list",
			yaml:    "fabric:\n  net:\n    channels:\n      - Name: a\n        name: b\n",
			wantErr: "configuration keys [fabric.net.channels[0].Name] and [fabric.net.channels[0].name] collide after lowercasing",
		},
		{
			name:    "inside a nested list",
			yaml:    "a:\n  - - Key: 1\n      key: 2\n",
			wantErr: "configuration keys [a[0][0].Key] and [a[0][0].key] collide after lowercasing",
		},
		{
			name:    "map with a non-string key",
			yaml:    "o:\n  1: x\n  Name: a\n  name: b\n",
			wantErr: "configuration keys [o.Name] and [o.name] collide after lowercasing",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Map iteration order is random, so parse repeatedly to see both key orders.
			for range 20 {
				_, err := parser.Unmarshal([]byte(tc.yaml))
				require.EqualError(t, err, tc.wantErr)
			}
		})
	}
}

func TestLowercaseParserRejectsFlattenedCollisions(t *testing.T) {
	t.Parallel()
	parser := LowercaseParser{Parser: koanfyaml.Parser()}

	for _, tc := range []struct {
		name    string
		yaml    string
		wantErr string
	}{
		{
			name:    "dotted and nested",
			yaml:    "fsc.id: a\nfsc:\n  id: b\n",
			wantErr: `configuration keys ["fsc.id"] and [fsc.id] collide after flattening`,
		},
		{
			name:    "dotted and nested, mixed case",
			yaml:    "FSC.ID: a\nfsc:\n  id: b\n",
			wantErr: `configuration keys ["FSC.ID"] and [fsc.id] collide after flattening`,
		},
		{
			name:    "value and nested keys",
			yaml:    "a.b: 1\na:\n  b:\n    c: 2\n",
			wantErr: `configuration keys ["a.b"] and [a.b.c] collide after flattening`,
		},
		{
			name:    "empty map and dotted key",
			yaml:    "a.b: 1\na: {}\n",
			wantErr: `configuration keys [a] and ["a.b"] collide after flattening`,
		},
		{
			name:    "dotted and nested maps",
			yaml:    "fabric:\n  mynet:\n    driver: generic\nFabric.MyNet:\n  defaultChannel: ch1\n",
			wantErr: `configuration keys ["Fabric.MyNet"] and [fabric.mynet] collide after flattening`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Map iteration order is random, so parse repeatedly to see both key orders.
			for range 20 {
				_, err := parser.Unmarshal([]byte(tc.yaml))
				require.EqualError(t, err, tc.wantErr)
			}
		})
	}

	// Dotted keys alone, and dotted keys inside lists, which koanf does not flatten, are accepted.
	_, err := parser.Unmarshal([]byte("fsc.id: a\nfsc.name: b\nl:\n  - x.y: 1\n    x:\n      y: 2\n"))
	require.NoError(t, err)
}

func TestLowercaseParserLowercasesKeys(t *testing.T) {
	t.Parallel()
	m, err := LowercaseParser{Parser: koanfyaml.Parser()}.Unmarshal([]byte("Fabric:\n  Net:\n    Channels:\n      - Name: a\n"))
	require.NoError(t, err)
	require.Equal(t, map[string]any{"fabric": map[string]any{"net": map[string]any{"channels": []any{map[string]any{"name": "a"}}}}}, m)
}

// A list key set from an environment variable arrives as one string; GetStringSlice splits
// it on commas, so CORE_FSC_VIEW_REMOTE_BACKENDS=grpc,web is the list [grpc web]. A YAML
// list is returned as is.
func TestGetStringSliceFromEnv(t *testing.T) { //nolint:paralleltest // t.Setenv
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "core.yaml"),
		[]byte("fsc:\n  yamllist: [a, b]\n  replaced: [x]\n  scalar: one\n"), 0o600))
	t.Setenv("CORE_FSC_REPLACED", "grpc, web")
	t.Setenv("CORE_FSC_ENVONLY", "a.pem,b.pem")
	t.Setenv("CORE_FSC_TRAILING", "grpc,,web,")
	p, err := NewProvider(dir)
	require.NoError(t, err)

	require.Equal(t, []string{"a", "b"}, p.GetStringSlice("fsc.yamllist"))
	require.Equal(t, []string{"grpc", "web"}, p.GetStringSlice("fsc.replaced"), "the env var replaces the whole list")
	require.Equal(t, []string{"a.pem", "b.pem"}, p.GetStringSlice("fsc.envonly"))
	require.Equal(t, []string{"grpc", "web"}, p.GetStringSlice("fsc.trailing"), "empty items are dropped")
	require.Equal(t, []string{"one"}, p.GetStringSlice("fsc.scalar"))
	require.Empty(t, p.GetStringSlice("fsc.absent"))
}

func TestEnvReachesKeysWithUnderscore(t *testing.T) { //nolint:paralleltest // t.Setenv
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "core.yaml"), []byte(`
fsc:
  persistences:
    token_persistence:
      type: postgres
      opts:
        dataSource: from-file
    default:
      type: postgres
      opts:
        maxOpenConns: 10
        tls:
          ssl_mode: disable
`), 0o600))
	t.Setenv("FSCNODE_CFG_PATH", "")
	t.Setenv("CORE_FSC_PERSISTENCES_TOKEN__PERSISTENCE_OPTS_DATASOURCE", "from-env")
	t.Setenv("CORE_FSC_PERSISTENCES_DEFAULT_OPTS_TLS_SSL__MODE", "require")
	t.Setenv("CORE_FSC_PERSISTENCES_DEFAULT_OPTS_MAXOPENCONNS", "20")

	p, err := NewProvider(dir)
	require.NoError(t, err)

	assert.Equal(t, "from-env", p.GetString("fsc.persistences.token_persistence.opts.dataSource"))
	assert.Equal(t, "require", p.GetString("fsc.persistences.default.opts.tls.ssl_mode"))
	assert.Equal(t, 20, p.GetInt("fsc.persistences.default.opts.maxOpenConns"))
	// No stray keys next to the ones the variables target.
	persistences, ok := p.RawSubtree("fsc.persistences")
	require.True(t, ok)
	assert.ElementsMatch(t, []string{"default", "token_persistence"}, slices.Collect(maps.Keys(persistences)))
	tls, ok := p.RawSubtree("fsc.persistences.default.opts.tls")
	require.True(t, ok)
	assert.Equal(t, map[string]any{"ssl_mode": "require"}, tls)
	// "___" reads as "__" then "_", so no level after the first can start with "_".
	assert.Equal(t, "a_.b", envKeyReplacer.Replace("a___b"))
}

// ForceSkipCreateTable overrides skipCreateTable on every persistence, whether
// or not the file sets it, and the value reaches a persistence's options.
func TestForceSkipCreateTable(t *testing.T) {
	t.Parallel()

	p, err := NewProvider("./testdata")
	require.NoError(t, err)
	for _, skip := range []bool{true, false} {
		require.NoError(t, p.ForceSkipCreateTable(skip))
		var opts struct{ SkipCreateTable bool }
		require.NoError(t, p.UnmarshalKey("fsc.persistences.mydb.opts", &opts))
		require.Equal(t, skip, opts.SkipCreateTable)
	}
}

// TestInvalidLoggingConfig checks an invalid logging setting fails loading the
// configuration with an error naming the key, instead of panicking.
func TestInvalidLoggingConfig(t *testing.T) { //nolint:paralleltest // changes the global logging configuration
	t.Cleanup(func() { require.NoError(t, logging.Init(logging.Config{Writer: os.Stderr})) })
	for key, yaml := range map[string]string{
		"logging.spec":   "logging:\n  spec: debug:nope=bogus\n",
		"logging.format": "logging:\n  format: '%{color:blink}'\n",
	} {
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, "core.yaml"), []byte(yaml), 0o600))

		_, err := NewProvider(dir)

		require.ErrorContains(t, err, "invalid "+key)
	}
}
