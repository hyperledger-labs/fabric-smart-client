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
	"testing"
	"time"

	koanfyaml "github.com/knadh/koanf/parsers/yaml"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/config/configparse"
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

	cs, err := NewService("./testdata")
	require.NoError(t, err)
	testBasics(t, cs)
	testMerge(t, cs)
}

func TestProvideFromRaw(t *testing.T) {
	t.Parallel()

	cs, err := NewService("./testdata")
	require.NoError(t, err)

	// read content of ./testdata/core.yaml
	raw, err := os.ReadFile("./testdata/core.yaml")
	require.NoError(t, err)
	fromRaw, err := cs.ProvideFromRaw(raw)
	require.NoError(t, err)
	fromRaw.fullPath, err = filepath.Abs("./testdata/core.yaml")
	require.NoError(t, err)

	// fromRaw should pass the same tests as cs
	testBasics(t, fromRaw)
	testMerge(t, fromRaw)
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

	cs, err := NewService("./testdata")
	require.NoError(t, err)

	path, _ := filepath.Abs("testdata/newfile.name")
	assert.Equal(t, "new=string=with=characters.\\AND.CAPS", cs.GetString("str"))
	assert.Equal(t, 10, cs.GetInt("number"))
	assert.Equal(t, 10*time.Second, cs.GetDuration("duration"))
	assert.Equal(t, path, cs.GetPath("path.relative"))
	assert.Equal(t, "/absolute/path/file.name", cs.GetPath("path.absolute"))

	assert.Equal(t, "new data source", cs.GetString("fsc.persistences.mydb.opts.datasource"))

	var db Opts
	assert.Equal(t, "sqlite", cs.GetString("fsc.persistences.mydb.type"))

	err = cs.UnmarshalKey("fsc.persistences.mydb.opts", &db)
	require.NoError(t, err)
	assert.Equal(t, "new data source", db.Source)
	assert.True(t, db.SkipPragmas)
	assert.Equal(t, 0, db.MaxOpenConns)
	err = cs.UnmarshalKey("FSC.PerSistEnces.MyDb.opTs", &db)
	require.NoError(t, err)
	assert.Equal(t, "new data source", db.Source)
	assert.True(t, db.SkipPragmas)
	assert.Equal(t, 0, db.MaxOpenConns)

	// ensure other keys higher up the tree are not removed
	assert.True(t, cs.GetBool("fsc.kvs.keyexists"))
	var c map[string]any
	err = cs.UnmarshalKey("fsc.kvs", &c)
	require.NoError(t, err)
	require.NotNil(t, c["keyexists"])
	assert.True(t, c["keyexists"].(bool))

	assert.Equal(t, "new", cs.GetString("non.existent.key"))
	assert.Equal(t, 1, cs.GetInt("nested.keys.one"))
	assert.Equal(t, "yes", cs.GetString("core.isFine"))
	assert.NotContains(t, cs.Backend.Keys(), "corepack.enable.auto.pin")
}

func testMerge(t *testing.T, cs *Service) {
	t.Helper()
	newKey := cs.GetString("newKey")
	assert.Empty(t, newKey)

	merge1Raw, err := os.ReadFile("./testdata/merge1.yaml")
	require.NoError(t, err)
	require.NoError(t, cs.MergeConfig(merge1Raw))

	newKey = cs.GetString("newKey")
	assert.Equal(t, "hello world", newKey)

	testBasics(t, cs)

	// add nested
	merge2Raw, err := os.ReadFile("./testdata/merge2.yaml")
	require.NoError(t, err)
	require.NoError(t, cs.MergeConfig(merge2Raw))

	networkName := cs.GetString(Join("fabric", "network1", "name"))
	assert.Equal(t, "pineapple", networkName)

	merge3Raw, err := os.ReadFile("./testdata/merge3.yaml")
	require.NoError(t, err)
	require.NoError(t, cs.MergeConfig(merge3Raw))

	networkName = cs.GetString(Join("fabric", "network1", "name"))
	assert.Equal(t, "pineapple", networkName)
	networkName = cs.GetString(Join("fabric", "network2", "name"))
	assert.Equal(t, "strawberry", networkName)

	var s string
	require.NoError(t, cs.UnmarshalKey(Join("fabric", "network1", "name"), &s))
	assert.Equal(t, "pineapple", s)
	require.NoError(t, cs.UnmarshalKey(Join("fabric", "network2", "name"), &s))
	assert.Equal(t, "strawberry", s)

	testBasics(t, cs)
}

