/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fsc

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	nwonode "github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc/node"
	fscnode "github.com/hyperledger-labs/fabric-smart-client/node"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
)

// fscModule is the root module of the FSC releases buildAtRelease builds, and
// the module path their generated mains import FSC packages from. The
// integration module and the two submodules it requires are paths below it.
const fscModule = "github.com/hyperledger-labs/fabric-smart-client"

// treeModule returns the module path of the FSC root module this harness is
// built against, major-version suffix included: the module path the generated
// mains of the current tree import FSC packages from.
func treeModule() string {
	return strings.TrimSuffix(reflect.TypeFor[fscnode.Node]().PkgPath(), "/node")
}

// releaseModules are the FSC modules a node's generated main depends on, as
// subdirectories of fscModule; "" is the root module. A release build pins
// each of them, because the integration module requires the other three at
// the zero pseudo-version and fills them in with replace directives, which Go
// ignores outside the main module.
var releaseModules = []string{
	"",
	"integration",
	"platform/fabric/services/state/cc/query",
	"platform/view/services/comm/host/libp2p",
}

// buildAtRelease builds the generated main of node against the FSC release
// release and returns the path of the binary. release is a module version, a
// tag such as v0.28.0 or a commit, or the absolute path of a checkout of the
// repository. The main package is the one nwo generates for this test, from the
// node template of release (see nodeTemplateAt), so every package it imports, the
// views and SDKs the topology registers among them, must exist at release. The
// packages that v0.32 moved are the exception: a release that has one at its old
// path, as every release before v0.32 does, gets its main importing it there (see
// sdkImportsAt), and a release before v0.32, which has no sdk.Compose, gets the node's
// modules as its constructor chain (see legacyNode).
//
// The replicas of a node share its generated main and its binary, in a directory
// next to the main, one per release. Every call rebuilds it, because nwo
// regenerates the main of each network; Go's build cache makes a rebuild of
// unchanged sources cheap. It is built without the race detector and coverage,
// outside any workspace and with GOFLAGS cleared in the environment; GOFLAGS set
// with go env -w still apply.
func (p *Platform) buildAtRelease(node *nwonode.Replica, release string) (string, error) {
	dir := filepath.Join(p.NodeCmdDir(node)+"-release", sanitizeRelease(release))
	bin := filepath.Join(dir, "node")

	text, err := nodeTemplateAt(release, &p.Topology.Templates)
	if err != nil {
		return "", err
	}
	legacy, err := moduleHasPackage(release, "", "platform/view/sdk/dig")
	if err != nil {
		return "", err
	}
	if legacy {
		n, err := legacyNode(node.Node)
		if err != nil {
			return "", err
		}
		peer := *node.Peer
		peer.Node = n
		node = &nwonode.Replica{Peer: &peer, UniqueName: node.UniqueName}
	}
	var src bytes.Buffer
	if err := p.renderMain(&src, node, text, fscModule, legacy); err != nil {
		return "", err
	}
	main, err := sdkImportsAt(release, src.Bytes())
	if err != nil {
		return "", err
	}
	targets, err := releaseTargets(release)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), main, 0o644); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(releaseGoMod(targets)), 0o644); err != nil {
		return "", err
	}
	logger.Infof("building [%s] at FSC release [%s]", node.Name, release)
	if _, err := releaseGo(dir, "build", "-mod=mod", "-o", bin, "."); err != nil {
		return "", errors.Wrapf(err, "failed to build [%s] at FSC release [%s]", node.Name, release)
	}
	return bin, nil
}

// movedPackages are the packages a generated main may import that releases before
// v0.32 have at another path: each package of the root module, given below the
// module, and its path at those releases.
var movedPackages = []struct{ current, old string }{
	{"platform/view/sdk", "platform/view/sdk/dig"},
	{"platform/fabric/sdk", "platform/fabric/sdk/dig"},
	{"platform/chaguar/sdk", "platform/fabricx/sdk/dig"},
	{"platform/view/services/viewservice", "platform/view/services/view"},
}

