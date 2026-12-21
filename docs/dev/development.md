# Development guide

This document provides guidelines and steps for setting up your local
development environment for the **Fabric Smart Client (FSC)**.

For general development best practices, see the following guidelines:

- [Chaguar Committer Development Guidelines](https://github.com/Chaguar/committer/blob/main/guidelines.md)
- [Panurus Development Guidelines](https://github.com/LFDT-Panurus/panurus/blob/main/docs/development/development.md)

## Prerequisites

Before you begin, ensure you have the following installed:

- **Go** — [Install Go](https://go.dev/doc/install) (see the required version in
  [`go.mod`](../../go.mod))
- **Docker** — [Install Docker Engine](https://docs.docker.com/engine) (or a
  compatible container manager)

## Fork and clone

Fork [the repository](https://github.com/hyperledger-labs/fabric-smart-client)
on GitHub, clone your fork, and add the main repository as the `upstream`
remote. Your fork is `origin`: you push branches there and open pull requests
from it. `upstream` is what you rebase onto (see [Rebasing](rebasing.md)).
Throughout this document, `$FSC_PATH` refers to the local path of your clone.

```bash
export FSC_PATH=$HOME/myprojects/fabric-smart-client
git clone https://github.com/YOUR_GITHUB_NAME/fabric-smart-client.git $FSC_PATH
cd $FSC_PATH
git remote add upstream https://github.com/hyperledger-labs/fabric-smart-client.git
git fetch upstream
```

Do each change on its own branch, started from upstream `main`:

```bash
git switch -c my-change upstream/main
```

## Setting up developer tools

FSC provides several helper tools for building, testing, and monitoring. Install
them using:

```bash
make install-tools install-linter-tool pull-images-monitoring pull-images-database
```

`make install-tools` installs the tools `tools/go.mod` pins (buf, counterfeiter,
apidiff, govulncheck and protoc-gen-go-grpc), and the `ginkgo` CLI at the
version `integration/go.mod` pins, so the CLI matches the Ginkgo library the
suites build with. `make install-linter-tool` downloads the golangci-lint
release that `GOLANGCI_LINT_VERSION` in the `Makefile` names.

`make generate-protos` needs only buf, no `protoc`. buf runs the plugins in
`buf.gen.yaml` through `go run`: protoc-gen-go at the version the root `go.mod`
pins, which is the protobuf runtime FSC builds against, and protoc-gen-go-grpc
from `tools/`.

Platform-specific tools are also required for **Fabric** and **Chaguar**.

### Fabric

Install the Fabric binaries and Docker images:

```bash
make install-fabric-bins pull-images-fabric
```

> [!IMPORTANT]
> `FABRIC_BINARY_BASE` defaults to `$(PWD)/../fabric`, which
> assumes you are in your primary checkout. Run this from a git worktree and it
> resolves to a sibling of the _worktree_: a second Fabric install in the wrong
> place, with no warning. From a worktree, either run the target from the
> primary checkout or pass the base explicitly:
>
> ```bash
> FABRIC_BINARY_BASE=$HOME/fabric make install-fabric-bins
> ```

Integration tests that deploy chaincode as a container also need the chaincode
images built once:

```bash
make chaincode-images
```

Rebuild them whenever you change a chaincode under
`integration/fabric/*/chaincode*`, `integration/nwo/fabric/chaincode/base` or
`examples/assettransfer/chaincode`.

To install a specific Fabric version, set the `FABRIC_VERSION` variable:

```bash
FABRIC_VERSION=3.1.0 make install-fabric-bins
```

The default `FABRIC_VERSION` is defined in the project
[Makefile](../../Makefile).

The `*_VERSION` variables at the top of the [Makefile](../../Makefile) also pin
every container image `make` pulls for the tests. nwo, the Postgres tests
(`postgrestest`) and the EVM example name the same images, registry and tag
included, and `TestImagePins` fails when they run an image the `Makefile` does
not pull: the one in `integration/nwo` checks nwo and `postgrestest`, the one in
`examples/evmiou/nwo/evm` checks Besu. A version bump therefore changes the
`Makefile` pin and the Go constant that names the image. Fabric's `baseos` and
`ccenv` are named differently: `make` retags them to
`hyperledger/fabric-baseos:latest` and `hyperledger/fabric-ccenv:latest`,
because the peer configuration names those tags, and `TestImagePins` does not
check them. Images come from `ghcr.io` where the project publishes there;
Grafana, Postgres and Besu come from Docker Hub and Jaeger from
`cr.jaegertracing.io`. The chaincode images `make chaincode-images` builds are
not pulled and have no pin.

### Chaguar

Install Chaguar configuration tools and Docker images:

```bash
make install-chaguar-tools pull-images-chaguar
```

`chaguar-faultrecovery-arma` also needs the Arma orderer image, 1.6 GB, which
`pull-images-chaguar` leaves out:

```bash
make chaguar-orderer-test-node
```

Chaguar ships a `configtxgen` and a `cryptogen` of its own, so the tools are
installed into a `chaguar` subdirectory of `FAB_BINS` rather than next to
fabric's binaries of the same name. Both toolchains can be installed at the same
time, and neither install target disturbs the other.

### EVM

The `examples-evmiou` target runs on a Besu development node in Docker. Pull
its image:

```bash
make pull-images-evm
```

To run the suite against an EVM node you started yourself, for example a Besu
node or network you run, set `EVM_ENDPOINT` (its JSON-RPC URL), `EVM_CHAIN_ID`
and `EVM_FUNDER_KEY` (the hex-encoded private key of a funded account); the
suite then starts no Besu container. See
[the example's README](../../examples/evmiou/README.md#running-against-your-own-evm-node).

### Set `FAB_BINS`

Most integration tests require the Fabric or Chaguar binaries to launch a local
test network. Set the `FAB_BINS` environment variable to point to the directory
containing these binaries:

```bash
export FAB_BINS=$FSC_PATH/../fabric/bin
```

One variable covers both platforms: `fabric-*` suites read `$FAB_BINS`, and
`chaguar-*` suites read `$FAB_BINS/chaguar`, which is where
`make install-chaguar-tools` puts its tools.

> [!NOTE]
> Do _not_ store the Fabric binaries inside your fabric-smart-client
> repository. Doing so may cause integration tests to fail when installing
> chaincode.

## Running tests

FSC includes both unit tests and integration tests. Integration tests are
powered by `nwo` (Network Orchestrator), which programmatically creates DLT
networks and FSC application nodes.

### Code checks

`make checks` runs the linter and `go fix` across every module in the
repository, checks that no page for people links into `docs/agents/` (see
[Writing Documentation](documentation.md#two-audiences)), and checks that every
Go and `.proto` file has an SPDX license line (see
[License headers](conventions.md#license-headers)), and that the storage fixture
generator compiles:

```bash
make checks
```

| Target                   | What it does                                                                                 |
| ------------------------ | -------------------------------------------------------------------------------------------- |
| `make lint`              | `golangci-lint run` in every module, then again with `--build-tags pkcs11` (see below)       |
| `make lint-auto-fix`     | the same, with `--fix` to apply what `golangci-lint` can fix itself                          |
| `make lint-fmt`          | `golangci-lint fmt`, applying the formatter configuration CI enforces                        |
| `make go-fix`            | reports the modernizations `go fix` suggests, without applying them                          |
| `make go-fix-apply`      | applies those modernizations, in every module                                                |
| `make docs-links`        | fails if a Markdown page other than `AGENTS.md` and `docs/agents/` links into `docs/agents/` |
| `make license-headers`   | fails if a Go or `.proto` file git does not ignore has no `SPDX-License-Identifier` line     |
| `make fixture-generator` | builds the fixture generator (`generate.go`, `dump.go`), which `go build ./...` skips        |
| `make docs-lint`         | runs markdownlint-cli2 in Docker on every tracked `.md` file; not part of `make checks`      |
| `make docs-lint-fix`     | applies the fixes markdownlint can make itself; it does not wrap lines                       |

Run `make list-go-modules` to see which modules these targets cover.

Some files of the root and `integration` modules build only with the `pkcs11`
build tag, and a `disabled.go` next to them builds only without it. A single
`golangci-lint` run sees one set or the other, so `make lint`,
`make lint-auto-fix` and CI lint these two modules a second time with
`--build-tags pkcs11`.

> [!NOTE]
> Checking formatting by path — `gofmt -l platform integration` — also
> walks gitignored generated files, such as everything an integration run leaves
> under `integration/**/out/`, so your source looks unformatted when it is not.
> Check the tracked files instead:
>
> ```bash
> gofmt -l $(git ls-files '*.go')
> ```

### Unit tests

Run all unit tests:

```bash
make unit-tests
make unit-tests-postgres
make unit-tests-sdk
```

Use `make unit-tests` for the default unit-test suite. Use
`make unit-tests-postgres` only for tests that explicitly exercise the
PostgreSQL-backed storage implementations. It runs only root-module tests whose
top-level name contains `Postgres`, so name new Postgres tests accordingly;
`make unit-tests` skips them. Use `make unit-tests-sdk` when validating
dependency-injection wiring in SDK packages.

When your change is confined to one module, run just that module's target:

```bash
make unit-tests-root           # the framework itself
make unit-tests-integration    # nwo harness, shared helpers, Chaguar topologies
make unit-tests-extensions     # optional driver modules (today: the libp2p comm host)
make unit-tests-examples       # the demos of the examples module
```

To keep the feedback loop fast while working on a single package, scope the
root-module run with `TEST_PKGS`:

```bash
TEST_PKGS=./pkg/collections/... make unit-tests-root
TEST_PKGS=./platform/view/sdk go test -race -cover ./platform/view/sdk
```

For coverage analysis, `COVERAGE=1` makes any unit-test target leave a filtered
profile (the same filter CI reports through) in `./coverage.profile`; override
the path with `COVERAGE_PROFILE`:

```bash
COVERAGE=1 make unit-tests-root
go tool cover -func=coverage.profile
go tool cover -html=coverage.profile
```

To reproduce the filtered local coverage used in CI:

```bash
make coverage-local
```

### Integration tests

[Integration Tests](integration-tests/README.md) lists the suites and what each
covers. This section covers running them.

List all available integration tests:

```bash
make list-integration-tests
```

Run all integration tests:

```bash
make integration-tests
```

Run a specific integration test (e.g., Fabric IOU test):

```bash
make integration-tests-fabric-iou
```

> [!IMPORTANT]
> `go test` prints nothing for a package that passes, so a ginkgo
> suite whose filter matched **zero specs** reports `ok ... 9.5s` —
> indistinguishable from real success. Never take that as evidence that a
> focused run exercised anything. Add `-v` and read the `Ran N of M Specs` line;
> `N == 0` means the filter matched nothing.

Enable profiling for deeper analysis:

```bash
export FSCNODE_PROFILER=true
make integration-tests-fabric-iou
```

Enable coverage profiling:

```bash
mkdir -p covdata
GOCOVERDIR=covdata make integration-tests
go tool covdata textfmt -i=covdata -o profile.txt
```

#### One target at a time

Run one target at a time per machine. `make integration-tests` runs them one
after another. Under `make -j` or in a second shell, targets that share a
resource fail with `address already in use`, `port is already allocated` or
`container name ... is already in use`. Targets share these resources:

- Each suite takes its ports from a constant in `integration/ports.go`, and
  suites share them: `integration.IOUPort` backs `fabric/iou` and four `chaguar`
  suites.
- The monitoring containers bind fixed host ports, among them Jaeger 4317 and
  16686, Prometheus 9090 and Grafana 3000.
- Postgres containers are named after their database (`fr-bob`, `borrower-db`).
- Targets that run the same suite directory (see `INTEGRATION_DIR_<target>` in
  the `Makefile`, e.g. `fabric-iou` and `fabric-iou-libp2p`) share its `out/`
  directory, which `make clean-<target>` deletes.

CI runs each target as a job on its own runner, so this applies only locally.

### What CI gates

CI gates every pull request on the following. It drives the linter through
`golangci-lint-action` and `go fix` through its own workflow rather than through
these targets, so the right-hand column is the local equivalent, not the literal
CI command:

| CI check                                     | Local equivalent                  |
| -------------------------------------------- | --------------------------------- |
| `golangci-lint`, per module                  | `make lint`                       |
| `go fix -diff`                               | `make go-fix`                     |
| `go mod tidy` leaves no diff                 | `make tidy`                       |
| unit tests                                   | `make unit-tests`                 |
| PostgreSQL unit tests                        | `make unit-tests-postgres`        |
| integration suites                           | `make integration-tests-<target>` |
| `govulncheck`, per module                    | `make govulncheck`                |
| `buf breaking`, on proto changes             | `make buf-breaking`               |
| no page for people links into `docs/agents/` | `make docs-links`                 |

`make buf-breaking` needs the tool from `make install-tools` and the release
tags (`git fetch --tags`); set `BUF_AGAINST=<tag>` to compare against another
release.

`make govulncheck` needs the tool from `make install-tools`. Unlike CI, it exits
non-zero on any finding, including one already dismissed in code scanning, so a
failure here does not mean the pull request is red: CI reports to code scanning,
which gates only on findings new to the branch.

Scheduled workflows run what is too slow for every pull request: the fuzz
targets, the storage fixtures of the latest release, and the
`fabric-mixedversion` and `chaguar-mixedversion` suites, which run nodes of the
latest release next to nodes of the current tree. Both also run on pull requests
that change the code two releases share, such as schema steps or stored and wire
formats, and a failed nightly run opens or comments on the issue
`Mixed versions nightly run failed` (see
[Integration Tests](integration-tests/README.md#in-ci)). Start one by hand from
the Actions tab when a change affects them.

The OpenSSF Scorecard workflow runs weekly; start it by hand from the Actions
tab to rescore sooner, for example after changing a branch ruleset. It
publishes the scores shown by the README badge and reports its findings to
code scanning; it gates no pull request.

If your pull request only touches unit-tested code, `make checks` plus a
targeted `make unit-tests` is usually the fastest high-signal validation pass
before pushing. Before pushing for review, read
[Commit Hygiene](workflow.md#commit-hygiene).

## Troubleshooting

### Lint failures in files you never touched

`golangci-lint` keeps one machine-wide cache — `golangci-lint cache status`
prints the directory — shared by every checkout of the repository. Working in
more than one checkout, a second clone or a git worktree, can therefore surface
findings against files outside the tree you are linting. The giveaway is a path
that leaves your working directory:

```text
../other-worktree/node/internal/profile/profile_test.go:119:1: ...
```

Those findings are stale, not real. Clear the cache and re-run:

```bash
golangci-lint cache clean
make checks
```

`cache clean` can take a couple of minutes. Do this before chasing a `make lint`
failure you cannot reproduce by reading the code.

### Missing `FAB_BINS`

If integration tests fail early because Fabric binaries cannot be found, confirm
that `FAB_BINS` points to the directory created by `make install-fabric-bins`:

```bash
echo $FAB_BINS
ls $FAB_BINS            # fabric binaries
ls $FAB_BINS/chaguar    # Chaguar tools
```

### Fabric suites failing in `configtxgen`

Every `fabric-*` suite fails while generating artifacts when the `configtxgen`
and `cryptogen` in `$FAB_BINS` are the Chaguar ones rather than fabric's. This
happens when an older checkout installed the Chaguar tools directly into
`$FAB_BINS` instead of a subdirectory.
`make install-fabric-bins` will not repair it, because it skips the download
whenever `bin/peer version` already matches `FABRIC_VERSION`. Remove the
directory and re-install once:

```bash
rm -rf $(dirname $FAB_BINS)
make install-fabric-bins install-chaguar-tools
```

### Missing chaincode image

A test failing with `chaincode image "fsc-cc/..." not found` means the images
have not been built in this environment:

```bash
make chaincode-images
```

### Missing `ccaas` external builder

`ccaas external builder not found next to FAB_BINS` means `FAB_BINS` points at a
directory whose sibling `builders/ccaas` is absent. `make install-fabric-bins`
alone will not fix it: it skips the download whenever `bin/peer version` already
matches `FABRIC_VERSION`, which is exactly the state you are in. Remove the
directory and re-run the install so it re-downloads the full release tarball:

```bash
rm -rf $(dirname $FAB_BINS)
make install-fabric-bins
ls $(dirname $FAB_BINS)/builders/ccaas/bin
```

### PostgreSQL unit tests

The PostgreSQL-specific unit tests expect the container image pulled by
`make pull-images-database`. Run that target once before
`make unit-tests-postgres` on a new machine.

### Coverage for a single package

When you are improving unit-test coverage for one package, it is often easier to
generate coverage for just that package first:

```bash
go test -race -coverprofile=cov.out ./platform/view/sdk
go tool cover -func=cov.out
```

## Dependency management

FSC is a multi-module repository. Use
[`scripts/gomate.sh`](../../scripts/gomate.sh) to manage Go dependencies across
all modules at once.

Set up a Go workspace so your local editor and tooling resolve cross-module
imports correctly:

```bash
./scripts/gomate.sh initwork
```

Tidy all modules after any dependency change:

```bash
./scripts/gomate.sh tidy
```

Update a specific dependency across every module:

```bash
./scripts/gomate.sh update github.com/some/dep@v1.2.3
```

Omit the argument to update all direct dependencies to their latest versions:

```bash
./scripts/gomate.sh update
```

Updating all dependencies at once can introduce breaking changes; review the
result. Note that `gomate.sh tidy` can also be invoked via `make tidy`. After
updating, run `make tidy` and `make checks` to verify the result.

### Fabric and IBM crypto dependencies

[`dependabot.yml`](../../.github/dependabot.yml) excludes
`github.com/hyperledger/fabric*`, `github.com/IBM/idemix`, and
`github.com/IBM/mathlib` from the weekly version-update PRs. These track the
Fabric/Chaguar network binaries and the crypto stack, and bumping them often
needs matching non-dependency changes across modules, so they're updated by hand
with `gomate.sh update` on a regular cadence instead of arriving as unreviewed
weekly noise.

Dependabot's `ignore` suppresses both the weekly version-update PRs and the
auto-generated security-update PRs for these deps; there's no config to scope it
to one or the other. A GHSA against any of them still shows up as a Dependabot
alert (the repo's Security tab), it just won't arrive as a ready-made PR; treat
that alert the same as a routine bump and patch it by hand.

## Write your own integration test

[Authoring Integration Tests](integration-tests/authoring.md) walks through a
new suite: its directory and files, the topology, and registering its `make`
target.