func testBasics(t *testing.T, cs *Service) {
	t.Helper()
	path, _ := filepath.Abs("testdata/file.name")

	assert.Equal(t, "a string", cs.GetString("str"))
	assert.Equal(t, 5, cs.GetInt("number"))
	assert.Equal(t, 5*time.Second, cs.GetDuration("duration"))
	assert.Equal(t, path, cs.GetPath("path.relative"))
	assert.Equal(t, "/absolute/path/file.name", cs.GetPath("path.absolute"))
	assert.Equal(t, "/absolute/path/dir", cs.GetPath("path.dir"))
	assert.Equal(t, "/absolute/path/dir/", cs.GetPath("path.trailing"))

	assert.Empty(t, cs.GetString("emptykey"))
	assert.True(t, cs.GetBool("CAPITALS"))
	assert.True(t, cs.GetBool("capitals"))

	var db Opts
	assert.Equal(t, "sqlite", cs.GetString("fsc.persistences.mydb.type"))
	err := cs.UnmarshalKey("fsc.persistences.mydb.opts", &db)
	require.NoError(t, err)
	assert.Equal(t, "ds", db.Source)
	assert.True(t, db.SkipPragmas)
	assert.Equal(t, 0, db.MaxOpenConns)
}

type mockProvider struct {
	service any
}

func (m *mockProvider) GetService(_ any) (any, error) {
	return m.service, nil
}

func TestGetService(t *testing.T) {
	t.Parallel()
	cs := &Service{}
	mp := &mockProvider{service: cs}
	got, err := GetService(mp)
	require.NoError(t, err)
	assert.Equal(t, cs, got)

	_, err = GetService(&mockProvider{service: nil})
	require.Error(t, err)
	_, err = GetService(&mockProvider{service: "not a provider"})
	require.Error(t, err)
}

func TestGetPath(t *testing.T) {
	t.Parallel()

	cs, err := NewService("./testdata")
	require.NoError(t, err)

	assert.Empty(t, cs.GetPath("non.existent"))
	dir, err := filepath.Abs("./testdata")
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(dir, "file.name"), cs.GetPath("path.relative"))
}

func TestInvalidYAML(t *testing.T) {
	t.Parallel()

	raw := []byte("a: [unclosed")

	cs, err := NewService("./testdata")
	require.NoError(t, err)
	require.Error(t, cs.MergeConfig(raw))

	_, err = cs.ProvideFromRaw(raw)
	require.ErrorContains(t, err, "failed to read configuration from raw")
}

func TestConfigPathEnv(t *testing.T) { //nolint:paralleltest // t.Setenv
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "core.yaml"), []byte("fsc:\n  id: from-env\n"), 0o600))

	t.Setenv("FSCNODE_CFG_PATH", dir)
	cs, err := NewService("")
	require.NoError(t, err)
	assert.Equal(t, "from-env", cs.ID())

	missing := filepath.Join(dir, "missing")
	t.Setenv("FSCNODE_CFG_PATH", missing)
	_, err = NewService("")
	require.ErrorContains(t, err, "FSCNODE_CFG_PATH "+missing+" does not exist")

	t.Setenv("FSCNODE_CFG_PATH", filepath.Join(dir, "core.yaml"))
	_, err = NewService("")
	require.ErrorContains(t, err, "does not exist")
}

func TestNewServiceMissingFile(t *testing.T) { //nolint:paralleltest // t.Setenv, t.Chdir
	dir := t.TempDir()
	t.Setenv("FSCNODE_CFG_PATH", "")
	t.Chdir(dir)
	_, err := NewService(dir)
	require.ErrorIs(t, err, ErrConfigFileNotFound)
}

func TestConfigFileWithCollidingKeys(t *testing.T) { //nolint:paralleltest // t.Setenv
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "core.yaml"), []byte("fsc:\n  Id: a\n  id: b\n"), 0o600))

	// The broken file must be reported, not skipped in favour of the valid one in the working directory.
	good := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(good, "core.yaml"), []byte("fsc:\n  id: from-good\n"), 0o600))
	t.Chdir(good)
	t.Setenv("FSCNODE_CFG_PATH", "")
	_, err := NewService(dir)
	require.ErrorContains(t, err, "configuration keys [fsc.Id] and [fsc.id] collide after lowercasing")
}

func TestEnvCollidingWithDottedKey(t *testing.T) { //nolint:paralleltest // t.Setenv
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "core.yaml"), []byte("fsc.id: a\n"), 0o600))
	t.Setenv("CORE_FSC_ID", "b")
	_, err := NewService(dir)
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
			cs, err := (&Service{}).ProvideFromRaw([]byte(tc.loaded))
			require.NoError(t, err)
			require.EqualError(t, cs.MergeConfig([]byte(tc.merged)), tc.wantErr)
			assert.Equal(t, "a", cs.GetString("fsc.id"))
		})
	}
}

