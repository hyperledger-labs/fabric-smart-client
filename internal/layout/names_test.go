/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package layout

import (
	"fmt"
	"go/ast"
	"go/token"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics"
)

const derivedNamesFile = "testdata/derived-names.txt"

const derivedNamesHeader = `# Logger, metric and tracer names that packages derive from their path. A
# diff renames them for operators: add a default replacer, or list
# the rename in the operator section of docs/upgrade/v0.31-to-v0.32.md.
# Regenerate with: go test ./internal/layout -update
`

// loggingPkg, tracingPkg and metricsPkg are module-relative paths of the packages whose
// callers derivedNames looks for.
const (
	loggingPkg = "pkg/logging"
	tracingPkg = "platform/view/services/tracing"
	metricsPkg = "platform/view/services/metrics"
)

// loggerMethods and metricMethods are the method names derivedNames treats as deriving a
// logger or a metric name from the caller's package path.
var (
	loggerMethods = []string{"MustGetLogger", "GetLogger"}
	metricMethods = []string{"NewCounter", "NewGauge", "NewHistogram"}
)

// literalParams returns the string value of every argument of a call, or ok=false if any
// argument is not a string literal: a logger, metric or tracer call derives its name from
// its package path and these params (see logging.LoggerName, metrics.Namespace), so a
// non-literal argument would derive a name the walk below cannot compute statically.
func literalParams(args []ast.Expr) (params []string, ok bool) {
	for _, a := range args {
		lit, isLit := a.(*ast.BasicLit)
		if !isLit || lit.Kind != token.STRING {
			return nil, false
		}
		v, err := strconv.Unquote(lit.Value)
		if err != nil {
			return nil, false
		}
		params = append(params, v)
	}
	return params, true
}

// derivedNames returns one line per logger, metric or tracer name a non-test file of the
// module derives from its package path through package names: "logger <name>" for a call
// to <logging>.MustGetLogger or <logging>.GetLogger (or, inside pkg/logging itself, the
// unqualified call) whose arguments, if any, are all string literals, "metrics
// <namespace>_<subsystem>" for a call to a method named NewCounter, NewGauge or
// NewHistogram in a file outside platform/view/services/metrics/, and "tracing
// <namespace>_<subsystem>" for a call to <tracing>.WithMetricsOpts. A logger call with a
// non-literal argument fails the test, naming the file and line, instead of silently
// deriving no name for it. The lines are sorted and without duplicates.
func derivedNames(t *testing.T) []string {
	t.Helper()
	root, modPath := moduleRoot(t)
	var lines []string
	walkGoFiles(t, root, root, 0, func(rel, _ string, f *ast.File, test bool, fset *token.FileSet) error {
		if test {
			return nil
		}
		pkgPath := modPath + "/" + rel
		loggingName := importName(f, modPath+"/"+loggingPkg, "logging")
		inLoggingPkg := rel == loggingPkg
		tracingName := importName(f, modPath+"/"+tracingPkg, "tracing")
		inMetricsPkg := rel == metricsPkg || strings.HasPrefix(rel, metricsPkg+"/")

		loggerCall := func(call *ast.CallExpr) {
			params, ok := literalParams(call.Args)
			if !ok {
				t.Fatalf("%s: logger call with a non-literal argument", fset.Position(call.Pos()))
			}
			lines = append(lines, "logger "+logging.LoggerName(pkgPath, params...))
		}

		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			switch fn := call.Fun.(type) {
			case *ast.SelectorExpr:
				if !inMetricsPkg && slices.Contains(metricMethods, fn.Sel.Name) {
					ns, ss := metrics.Namespace(pkgPath, metrics.NamespaceReplacers())
					lines = append(lines, "metrics "+ns+"_"+ss)
				}
				pkg, ok := fn.X.(*ast.Ident)
				if !ok {
					return true
				}
				if pkg.Name == loggingName && slices.Contains(loggerMethods, fn.Sel.Name) {
					loggerCall(call)
				}
				if pkg.Name == tracingName && fn.Sel.Name == "WithMetricsOpts" {
					ns, ss := metrics.Namespace(pkgPath, metrics.NamespaceReplacers())
					lines = append(lines, "tracing "+ns+"_"+ss)
				}
			case *ast.Ident:
				if inLoggingPkg && slices.Contains(loggerMethods, fn.Name) {
					loggerCall(call)
				}
			}
			return true
		})
		return nil
	})
	slices.Sort(lines)
	return slices.Compact(lines)
}

// The logger, metric and tracer names packages derive from their path are the ones in
// testdata/derived-names.txt. A package move changes a name unless a default replacer
// of pkg/logging or platform/view/services/metrics keeps it, or the move's commit lists the rename in the operator
// section of docs/upgrade/v0.31-to-v0.32.md and updates this file.
//
//nolint:paralleltest // with -update, writes testdata/derived-names.txt
func TestDerivedNames(t *testing.T) {
	got := derivedNames(t)
	require.NotEmpty(t, got)

	if *update {
		writeLines(t, derivedNamesFile, derivedNamesHeader, got)
		return
	}
	added, removed := diff(readLines(t, derivedNamesFile), got)
	if len(added) > 0 || len(removed) > 0 {
		require.Fail(t, fmt.Sprintf("derived names changed: added %v, removed %v", added, removed))
	}
}
