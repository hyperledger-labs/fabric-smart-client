/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package config loads the node configuration from core.yaml and the environment, and exposes
// it through Service to the node's services.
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

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/config/configparse"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/lookup"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

const (
	cmdRoot = "core"
	// IDKey is the key to retrieve the FSC id
	IDKey = "fsc.id"
	// EnvCorePrefix is the prefix for the env variables
	EnvCorePrefix = "CORE_"
)

const officialPath = "/etc/hyperledger-labs/fabric-smart-client-node"

// ErrConfigFileNotFound is wrapped by NewService when no configuration file exists in any searched path.
var ErrConfigFileNotFound = errors.New("could not find config file")

var logger = logging.MustGetLogger()

// Service reads FSC node configuration. Keys are matched case-insensitively, and
// configured paths are resolved relative to the configuration file.
type Service struct {
	Backend *koanf.Koanf

	mergeConfigMutex sync.Mutex
	fullPath         string
}

// NewService creates a new configuration service from the given path. It returns an error
// wrapping ErrConfigFileNotFound if no core.yaml exists in any searched path.
//
// NewService also configures the logging of the whole process with [logging.Init] from the
// logging.format, logging.spec and logging.otel.sanitize keys, after the CORE_ environment
// variables are applied, and fails if they are invalid. An empty key means its default; see
// [logging.Config].
func NewService(confPath string) (*Service, error) {
	cs := &Service{}
	if err := cs.loadFromPath(confPath); err != nil {
		return nil, err
	}

	return cs, nil
}

// GetService returns the config service registered in sp, or an error if there is none.
func GetService(sp view.ServiceProvider) (*Service, error) {
	return lookup.Get[*Service](sp)
}

// ID returns the FSC node ID from the configuration.
func (s *Service) ID() string {
	return s.GetString(IDKey)
}

// GetDuration returns the duration value associated with the given key.
func (s *Service) GetDuration(key string) time.Duration {
	return s.Backend.Duration(strings.ToLower(key))
}

// GetBool returns the boolean value associated with the given key.
func (s *Service) GetBool(key string) bool {
	return s.Backend.Bool(strings.ToLower(key))
}

// GetInt returns the integer value associated with the given key.
func (s *Service) GetInt(key string) int {
	return s.Backend.Int(strings.ToLower(key))
}

