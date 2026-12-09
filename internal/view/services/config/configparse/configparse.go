/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package configparse parses and decodes node configuration: the lowercasing YAML parser the
// configuration provider loads files with, and the strict decoding of a configuration subtree.
package configparse

import (
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/go-viper/mapstructure/v2"
	koanfmaps "github.com/knadh/koanf/maps"
	"github.com/knadh/koanf/v2"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
)

// LowercaseParser wraps an existing parser to lowercase all keys. Keys that differ only in
// case, and keys that koanf flattens onto the same path, are rejected, as they would otherwise
// collapse into one key holding either value.
type LowercaseParser struct {
	koanf.Parser
}

// Unmarshal unmarshals the configuration into a map and lowercases the keys.
func (l LowercaseParser) Unmarshal(b []byte) (map[string]any, error) {
	m, err := l.Parser.Unmarshal(b)
	if err != nil {
		return nil, err
	}
	// A map with any non-string key decodes as map[any]any, which koanf converts later.
	koanfmaps.IntfaceKeysToStrings(m)
	out, err := lowercaseMapKeys(m, "")
	if err != nil {
		return nil, err
	}
	if err := CheckFlatPaths(m); err != nil {
		return nil, err
	}
	return out, nil
}

// CheckFlatPaths rejects keys that koanf, which joins nesting levels with ".", flattens onto
// the same path, such as `fsc.id: a` next to `fsc: {id: b}`, or onto a path and a path nested
// under it, such as `a.b: 1` next to `a: {b: {c: 2}}`, or two maps onto the same path, such as
// `a.b: {c: 1}` next to `a: {b: {d: 2}}`. Lists are not flattened, so their elements are not
// checked.
func CheckFlatPaths(m map[string]any) error {
	written := map[string][]string{} // lowercased flattened path -> paths as written
	parents := map[string][]string{} // the same, for non-empty maps
	collectFlatPaths(m, "", "", written, parents)
	for _, path := range slices.Sorted(maps.Keys(written)) {
		if w := written[path]; len(w) > 1 {
			slices.Sort(w)
			return errors.Errorf("configuration keys [%s] and [%s] collide after flattening", w[0], w[1])
		}
		for i := range len(path) {
			if path[i] != '.' {
				continue
			}
			if parent, ok := written[path[:i]]; ok {
				return errors.Errorf("configuration keys [%s] and [%s] collide after flattening", parent[0], written[path][0])
			}
		}
	}
	// Keys are unique at each level, so a map path recorded twice comes from a dotted key.
	for _, path := range slices.Sorted(maps.Keys(parents)) {
		if w := parents[path]; len(w) > 1 {
			slices.Sort(w)
			return errors.Errorf("configuration keys [%s] and [%s] collide after flattening", w[0], w[1])
		}
	}
	return nil
}

// collectFlatPaths records the flattened path of every value in m, as koanf.Flatten computes it,
// in written, and of every non-empty map in parents. Paths as written quote dotted keys, so
// `fsc.id: a` is recorded as `"fsc.id"` and `fsc: {id: b}` as `fsc.id`.
func collectFlatPaths(m map[string]any, lowerPrefix, prefix string, written, parents map[string][]string) {
	for key, val := range m {
		path := lowerPrefix + strings.ToLower(key)
		asWritten := prefix + key
		if strings.Contains(key, ".") {
			asWritten = prefix + strconv.Quote(key)
		}
		if nested, ok := val.(map[string]any); ok && len(nested) > 0 {
			parents[path] = append(parents[path], asWritten)
			collectFlatPaths(nested, path+".", asWritten+".", written, parents)
			continue
		}
		written[path] = append(written[path], asWritten)
	}
}

// lowercaseMapKeys recursively converts all map keys to lowercase. path locates m in the
// configuration, as written, and names the keys in the error returned when two of them collide.
func lowercaseMapKeys(m map[string]any, path string) (map[string]any, error) {
	out := make(map[string]any, len(m))
	originals := make(map[string]string, len(m))
	for key, val := range m {
		lowerKey := strings.ToLower(key)
		if other, ok := originals[lowerKey]; ok {
			return nil, errors.Errorf("configuration keys [%s%s] and [%s%s] collide after lowercasing", path, min(key, other), path, max(key, other))
		}
		originals[lowerKey] = key
		lowerVal, err := lowercaseValue(val, path+key)
		if err != nil {
			return nil, err
		}
		out[lowerKey] = lowerVal
	}
	return out, nil
}

// lowercaseValue lowercases the keys of every map nested in val, descending into lists.
func lowercaseValue(val any, path string) (any, error) {
	switch v := val.(type) {
	case map[string]any:
		return lowercaseMapKeys(v, path+".")
	case []any:
		for i, nested := range v {
			lowerNested, err := lowercaseValue(nested, path+"["+strconv.Itoa(i)+"]")
			if err != nil {
				return nil, err
			}
			v[i] = lowerNested
		}
	}
	return val, nil
}

// CustomDecodeHook parses strings of the format "[thing1, thing2, thing3]" into string
// slices, trimming whitespace around each element. "[]" decodes to an empty slice.
func CustomDecodeHook(f, _ reflect.Type, data any) (any, error) {
	if f.Kind() != reflect.String {
		return data, nil
	}

	raw, ok := data.(string)
	if !ok {
		return nil, errors.Errorf("unexpected data type [%T]", data)
	}
	l := len(raw)
	if l > 1 && raw[0] == '[' && raw[l-1] == ']' {
		inner := strings.TrimSpace(raw[1 : l-1])
		if inner == "" {
			return []string{}, nil
		}
		slice := strings.Split(inner, ",")
		for i, v := range slice {
			slice[i] = strings.TrimSpace(v)
		}
		return slice, nil
	}

	return data, nil
}

// StrictUnmarshalSubtree decodes a raw configuration subtree into output, returning an error
// that names any key with no corresponding field. Unlike config.Provider.UnmarshalKey it does
// not read files: a `{file: ...}` map decodes to the path, not to the file's contents.
func StrictUnmarshalSubtree(raw map[string]any, output any) error {
	// ErrorUnused is scoped here rather than set globally, which would reject every SDK
	// extension section. The file-reading hooks are omitted because they call os.ReadFile
	// before TranslatePath has run, which breaks relative paths.
	decoder, err := mapstructure.NewDecoder(&mapstructure.DecoderConfig{
		ErrorUnused:      true,
		Result:           output,
		WeaklyTypedInput: true,
		TagName:          "yaml",
		DecodeHook: mapstructure.ComposeDecodeHookFunc(
			mapstructure.StringToTimeDurationHookFunc(),
			CustomDecodeHook,
		),
	})
	if err != nil {
		return errors.Wrap(err, "failed building strict decoder")
	}
	return decoder.Decode(raw)
}
