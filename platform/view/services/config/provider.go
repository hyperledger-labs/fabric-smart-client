/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package config loads the node configuration from core.yaml and the environment, and exposes
// it through Provider to the node's services.
package config

import (
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	koanfmaps "github.com/knadh/koanf/maps"
	koanfyaml "github.com/knadh/koanf/parsers/yaml"
	"github.com/knadh/koanf/providers/env/v2"
	koanffile "github.com/knadh/koanf/providers/file"
	koanfbytes "github.com/knadh/koanf/providers/rawbytes"
	"github.com/knadh/koanf/v2"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/config/configparse"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/lookup"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
)

const (
	cmdRoot = "core"
	// IDKey is the key to retrieve the FSC id
	IDKey = "fsc.id"
	// EnvCorePrefix is the prefix for the env variables
	EnvCorePrefix = "CORE_"
)

const officialPath = "/etc/hyperledger-labs/fabric-smart-client-node"

// ErrNotFound is wrapped by NewProvider when no configuration file exists in any searched path.
var ErrNotFound = errors.New("could not find config file")

var logger = logging.MustGetLogger()

// Provider reads FSC node configuration. Keys are matched case-insensitively, and
// configured paths are resolved relative to the configuration file.
type Provider struct {
	Backend *koanf.Koanf

	mergeConfigMutex sync.Mutex
	fullPath         string
}

// NewProvider creates a new configuration provider from the given path. It returns an error
// wrapping ErrNotFound if no core.yaml exists in any searched path.
//
// NewProvider also configures the logging of the whole process with [logging.Init] from the
// logging.format, logging.spec and logging.otel.sanitize keys, after the CORE_ environment
// variables are applied, and fails if they are invalid. An empty key means its default; see
// [logging.Config].
func NewProvider(confPath string) (*Provider, error) {
	p := &Provider{}
	if err := p.loadFromPath(confPath); err != nil {
		return nil, err
	}

	return p, nil
}

// GetProvider returns the config service registered in sp, or an error if there is none.
func GetProvider(sp driver.Provider) (*Provider, error) {
	return lookup.Get[*Provider](sp)
}

// ID returns the FSC node ID from the configuration.
func (p *Provider) ID() string {
	return p.GetString(IDKey)
}

// GetDuration returns the duration value associated with the given key.
func (p *Provider) GetDuration(key string) time.Duration {
	return p.Backend.Duration(strings.ToLower(key))
}

// GetBool returns the boolean value associated with the given key.
func (p *Provider) GetBool(key string) bool {
	return p.Backend.Bool(strings.ToLower(key))
}

// GetInt returns the integer value associated with the given key.
func (p *Provider) GetInt(key string) int {
	return p.Backend.Int(strings.ToLower(key))
}

// GetStringSlice returns the string slice associated with the given key. A value that is a
// single string, as every environment variable is, is split on commas, with surrounding
// spaces trimmed and empty items dropped, so CORE_FSC_VIEW_REMOTE_BACKENDS=grpc,web sets the
// list [grpc web]. An item cannot contain a comma.
func (p *Provider) GetStringSlice(key string) []string {
	k := strings.ToLower(key)
	v, ok := p.Backend.Get(k).(string)
	if !ok {
		return p.Backend.Strings(k)
	}
	var out []string
	for item := range strings.SplitSeq(v, ",") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}

// UnmarshalKey unmarshals the configuration value associated with the given key into the raw value.
func (p *Provider) UnmarshalKey(key string, rawVal any) error {
	return enhancedExactUnmarshal(p.Backend, strings.ToLower(key), rawVal)
}

// IsSet returns true if the given key is set in the configuration.
func (p *Provider) IsSet(key string) bool {
	return p.Backend.Exists(strings.ToLower(key))
}

// RawSubtree returns the raw map at the given key, and reports whether the key names a
// subtree. The key is matched case-insensitively, and a key naming a leaf value rather than
// a subtree reports false.
func (p *Provider) RawSubtree(key string) (map[string]any, bool) {
	// Exists, not Cut: Cut returns an empty non-nil Koanf for an absent path, which cannot
	// be told apart from a present empty map.
	k := strings.ToLower(key)
	if !p.Backend.Exists(k) {
		return nil, false
	}
	m, ok := p.Backend.Get(k).(map[string]any)
	if !ok {
		return nil, false
	}
	return m, true
}

// GetPath returns the translated path associated with the given key.
func (p *Provider) GetPath(key string) string {
	path := p.Backend.String(strings.ToLower(key))
	if path == "" {
		return ""
	}

	return translatePath(filepath.Dir(p.fullPath), path)
}