func TestServiceMore(t *testing.T) { //nolint:paralleltest // t.Setenv
	t.Setenv("CORE_FSC_ID", "node1")
	cs, err := NewService("./testdata")
	require.NoError(t, err)

	// Test ID
	assert.Equal(t, "node1", cs.ID())

	// Test IsSet
	assert.True(t, cs.IsSet("str"))
	assert.False(t, cs.IsSet("non-existent"))

	// Test GetStringSlice
	mergeSliceRaw := []byte("slice: [a, b, c]")
	err = cs.MergeConfig(mergeSliceRaw)
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "b", "c"}, cs.GetStringSlice("slice"))

	// The service loaded the core.yaml of the directory it was given.
	dir, err := filepath.Abs("./testdata")
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(dir, "core.yaml"), cs.fullPath)

	// Test String
	assert.NotEmpty(t, cs.String())

	// Test TranslatePath (method)
	cs.fullPath = "/tmp/config/core.yaml"
	assert.Equal(t, "/tmp/config/file.txt", cs.TranslatePath("file.txt"))
	assert.Empty(t, cs.TranslatePath(""))
}

func TestServiceError(t *testing.T) {
	t.Parallel()
	_, err := NewService("./non-existent-path")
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
	cs, err := (&Service{}).ProvideFromRaw(raw)
	require.NoError(t, err)

	require.Equal(t, 123, cs.GetInt("env.int"))
	require.True(t, cs.GetBool("env.bool"))
	// koanf doesn't have GetFloat, but we can unmarshal
	var floatVal float64
	err = cs.UnmarshalKey("env.float", &floatVal)
	require.NoError(t, err)
	require.InEpsilon(t, 1.23, floatVal, 0.001)

	var mapVal map[string]any
	err = cs.UnmarshalKey("env.map", &mapVal)
	require.NoError(t, err)
	require.Equal(t, "b", mapVal["a"])
}

func TestLowercaseParserRejectsCollidingKeys(t *testing.T) {
	t.Parallel()
	parser := configparse.LowercaseParser{Parser: koanfyaml.Parser()}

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
	parser := configparse.LowercaseParser{Parser: koanfyaml.Parser()}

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
	m, err := configparse.LowercaseParser{Parser: koanfyaml.Parser()}.Unmarshal([]byte("Fabric:\n  Net:\n    Channels:\n      - Name: a\n"))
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
	cs, err := NewService(dir)
	require.NoError(t, err)

	require.Equal(t, []string{"a", "b"}, cs.GetStringSlice("fsc.yamllist"))
	require.Equal(t, []string{"grpc", "web"}, cs.GetStringSlice("fsc.replaced"), "the env var replaces the whole list")
	require.Equal(t, []string{"a.pem", "b.pem"}, cs.GetStringSlice("fsc.envonly"))
	require.Equal(t, []string{"grpc", "web"}, cs.GetStringSlice("fsc.trailing"), "empty items are dropped")
	require.Equal(t, []string{"one"}, cs.GetStringSlice("fsc.scalar"))
	require.Empty(t, cs.GetStringSlice("fsc.absent"))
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

	cs, err := NewService(dir)
	require.NoError(t, err)

	assert.Equal(t, "from-env", cs.GetString("fsc.persistences.token_persistence.opts.dataSource"))
	assert.Equal(t, "require", cs.GetString("fsc.persistences.default.opts.tls.ssl_mode"))
	assert.Equal(t, 20, cs.GetInt("fsc.persistences.default.opts.maxOpenConns"))
	// No stray keys next to the ones the variables target.
	persistences, ok := cs.RawSubtree("fsc.persistences")
	require.True(t, ok)
	assert.ElementsMatch(t, []string{"default", "token_persistence"}, slices.Collect(maps.Keys(persistences)))
	tls, ok := cs.RawSubtree("fsc.persistences.default.opts.tls")
	require.True(t, ok)
	assert.Equal(t, map[string]any{"ssl_mode": "require"}, tls)
	// "___" reads as "__" then "_", so no level after the first can start with "_".
	assert.Equal(t, "a_.b", envKeyReplacer.Replace("a___b"))
}

// ForceSkipCreateTable overrides skipCreateTable on every persistence, whether
// or not the file sets it, and the value reaches a persistence's options.
func TestForceSkipCreateTable(t *testing.T) {
	t.Parallel()

	cs, err := NewService("./testdata")
	require.NoError(t, err)
	for _, skip := range []bool{true, false} {
		require.NoError(t, cs.ForceSkipCreateTable(skip))
		var opts struct{ SkipCreateTable bool }
		require.NoError(t, cs.UnmarshalKey("fsc.persistences.mydb.opts", &opts))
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

		_, err := NewService(dir)

		require.ErrorContains(t, err, "invalid "+key)
	}
}
