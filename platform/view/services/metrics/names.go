/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package metrics

import (
	"maps"
	"slices"
	"strings"
)

// namespaceReplacers drop the module path and the platform/ level. A package under
// internal/view, internal/fabric or internal/chaguar is named as if it were under the
// platform/ directory of the same platform, so the namespace names the platform, and a
// package that moves between the two trees keeps its metric and tracer names.
var namespaceReplacers = map[string]string{
	"github.com_hyperledger-labs_fabric-smart-client_platform":         "fsc",
	"github.com_hyperledger-labs_fabric-smart-client_internal_view":    "fsc_view",
	"github.com_hyperledger-labs_fabric-smart-client_internal_fabric":  "fsc_fabric",
	"github.com_hyperledger-labs_fabric-smart-client_internal_chaguar": "fsc_chaguar",
}

// NamespaceReplacers returns a new copy of the default replacements [Namespace] applies
// to a metric or tracer namespace, which the RegisterReplacer of package prometheus and
// of package tracing each start from. The caller may change the returned map without
// affecting later calls. Besides those two packages, it exists for tooling that computes
// metric and tracer names without registering them, such as FSC's layout test.
func NamespaceReplacers() map[string]string {
	return maps.Clone(namespaceReplacers)
}

// Namespace returns the metric or tracer namespace and subsystem for the package at
// pkgPath: params are appended to its path first, the last element becomes subsystem,
// and the rest, joined with "_", becomes namespace, with every occurrence of a key of
// replacements replaced by its value. Where several keys match at the same position,
// the longest one is replaced. Packages prometheus and tracing name their metrics and
// spans with it; it also exists for tooling that computes those names without
// registering them, such as FSC's layout test.
func Namespace(pkgPath string, replacements map[string]string, params ...string) (namespace, subsystem string) {
	parts := append(strings.Split(pkgPath, "/"), params...)
	subsystem = parts[len(parts)-1]
	namespace = replaceLongestFirst(strings.Join(parts[:len(parts)-1], "_"), replacements)
	return namespace, subsystem
}

// replaceLongestFirst scans s once from left to right and does not scan a replaced part
// again; where several keys match at the same position, the longest one wins.
// pkg/logging has the same function: pkg/ imports no platform code.
func replaceLongestFirst(s string, replacements map[string]string) string {
	keys := slices.SortedFunc(maps.Keys(replacements), func(a, b string) int { return len(b) - len(a) })
	oldnew := make([]string, 0, 2*len(keys))
	for _, k := range keys {
		oldnew = append(oldnew, k, replacements[k])
	}
	return strings.NewReplacer(oldnew...).Replace(s)
}
