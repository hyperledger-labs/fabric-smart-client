.PHONY: checks
checks: lint go-fix docs-links license-headers fixture-generator ## Run all code checks (lint + go fix + docs links + license headers + fixture generator build)

#########################
# Fixture generator
#########################

# generate.go and dump.go have `//go:build ignore`, so go build ./..., go vet, the
# linters and the tests all skip them; they compile only when a release PR runs
# generate.sh --local. Building them here catches a broken generator before that.
.PHONY: fixture-generator
fixture-generator: ## Check that the storage fixture generator compiles
	@echo "Checking the storage fixture generator..."
	@go build -o /dev/null ./internal/fabric/storage/schema/testdata/generate.go
	@go build -o /dev/null ./internal/fabric/storage/schema/testdata/dump.go

#########################
# License headers
#########################

# goheader checks the header of hand-written Go files but, like every linter,
# skips generated ones. This check covers every Go and .proto file git does not
# ignore, tracked or not yet added, mocks and protobuf code included, and
# requires an SPDX line anywhere in the file; the placement is goheader's job
# (see docs/dev/conventions.md#license-headers).
.PHONY: license-headers
license-headers: ## Check that every Go and .proto file git does not ignore has an SPDX license line
	@echo "Checking license headers..."
	@missing=$$(git grep --untracked -L 'SPDX-License-Identifier: Apache-2.0' -- '*.go' '*.proto'); \
	if [ -n "$$missing" ]; then \
		echo "$$missing"; \
		echo "these files have no SPDX license line (docs/dev/conventions.md#license-headers)"; exit 1; \
	fi

#########################
# Docs links
#########################

# Documentation for people is self-contained: only AGENTS.md and docs/agents/ may link
# into docs/agents/ (see docs/dev/documentation.md).
.PHONY: docs-links
docs-links: ## Check that no page for people links into docs/agents/
	@echo "Checking docs links..."
	@if git grep -nE '\]\([^)]*agents/' -- '*.md' ':!AGENTS.md' ':!CLAUDE.md' ':!docs/agents/'; then \
		echo "these pages link into docs/agents/; link the page for people instead (docs/dev/documentation.md)"; exit 1; \
	fi

#########################
# Docs lint
#########################

# markdownlint-cli2 checks the Markdown style of docs/dev/documentation.md with the
# rules in .markdownlint-cli2.yaml. It runs in Docker, so the check needs no Node
# toolchain. The files come from git, which skips untracked scratch files. Not part
# of `checks`: CI runs the same version through markdownlint-cli2-action in
# .github/workflows/git.yml; keep the two in step.
MARKDOWNLINT_IMAGE ?= davidanson/markdownlint-cli2:v0.24.2@sha256:c768e94d8bb161c449bde28f60656929ca1f02c3010a405f65c9cac71563a889
MARKDOWNLINT = docker run --rm -u $$(id -u):$$(id -g) -v "$(CURDIR)":/workdir $(MARKDOWNLINT_IMAGE)

.PHONY: docs-lint
docs-lint: ## Check the Markdown style of every tracked .md file
	@$(MARKDOWNLINT) $$(git ls-files '*.md')

.PHONY: docs-lint-fix
docs-lint-fix: ## Apply the Markdown fixes markdownlint can make itself
	@$(MARKDOWNLINT) --fix $$(git ls-files '*.md')

#########################
# Lint
#########################

# golangci-lint and go fix both only ever see a single module, so they have to
# be run once per module.
#
# Modules are discovered through git rather than a filesystem walk: a plain
# `find` also descends into untracked scratch directories and into nested git
# worktrees checked out under the repo (e.g. .claude/worktrees/<branch>), and
# would lint code that is not part of this checkout. That needed an
# ever-growing list of -not -path exclusions; git needs none.
#
# tools/ is excluded on purpose: it is a build-tagged dependency pin with no
# buildable package, and golangci-lint fails there with "no go files to
# analyze".
GO_MODULE_DIRS = $(shell git ls-files \
	| grep -E '(^|/)go\.mod$$' \
	| xargs -n1 dirname \
	| grep -vx tools \
	| sort)

# run command $(2) in each module of $(1), reporting every module that fails
# rather than stopping at the first
define in_modules
	rc=0; \
	for dir in $(1); do \
		echo "  -> $$dir"; \
		(cd $$dir && $(2)) || rc=1; \
	done; \
	exit $$rc
endef

# run a command in every module
in_all_modules = $(call in_modules,$(GO_MODULE_DIRS),$(1))

.PHONY: list-go-modules
list-go-modules: ## List the go modules covered by `make checks`
	@$(foreach dir,$(GO_MODULE_DIRS),echo "$(dir)";)

# Deliberately not --new-from-rev: that reports only issues attributable to
# changed lines, so it misses deletions (removing a license header adds no
# lines), misses issues on untouched lines of touched files, and disagrees with
# what CI enforces. It also saves no time, since golangci-lint analyses
# everything either way and only filters the report.
#
# A second pass lints the files that build only with the pkcs11 build tag; the
# first pass sees their disabled.go stand-ins instead. Only the modules in
# PKCS11_MODULE_DIRS have such files.
PKCS11_MODULE_DIRS = . integration

.PHONY: lint
lint: ## Run linter
	@echo "Running Go Linters..."
	@$(call in_all_modules,golangci-lint run --color=always --timeout=4m)
	@echo "Running Go Linters with the pkcs11 build tag..."
	@$(call in_modules,$(PKCS11_MODULE_DIRS),golangci-lint run --color=always --timeout=4m --build-tags pkcs11)

.PHONY: lint-auto-fix
lint-auto-fix: ## Run linter with auto-fix
	@echo "Running Go Linters with auto-fix..."
	@$(call in_all_modules,golangci-lint run --color=always --timeout=4m --fix)
	@$(call in_modules,$(PKCS11_MODULE_DIRS),golangci-lint run --color=always --timeout=4m --build-tags pkcs11 --fix)

.PHONY: lint-fmt
lint-fmt: ## Run golangci-lint fmt in every module
	@echo "Running Go Formatters..."
	@$(call in_all_modules,golangci-lint fmt)

#########################
# Go fix
#########################

# `go-fix` only reports, which keeps `checks` read-only like `lint`.
# `go-fix-apply` is the same analysis, rewriting the code in place.
.PHONY: go-fix
go-fix: ## Report go fix modernizations (dry run)
	@echo "Running go fix..."
	@$(call in_all_modules,go fix -diff ./...)

.PHONY: go-fix-apply
go-fix-apply: ## Apply go fix modernizations in every module
	@echo "Applying go fix..."
	@$(call in_all_modules,go fix ./...)

#########################
# Vulnerabilities
#########################

# Not part of `checks`: it needs the tool installed (`make install-tools`) and
# queries the Go vulnerability database over the network. CI runs it per module
# in .github/workflows/govulncheck.yml.
.PHONY: govulncheck
govulncheck: ## Scan every module for known vulnerabilities
	@$(call in_all_modules,govulncheck ./...)
