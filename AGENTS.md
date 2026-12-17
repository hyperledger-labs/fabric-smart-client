# AGENTS.md

**Fabric Smart Client (FSC)** is a client-side framework for Hyperledger Fabric
and Chaguar that models distributed business processes as interactive protocols
of composable _views_, so developers write business logic instead of low-level
blockchain plumbing.

Go project (root module `github.com/hyperledger-labs/fabric-smart-client`),
built with `make`. `CLAUDE.md` is a symlink to this file.

## Essential commands

```bash
make checks         # golangci-lint + `go fix` in every module, docs links, SPDX license lines, fixture generator build; apply fixes with `make go-fix-apply`
make docs-lint      # markdownlint on every tracked .md (Docker, not in make checks); make docs-lint-fix applies safe fixes
make lint           # golangci-lint (use make lint-auto-fix to autofix)
make tidy           # go mod tidy across all modules
make generate-protos     # regenerate protobuf files
make install-tools       # install dev tools (pins: tools/go.mod; ginkgo: integration/go.mod)
make unit-tests     # unit tests in every module, excluding Postgres (-race -cover -shuffle=on)
make unit-tests-root     # one module only: -root, -integration, -extensions or -examples
make integration-tests   # integration tests (need Fabric binaries + Docker)
```

If `make lint` reports a file outside your working tree, the `golangci-lint`
cache is stale — common with several worktrees. Run `golangci-lint cache clean`
and re-run; see
[`docs/dev/development.md`](docs/dev/development.md#lint-failures-in-files-you-never-touched).

The `make` defaults assume the **primary checkout**: `FABRIC_BINARY_BASE` is
`$(PWD)/../fabric`, so `make install-fabric-bins` run from a worktree installs a
second Fabric next to that worktree. Pass `FABRIC_BINARY_BASE` explicitly, or
run it from the primary checkout — see
[`docs/dev/development.md`](docs/dev/development.md#fabric).

Run one unit test: `go test -run TestMyTest ./platform/view/...`. The full
integration suite is slow and needs Fabric binaries + Docker — run a focused
target locally (`make integration-tests-fabric-iou`) and let CI run the rest.
First-time setup, Fabric binaries, and Docker images are in
[`docs/dev/development.md`](docs/dev/development.md).

## Modules

FSC is a multi-module repository. `go build ./...` / `go test ./...` from the
root only sees the root module — the other five are invisible to it.

| Module          | Path                                       | Notes                                                                            |
| --------------- | ------------------------------------------ | -------------------------------------------------------------------------------- |
| root            | `.`                                        | the framework itself                                                             |
| integration     | `integration/`                             | test harness (`nwo`) + integration suites; `replace`s root, `cc/query`, `libp2p` |
| libp2p host     | `platform/view/services/comm/host/libp2p/` | optional comm driver; `replace`s root                                            |
| chaincode query | `platform/fabric/services/state/cc/query/` | chaincode, does not depend on root                                               |
| tools           | `tools/`                                   | dev-tool pins (`module tools`); not released                                     |
| examples        | `examples/`                                | demos; `replace`s root and `integration`; not released                           |

- **Dependency changes**: run `make tidy` (`scripts/gomate.sh tidy` — tidies
  _every_ module), not `go mod tidy` in one place. To bump a dep everywhere:
  `./scripts/gomate.sh update github.com/some/dep@v1.2.3`.
- A dependency used only by code under `integration/`, `examples/` or the
  libp2p host belongs in _that_ module's `go.mod`, not the root one.
- **Releases** are cut by a maintainer with `make release-prepare`,
  `make release-pr` and `make release-publish` (`scripts/release.sh`), which tag
  every module except `tools` and `examples` with the same version; a change in
  a submodule is consumable downstream only after the next release. The steps
  are in [`docs/dev/releasing.md`](docs/dev/releasing.md). Never run
  `make release-pr` or `make release-publish` without `DRY_RUN=1`: they push to
  GitHub and tag.

## Where to look next

Read these on demand — don't load them up front.

| Topic                                                                 | For people                                                                           | Agent checklist                                                        |
| --------------------------------------------------------------------- | ------------------------------------------------------------------------------------ | ---------------------------------------------------------------------- |
| View/session programming model (views, sessions, initiator/responder) | [`docs/platform/view/programming-model.md`](docs/platform/view/programming-model.md) |                                                                        |
| Platform layout, SDK composition, `dig` DI, multi-network             | [`docs/dev/architecture.md`](docs/dev/architecture.md)                               | [`docs/agents/architecture.md`](docs/agents/architecture.md)           |
| Code organization, errors, logging, storage, identity, security       | [`docs/dev/conventions.md`](docs/dev/conventions.md)                                 | [`docs/agents/conventions.md`](docs/agents/conventions.md)             |
| Unit tests, mocks, fixtures, fuzzing (e.g. `assert` vs `require`)     | [`docs/dev/testing.md`](docs/dev/testing.md)                                         | [`docs/agents/testing.md`](docs/agents/testing.md)                     |
| Integration suites, authoring, fault-recovery tests                   | [`docs/dev/integration-tests/`](docs/dev/integration-tests/README.md)                | [`docs/agents/integration-tests.md`](docs/agents/integration-tests.md) |
| Node configuration (`core.yaml`)                                      | [`docs/configuration.md`](docs/configuration.md)                                     |                                                                        |
| Architecture overview & concepts                                      | [`docs/core-concepts.md`](docs/core-concepts.md)                                     |                                                                        |
| Contribution workflow                                                 | [`docs/dev/workflow.md`](docs/dev/workflow.md), [`CONTRIBUTING.md`](CONTRIBUTING.md) |                                                                        |
| Cutting a release                                                     | [`docs/dev/releasing.md`](docs/dev/releasing.md)                                     |                                                                        |
| Where documentation goes and how it is written                        | [`docs/dev/documentation.md`](docs/dev/documentation.md)                             |                                                                        |

## Documentation

[`docs/dev/documentation.md`](docs/dev/documentation.md) is the convention; read
it before writing any documentation. The rules that matter most:

- Documentation for people (everything under `docs/` except `docs/agents/`, the
  READMEs, `CONTRIBUTING.md`) is complete and self-contained, and never links
  into `docs/agents/`; `make checks` enforces the links.
- `AGENTS.md` and `docs/agents/` add only what helps an agent work consistently:
  rules, pitfalls, checks. An explanation goes into the page for people, and the
  agent page links to it.
- Documentation describes the **current implementation as a self-contained
  system**: not a changelog, no "previously" or "now instead of", history only
  as an input. The upgrade guides in `docs/upgrade/` are the exception.
- Godoc covers an exported identifier's contract, never why the code changed;
  style in [`docs/dev/conventions.md`](docs/dev/conventions.md#godoc).
- Update the documentation in the same commit as the code; delete what no longer
  holds.
- Markdown follows [Markdown style](docs/dev/documentation.md#markdown-style):
  80 columns, one `#` title, no skipped heading levels, descriptive link text,
  alt text on images; `make docs-lint` checks it.

## Conventions in one line

- **Errors**: use `pkg/errors`
  (`errors.New/Errorf/Wrap/Wrapf/WithMessage/WithMessagef/Join`); do not build
  or wrap errors with `fmt.Errorf`.
- **Logging**: `pkg/logging`.
- **New code**: platform code → `platform/<name>/`, in the package kind
  [What goes in which package](docs/dev/architecture.md#what-goes-in-which-package)
  names (platform API, `driver/` contracts, `services/<name>/`, `sdk/`
  wiring); libraries that import no platform code and nothing from
  `internal/` → `pkg/`; implementation that is not API → `internal/`. A new
  public package is a line in
  `internal/layout/testdata/public.txt`.
- **DI**: each platform is a `driver.Module` in its `sdk/sdk.go` (e.g.
  `platform/view/sdk/sdk.go`): provide in `Install`, register in `Init`; a
  node installs `sdk.Compose(n, mods...)`, the view module first, and
  `sdk.Wrap` runs the phases.
- **Mocks**: `counterfeiter` via `make generate-mocks`; every
  `//go:generate counterfeiter` directive passes
  `-header <relative path>/scripts/mock-header.txt` (see
  [`docs/dev/mocks.md`](docs/dev/mocks.md)).
- **License headers**: every Go and `.proto` file ends its header comment with
  `SPDX-License-Identifier: Apache-2.0`; copyright lines above it are optional
  (see [`docs/dev/conventions.md`](docs/dev/conventions.md#license-headers)).
- **Git**: run `make checks` before committing; sign off every commit
  (`git commit -s`, DCO); rebase, don't merge. Fixups during review, then
  autosquash: a PR merges as one commit whose message describes the PR. See
  [`docs/dev/workflow.md`](docs/dev/workflow.md#commit-hygiene),
  [`docs/dev/signing.md`](docs/dev/signing.md),
  [`docs/dev/rebasing.md`](docs/dev/rebasing.md).
- **Docs**: a change that leaves any documentation wrong is not finished —
  update the page
  [`docs/dev/documentation.md`](docs/dev/documentation.md#where-documentation-goes)
  names, in the same commit; see [Documentation](#documentation).

## Related projects

- **Panurus** (token layer built _on_ FSC, formerly Token SDK):
  <https://github.com/LFDT-Panurus/panurus>
- **Chaguar Committer** (what the `chaguar` platform submits to):
  <https://github.com/Chaguar/committer>
- Community: LFDT Discord `#fabric-smart-client`