// legacyPlatforms are the platform modules a release before v0.32 builds, in the order a
// node lists them; each package has a NewSDK(registry) there. legacyLibp2p, the libp2p
// support, goes on top of them with its NewFrom(parent).
var (
	legacyPlatforms = []string{
		fscModule + "/platform/view/sdk.Module",
		fscModule + "/platform/fabric/sdk.Module",
		fscModule + "/platform/chaguar/sdk.Module",
	}
	legacyLibp2p = fscModule + "/integration/nwo/fsc/support/libp2p.Module"
)

// legacyNode returns n, or, if n has modules, a copy whose SDK is the constructor chain a
// release before v0.32 builds those modules with: the topmost of the view, Fabric and Chaguar
// modules becomes its package's NewSDK(n), and the libp2p support NewFrom(...) around it. The
// copy imports only the module packages the chain names. A module list that does not start
// with the view module, skips a platform or has another module fails, naming the module.
// ponytail: delete once FSC_OLDER_RELEASE and FSC_PREVIOUS_RELEASE are v0.32 or later.
func legacyNode(n *nwonode.Node) (*nwonode.Node, error) {
	if len(n.Modules) == 0 {
		return n, nil
	}
	platforms, libp2p := 0, false
	for _, m := range n.Modules {
		switch {
		case !libp2p && platforms < len(legacyPlatforms) && m.Type == legacyPlatforms[platforms]:
			platforms++
		case !libp2p && platforms > 0 && m.Type == legacyLibp2p:
			libp2p = true
		default:
			return nil, errors.Errorf("node [%s]: module [%s] has no constructor at a release before v0.32", n.Name, m.Type)
		}
	}
	top := legacyPlatforms[platforms-1]
	sdk := n.Alias(pkgOf(top)) + ".NewSDK(n)"
	used := map[string]bool{pkgOf(top): true}
	if libp2p {
		sdk = n.Alias(pkgOf(legacyLibp2p)) + ".NewFrom(" + sdk + ")"
		used[pkgOf(legacyLibp2p)] = true
	}
	c := *n
	c.SDKs = []nwonode.SDKEntry{{Type: sdk}}
	c.Imports = nil
	for _, imp := range n.Imports {
		if used[imp] || !isModulePackage(n, imp) {
			c.Imports = append(c.Imports, imp)
		}
	}
	return &c, nil
}

// isModulePackage reports whether imp is the package of one of n's modules.
func isModulePackage(n *nwonode.Node, imp string) bool {
	return slices.ContainsFunc(n.Modules, func(m nwonode.ModuleEntry) bool { return pkgOf(m.Type) == imp })
}

// pkgOf returns the package path of typ, a type given as "<package path>.<name>".
func pkgOf(typ string) string { return typ[:strings.LastIndex(typ, ".")] }

// sdkImportsAt returns src, a main rendered for fscModule, with the import of each
// of movedPackages rewritten to its old path if release has the package there.
func sdkImportsAt(release string, src []byte) ([]byte, error) {
	for _, m := range movedPackages {
		imp := []byte(`"` + fscModule + "/" + m.current + `"`)
		if !bytes.Contains(src, imp) {
			continue
		}
		ok, err := moduleHasPackage(release, "", m.old)
		if err != nil {
			return nil, err
		}
		if ok {
			src = bytes.ReplaceAll(src, imp, []byte(`"`+fscModule+"/"+m.old+`"`))
		}
	}
	return src, nil
}

// releaseTargets returns, for each of releaseModules, what the release build
// replaces it with: a directory of the checkout release, or the module version
// release resolves to. A tag of the root module names the release of every
// module: v0.28.0 resolves the integration module to its tag integration/v0.28.0.
func releaseTargets(release string) (map[string]string, error) {
	if err := checkRelease(release); err != nil {
		return nil, err
	}
	targets := map[string]string{}
	if filepath.IsAbs(release) {
		for _, m := range releaseModules {
			targets[m] = filepath.Join(release, m)
		}
		return targets, nil
	}
	for _, m := range releaseModules {
		out, err := releaseGo(os.TempDir(), "list", "-m", "-f", "{{.Version}}", modulePath(m)+"@"+release)
		if err != nil {
			return nil, errors.Wrapf(err, "failed to resolve [%s] at [%s]", modulePath(m), release)
		}
		targets[m] = strings.TrimSpace(out)
	}
	return targets, nil
}