// GetStringSlice returns the string slice associated with the given key. A value that is a
// single string, as every environment variable is, is split on commas, with surrounding
// spaces trimmed and empty items dropped, so CORE_FSC_VIEW_REMOTE_BACKENDS=grpc,web sets the
// list [grpc web]. An item cannot contain a comma.
func (s *Service) GetStringSlice(key string) []string {
	k := strings.ToLower(key)
	v, ok := s.Backend.Get(k).(string)
	if !ok {
		return s.Backend.Strings(k)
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
func (s *Service) UnmarshalKey(key string, rawVal any) error {
	return enhancedExactUnmarshal(s.Backend, strings.ToLower(key), rawVal)
}

// IsSet returns true if the given key is set in the configuration.
func (s *Service) IsSet(key string) bool {
	return s.Backend.Exists(strings.ToLower(key))
}

// RawSubtree returns the raw map at the given key, and reports whether the key names a
// subtree. The key is matched case-insensitively, and a key naming a leaf value rather than
// a subtree reports false.
func (s *Service) RawSubtree(key string) (map[string]any, bool) {
	// Exists, not Cut: Cut returns an empty non-nil Koanf for an absent path, which cannot
	// be told apart from a present empty map.
	k := strings.ToLower(key)
	if !s.Backend.Exists(k) {
		return nil, false
	}
	m, ok := s.Backend.Get(k).(map[string]any)
	if !ok {
		return nil, false
	}
	return m, true
}

// GetPath returns the translated path associated with the given key.
func (s *Service) GetPath(key string) string {
	path := s.Backend.String(strings.ToLower(key))
	if path == "" {
		return ""
	}

	return translatePath(filepath.Dir(s.fullPath), path)
}

// TranslatePath returns the translated path.
func (s *Service) TranslatePath(path string) string {
	if path == "" {
		return ""
	}

	return translatePath(filepath.Dir(s.fullPath), path)
}

// GetString returns the string value associated with the given key.
func (s *Service) GetString(key string) string {
	logger.Debugf("Get string [%s]", key)
	return s.Backend.String(strings.ToLower(key))
}

// RawSubtrees returns the raw maps at the given key when it holds an array of maps, as
// fabric.<network>.orderers and .peers do. It returns nothing for an absent key or one that
// is not such an array.
//
// An indexed path like "orderers.0.tls" cannot be used instead: koanf flattens nested maps
// but not slice elements, so no key of that shape exists.
func (s *Service) RawSubtrees(key string) []map[string]any {
	subs := s.Backend.Slices(strings.ToLower(key))
	out := make([]map[string]any, 0, len(subs))
	for _, s := range subs {
		out = append(out, s.Raw())
	}
	return out
}

// MergeConfig merges the given raw configuration into the current configuration. It
// returns an error, and leaves the configuration unchanged, if a key of the raw configuration
// and a key already loaded flatten onto the same path, such as `fsc.id` and `fsc: {id: ...}`.
// It does not apply the logging keys: the logging configuration stays as [NewService] set it.
// It notifies no one: services built before the merge keep the values they read, and only
// later reads see the merged configuration.
func (s *Service) MergeConfig(raw []byte) error {
	// only one writer at the time
	s.mergeConfigMutex.Lock()
	defer s.mergeConfigMutex.Unlock()

	// Load the raw config into a temporary koanf
	tmp := koanf.New(".")
	if err := tmp.Load(koanfbytes.Provider(raw), configparse.LowercaseParser{Parser: koanfyaml.Parser()}); err != nil {
		return err
	}
	// The parser checks raw on its own; a dotted key can still collide with a loaded one.
	merged := s.Backend.Raw()
	koanfmaps.Merge(tmp.Raw(), merged)
	if err := configparse.CheckFlatPaths(merged); err != nil {
		return err
	}
	// Load the merged map into p.Backend
	if err := s.Backend.Merge(tmp); err != nil {
		return err
	}

	return nil
}

// ForceSkipCreateTable sets skipCreateTable to skip on every persistence under
// fsc.persistences, overriding the configured value, so that one run of the
// node either prepares every store's schema or only checks it.
func (s *Service) ForceSkipCreateTable(skip bool) error {
	s.mergeConfigMutex.Lock()
	defer s.mergeConfigMutex.Unlock()

	for _, name := range s.Backend.MapKeys("fsc.persistences") {
		if err := s.Backend.Set("fsc.persistences."+name+".opts.skipcreatetable", skip); err != nil {
			return errors.Wrapf(err, "failed setting skipCreateTable on persistence [%s]", name)
		}
	}
	return nil
}

// String returns a string representation of the configuration.
func (s *Service) String() string {
	out, err := s.Backend.Marshal(koanfyaml.Parser())
	if err != nil {
		return err.Error()
	}
	return string(out)
}

// ProvideFromRaw returns a new Service whose configuration is loaded from the given YAML,
// with the CORE_ environment variables applied. Unlike [NewService], it does not apply the
// logging keys, so the logging configuration of the process stays unchanged.
func (*Service) ProvideFromRaw(raw []byte) (*Service, error) {
	s := &Service{}
	if err := s.loadFromRaw(raw); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Service) loadFromPath(path string) error {
	s.Backend = koanf.New(".")
	paths, err := s.initConfigPaths(path)
	if err != nil {
		return err
	}

	var loadErr error
	for _, pth := range paths {
		fullPath := filepath.Join(pth, cmdRoot+".yaml")
		loadErr = s.Backend.Load(koanffile.Provider(fullPath), configparse.LowercaseParser{Parser: koanfyaml.Parser()})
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
		s.fullPath = fp
		break
	}
	if loadErr != nil {
		return errors.Wrapf(ErrConfigFileNotFound, "make sure that FSCNODE_CFG_PATH is set to a path "+
			"which contains %s.yaml", cmdRoot)
	}
	if err := s.setupEnv(); err != nil {
		return err
	}

	return logging.Init(logging.Config{
		Format:       s.Backend.String("logging.format"),
		LogSpec:      s.Backend.String("logging.spec"),
		OtelSanitize: s.Backend.Bool("logging.otel.sanitize"),
	})
}

func (s *Service) loadFromRaw(raw []byte) error {
	s.Backend = koanf.New(".")
	if err := s.Backend.Load(koanfbytes.Provider(raw), configparse.LowercaseParser{Parser: koanfyaml.Parser()}); err != nil {
		return errors.Wrapf(err, "failed to read configuration from raw [%s]", logging.SHA256Base64(raw))
	}
	return s.setupEnv()
}

// envKeyReplacer maps an environment variable name, without its prefix, to a configuration
// key: "__" stands for a literal "_" and every other "_" for the "." between nesting levels.
// A Replacer tries its pairs in order at each position, so "__" wins over "_".
var envKeyReplacer = strings.NewReplacer("__", "_", "_", ".")

// setupEnv loads every non-empty CORE_ environment variable on top of the loaded
// configuration. CORE_FSC_PERSISTENCES_TOKEN__PERSISTENCE_OPTS_DATASOURCE sets
// fsc.persistences.token_persistence.opts.datasource. A variable keeps the type of an existing
// int, bool or float value when it parses as one, and never replaces a map.
func (s *Service) setupEnv() error {
	if err := s.Backend.Load(env.Provider(".", env.Opt{
		Prefix: EnvCorePrefix,
		TransformFunc: func(k, v string) (string, any) {
			if len(v) == 0 {
				// discard this
				return "", ""
			}

			k = envKeyReplacer.Replace(strings.ToLower(strings.TrimPrefix(k, EnvCorePrefix)))

			// Get the existing value from koanf to check its type
			existingValue := s.Backend.Get(k)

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
	if err := configparse.CheckFlatPaths(s.Backend.Raw()); err != nil {
		return errors.WithMessagef(err, "failed applying %s environment variables", EnvCorePrefix)
	}
	return nil
}

// initConfigPaths returns the directories searched for core.yaml, in order: only
// FSCNODE_CFG_PATH if it is set, otherwise confPath, if not empty, the working directory,
// and officialPath if it exists. It fails if FSCNODE_CFG_PATH names no directory.
func (*Service) initConfigPaths(confPath string) ([]string, error) {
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