// TranslatePath returns the translated path.
func (p *Provider) TranslatePath(path string) string {
	if path == "" {
		return ""
	}

	return translatePath(filepath.Dir(p.fullPath), path)
}

// GetString returns the string value associated with the given key.
func (p *Provider) GetString(key string) string {
	logger.Debugf("Get string [%s]", key)
	return p.Backend.String(strings.ToLower(key))
}

// RawSubtrees returns the raw maps at the given key when it holds an array of maps, as
// fabric.<network>.orderers and .peers do. It returns nothing for an absent key or one that
// is not such an array.
//
// An indexed path like "orderers.0.tls" cannot be used instead: koanf flattens nested maps
// but not slice elements, so no key of that shape exists.
func (p *Provider) RawSubtrees(key string) []map[string]any {
	subs := p.Backend.Slices(strings.ToLower(key))
	out := make([]map[string]any, 0, len(subs))
	for _, s := range subs {
		out = append(out, s.Raw())
	}
	return out
}

// ConfigFileUsed returns the path of the configuration file that populated this provider,
// or the empty string when the configuration was loaded from raw bytes.
func (p *Provider) ConfigFileUsed() string {
	return p.fullPath
}

// MergeConfig merges the given raw configuration into the current configuration. It
// returns an error, and leaves the configuration unchanged, if a key of the raw configuration
// and a key already loaded flatten onto the same path, such as `fsc.id` and `fsc: {id: ...}`.
// It does not apply the logging keys: the logging configuration stays as [NewProvider] set it.
// It notifies no one: services built before the merge keep the values they read, and only
// later reads see the merged configuration.
func (p *Provider) MergeConfig(raw []byte) error {
	// only one writer at the time
	p.mergeConfigMutex.Lock()
	defer p.mergeConfigMutex.Unlock()

	// Load the raw config into a temporary koanf
	tmp := koanf.New(".")
	if err := tmp.Load(koanfbytes.Provider(raw), configparse.LowercaseParser{Parser: koanfyaml.Parser()}); err != nil {
		return err
	}
	// The parser checks raw on its own; a dotted key can still collide with a loaded one.
	merged := p.Backend.Raw()
	koanfmaps.Merge(tmp.Raw(), merged)
	if err := configparse.CheckFlatPaths(merged); err != nil {
		return err
	}
	// Load the merged map into p.Backend
	if err := p.Backend.Merge(tmp); err != nil {
		return err
	}

	return nil
}

// ForceSkipCreateTable sets skipCreateTable to skip on every persistence under
// fsc.persistences, overriding the configured value, so that one run of the
// node either prepares every store's schema or only checks it.
func (p *Provider) ForceSkipCreateTable(skip bool) error {
	p.mergeConfigMutex.Lock()
	defer p.mergeConfigMutex.Unlock()

	for _, name := range p.Backend.MapKeys("fsc.persistences") {
		if err := p.Backend.Set("fsc.persistences."+name+".opts.skipcreatetable", skip); err != nil {
			return errors.Wrapf(err, "failed setting skipCreateTable on persistence [%s]", name)
		}
	}
	return nil
}

// String returns a string representation of the configuration.
func (p *Provider) String() string {
	out, err := p.Backend.Marshal(koanfyaml.Parser())
	if err != nil {
		return err.Error()
	}
	return string(out)
}

// ProvideFromRaw returns a new Provider whose configuration is loaded from the given YAML,
// with the CORE_ environment variables applied. Unlike [NewProvider], it does not apply the
// logging keys, so the logging configuration of the process stays unchanged.
func (*Provider) ProvideFromRaw(raw []byte) (*Provider, error) {
	newProvider := &Provider{}
	if err := newProvider.loadFromRaw(raw); err != nil {
		return nil, err
	}
	return newProvider, nil
}

func (p *Provider) loadFromPath(path string) error {
	p.Backend = koanf.New(".")
	paths, err := p.initConfigPaths(path)
	if err != nil {
		return err
	}

	var loadErr error
	for _, pth := range paths {
		fullPath := filepath.Join(pth, cmdRoot+".yaml")
		loadErr = p.Backend.Load(koanffile.Provider(fullPath), configparse.LowercaseParser{Parser: koanfyaml.Parser()})
		if errors.Is(loadErr, fs.ErrNotExist) {
			continue
		}
		if loadErr != nil {
			// A broken file must not fall through to the next path, which would load a different configuration.
			return errors.Wrapf(loadErr, "failed loading configuration from [%s]", fullPath)
		}
		fp, err := filepath.Abs(fullPath)
		if err != nil {
			return err
		}
		p.fullPath = fp
		break
	}
	if loadErr != nil {
		return errors.Wrapf(ErrNotFound, "make sure that FSCNODE_CFG_PATH is set to a path "+
			"which contains %s.yaml", cmdRoot)
	}
	if err := p.setupEnv(); err != nil {
		return err
	}

	return logging.Init(logging.Config{
		Format:       p.Backend.String("logging.format"),
		LogSpec:      p.Backend.String("logging.spec"),
		OtelSanitize: p.Backend.Bool("logging.otel.sanitize"),
	})
}