// releaseGoMod returns the go.mod of a release build. targets maps each of
// releaseModules to a module version or a directory, as releaseTargets returns.
// It names no go version: the build fills in the toolchain's own.
func releaseGoMod(targets map[string]string) string {
	var b strings.Builder
	b.WriteString("module fscrelease\n\nrequire (\n")
	for _, m := range releaseModules[:2] {
		// A directory is replaced anyway, so its require only needs a valid version.
		v := targets[m]
		if filepath.IsAbs(v) {
			v = "v0.0.0-00010101000000-000000000000"
		}
		b.WriteString("\t" + modulePath(m) + " " + v + "\n")
	}
	b.WriteString(")\n\nreplace (\n")
	for _, m := range releaseModules {
		b.WriteString("\t" + modulePath(m) + " => ")
		if filepath.IsAbs(targets[m]) {
			b.WriteString(targets[m] + "\n")
		} else {
			b.WriteString(modulePath(m) + " " + targets[m] + "\n")
		}
	}
	b.WriteString(")\n")
	return b.String()
}

// ReleaseHasPackage reports whether the FSC release release, as buildAtRelease
// takes it, contains the package pkg of the integration module, given as a path
// below the module such as fabric/mixedversion/views. A suite whose views are
// missing at a release cannot run a node of that release.
func ReleaseHasPackage(release, pkg string) (bool, error) {
	return moduleHasPackage(release, "integration", pkg)
}

// moduleHasPackage reports whether module m, one of releaseModules, contains the
// package pkg, a path below the module, at the FSC release release.
func moduleHasPackage(release, m, pkg string) (bool, error) {
	if err := checkRelease(release); err != nil {
		return false, err
	}
	dir := filepath.Join(release, m)
	if !filepath.IsAbs(release) {
		out, err := releaseGo(os.TempDir(), "mod", "download", "-json", modulePath(m)+"@"+release)
		if err != nil {
			return false, errors.Wrapf(err, "failed to download [%s] at [%s]", modulePath(m), release)
		}
		var mod struct{ Dir string }
		if err := json.Unmarshal([]byte(out), &mod); err != nil {
			return false, errors.Wrap(err, "failed to parse go mod download output")
		}
		dir = mod.Dir
	}
	_, err := os.Stat(filepath.Join(dir, filepath.FromSlash(pkg)))
	if os.IsNotExist(err) {
		return false, nil
	}
	return err == nil, err
}

// nodeTemplateAt returns the node template to build a node at the FSC release release:
// templates' own, unless it is the default and release has no node/cli package; then
// nwonode.TemplateWithoutCLI.
func nodeTemplateAt(release string, templates *Templates) (string, error) {
	if templates.Node != "" {
		return templates.Node, nil
	}
	ok, err := moduleHasPackage(release, "", "node/cli")
	if err != nil || ok {
		return nwonode.DefaultTemplate, err
	}
	return nwonode.TemplateWithoutCLI, nil
}

func modulePath(m string) string {
	if m == "" {
		return fscModule
	}
	return fscModule + "/" + m
}

// checkRelease refuses a relative path, which would be taken for a module version
// and resolve against whichever directory the test runs in.
func checkRelease(release string) error {
	if !filepath.IsAbs(release) && (strings.HasPrefix(release, ".") || strings.ContainsRune(release, filepath.Separator)) {
		return errors.Errorf("FSC release [%s]: a checkout must be given as an absolute path", release)
	}
	return nil
}

// sanitizeRelease turns release, a version or a path, into a directory name.
func sanitizeRelease(release string) string {
	return strings.ReplaceAll(release, string(filepath.Separator), "_")
}

// releaseGo runs the go command in dir for a release build: outside any
// workspace and with GOFLAGS cleared in the environment, which may name the race
// detector, coverage or -mod settings of the calling module. The rest of the go
// environment, such as GOPROXY, applies.
func releaseGo(dir string, args ...string) (string, error) {
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", errors.Wrapf(err, "go %s: %s", strings.Join(args, " "), stderr.String())
	}
	return string(out), nil
}