func (p *Provider) loadFromRaw(raw []byte) error {
	p.Backend = koanf.New(".")
	if err := p.Backend.Load(koanfbytes.Provider(raw), configparse.LowercaseParser{Parser: koanfyaml.Parser()}); err != nil {
		return errors.Wrapf(err, "failed to read configuration from raw [%s]", logging.SHA256Base64(raw))
	}
	return p.setupEnv()
}

// envKeyReplacer maps an environment variable name, without its prefix, to a configuration
// key: "__" stands for a literal "_" and every other "_" for the "." between nesting levels.
// A Replacer tries its pairs in order at each position, so "__" wins over "_".
var envKeyReplacer = strings.NewReplacer("__", "_", "_", ".")

// setupEnv loads every non-empty CORE_ environment variable on top of the loaded
// configuration. CORE_FSC_PERSISTENCES_TOKEN__PERSISTENCE_OPTS_DATASOURCE sets
// fsc.persistences.token_persistence.opts.datasource. A variable keeps the type of an existing
// int, bool or float value when it parses as one, and never replaces a map.
func (p *Provider) setupEnv() error {
	if err := p.Backend.Load(env.Provider(".", env.Opt{
		Prefix: EnvCorePrefix,
		TransformFunc: func(k, v string) (string, any) {
			if len(v) == 0 {
				// discard this
				return "", ""
			}

			k = envKeyReplacer.Replace(strings.ToLower(strings.TrimPrefix(k, EnvCorePrefix)))

			// Get the existing value from koanf to check its type
			existingValue := p.Backend.Get(k)

			// Keep the type of an existing int, bool or float; an unparsable value stays a string.
			switch existingValue.(type) {
			case map[string]any:
				// should not replace
				return "", existingValue
			case int:
				// Convert the env string to an int so the type is preserved
				if parsed, err := strconv.Atoi(v); err == nil {
					return k, parsed
				}
			case bool:
				// Convert to bool
				if parsed, err := strconv.ParseBool(v); err == nil {
					return k, parsed
				}
			case float64:
				// Convert to float64
				if parsed, err := strconv.ParseFloat(v, 64); err == nil {
					return k, parsed
				}
			}
			return k, v
		},
	}), nil); err != nil {
		return err
	}
	// The environment is loaded on top of the file, so a variable can collide with a dotted key in it.
	if err := configparse.CheckFlatPaths(p.Backend.Raw()); err != nil {
		return errors.WithMessagef(err, "failed applying %s environment variables", EnvCorePrefix)
	}
	return nil
}

// initConfigPaths returns the directories searched for core.yaml, in order: only
// FSCNODE_CFG_PATH if it is set, otherwise confPath, if not empty, the working directory,
// and officialPath if it exists. It fails if FSCNODE_CFG_PATH names no directory.
func (*Provider) initConfigPaths(confPath string) ([]string, error) {
	var paths []string

	if len(confPath) != 0 {
		paths = append(paths, confPath)
	}

	altPath := os.Getenv("FSCNODE_CFG_PATH")
	if altPath != "" {
		// If the user has overridden the path with an envvar, its the only path
		// we will consider

		if !dirExists(altPath) {
			return nil, errors.Errorf("FSCNODE_CFG_PATH %s does not exist", altPath)
		}
		paths = []string{altPath} // override, only this path
	} else {
		// If we get here, we should use the default paths in priority order:
		//
		// *) CWD
		// *) officialPath

		// CWD
		paths = append(paths, "./")

		// And finally, the official path
		if dirExists(officialPath) {
			paths = append(paths, officialPath)
		}
	}

	return paths, nil
}

func dirExists(path string) bool {
	fi, err := os.Stat(path)
	if err != nil {
		return false
	}
	return fi.IsDir()
}

// translatePath joins the base path and the given path if the given path is relative.
func translatePath(base, p string) string {
	if filepath.IsAbs(p) {
		return p
	}

	return filepath.Join(base, p)
}
