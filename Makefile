# Copyright IBM Corp. All Rights Reserved.
#
# SPDX-License-Identifier: Apache-2.0

#########################
# Pinned versions
#########################

FABRIC_VERSION ?= 3.1.5
FABRIC_TWO_DIGIT_VERSION = $(shell echo $(FABRIC_VERSION) | cut -d '.' -f 1,2)

CHAGUAR_TOOLS_VERSION ?= v1.0.5
CHAGUAR_COMMITTER_VERSION ?= 1.0.9
CHAGUAR_ORDERER_VERSION ?= 1.0.13

# scripts/release reports the pins listed in the table tested of
# scripts/release/data.go as the versions a release was tested with.
# postgrestest's defaultImage names the same tag; TestImagePins in
# integration/nwo fails when the two disagree.
POSTGRES_VERSION ?= 18.7-alpine

# Monitoring images. nwo runs the same refs; TestImagePins in integration/nwo fails
# when the two disagree.
JAEGER_VERSION ?= 2.23.0
PROMETHEUS_VERSION ?= v3.17.0
GRAFANA_VERSION ?= 13.4.0
EXPLORER_VERSION ?= 2.0.0

# The EVM example runs the same ref; TestImagePins in examples/evmiou/nwo/evm
# fails when the two disagree.
BESU_VERSION ?= 26.11.3

# Must match every `version:` in .github/workflows/golangci-lint.yml.
GOLANGCI_LINT_VERSION ?= v2.16.0

#########################
# Paths
#########################

# need to install fabric binaries outside of fsc tree for now (due to chaincode packaging issues)
FABRIC_BINARY_BASE ?= $(PWD)/../fabric
FAB_BINS ?= $(FABRIC_BINARY_BASE)/bin
# The Chaguar tools ship a configtxgen and a cryptogen of their own. Installing
# them into $(FAB_BINS) would overwrite fabric's, so they get their own
# subdirectory there and both toolchains can be installed at once. Keep in sync
# with fxconfig.BinSubdir.
CHAGUAR_BINS ?= $(FAB_BINS)/chaguar

# Run `make help` to find the supported targets
.DEFAULT_GOAL := help

.PHONY: help
help: ## List all commands with documentation
	@echo "Available commands:"
	@awk 'BEGIN {FS = ":.*?## "}; /^[a-zA-Z0-9_-]+:.*?## / {printf "\033[36m%-25s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

# lint, go fix, docs links and govulncheck
include checks.mk

#########################
# Tools
#########################

.PHONY: install-tools
install-tools: ## Install all tools
# Thanks for great inspiration https://marcofranssen.nl/manage-go-tools-via-go-modules
	@echo Installing tools from tools/tools.go
	@cd tools; cat tools.go | grep _ | awk -F'"' '{print $$2}' | xargs -tI % go install %
	@echo Installing ginkgo at the version integration/go.mod pins
	go -C integration install github.com/onsi/ginkgo/v2/ginkgo

.PHONY: install-linter-tool
install-linter-tool: ## Install linter in $(go env GOPATH)/bin
	@echo "Installing golangci Linter"
	@curl -sSfL https://raw.githubusercontent.com/golangci/golangci-lint/$(GOLANGCI_LINT_VERSION)/install.sh | sh -s -- -b $$(go env GOPATH)/bin $(GOLANGCI_LINT_VERSION)

.PHONY: install-fabric-bins
install-fabric-bins: ## Install fabric binaries in $(FABRIC_BINARY_BASE)
	./ci/scripts/download_fabric.sh $(FABRIC_BINARY_BASE) $(FABRIC_VERSION)
	@test -x $(FABRIC_BINARY_BASE)/builders/ccaas/bin/build || { \
	  echo "==> $(FABRIC_BINARY_BASE)/builders/ccaas is missing."; \
	  echo "    Fabric $(FABRIC_VERSION) ships it; remove the directory and re-run."; \
	  exit 1; \
	}

.PHONY: install-chaguar-tools
install-chaguar-tools: ## Install the Chaguar tools in $(CHAGUAR_BINS)
	@env GOBIN=$(CHAGUAR_BINS) go install $(addprefix github.com/Chaguar/chaguar/tools/,$(addsuffix @$(CHAGUAR_TOOLS_VERSION),fxconfig configtxgen cryptogen))

.PHONY: install-softhsm
install-softhsm: ## Install softhsm
	./ci/scripts/install_softhsm.sh

.PHONY: install-fsccli
install-fsccli: ## Install fsccli
	cd integration; go install ./nwo/cmd/fsccli

#########################
# Code generation
#########################

.PHONY: generate-protos
# --config replaces buf.yaml, whose module holds only the protos buf breaking checks, with a
# module of every .proto in the repository.
generate-protos: ## Delete all generated protobuf files and regenerate them with buf (buf.gen.yaml)
	@./scripts/find-protos.sh > /dev/null
	@./scripts/find-protos.sh --delete
	buf generate --config '{"version":"v2"}'

# The latest final release tag, not a release candidate. A proto file that is new since then
# has nothing to compare against.
BUF_AGAINST ?= $(shell git describe --tags --abbrev=0 --match 'v*' --exclude 'v*-*')

.PHONY: buf-breaking
buf-breaking: ## Check that the FSC protos (buf.yaml) only add to what $(BUF_AGAINST) has
	buf breaking --against '.git#tag=$(or $(BUF_AGAINST),$(error no v* tag reachable; git fetch --tags or set BUF_AGAINST))' --against-config buf.yaml

.PHONY: generate-mocks
generate-mocks: ## Delete all counterfeiter mock folders and regenerate them with go generate in every module
	@./scripts/find-mocks.sh > /dev/null
	@./scripts/find-mocks.sh --delete
	@./scripts/gomate.sh generate

#########################
# Container images
#########################

.PHONY: pull-images-fabric fabric-baseos fabric-ccenv
pull-images-fabric: fabric-baseos fabric-ccenv ## Pull fabric images

.PHONY: pull-images-chaguar chaguar-committer-test-node chaguar-orderer-test-node
# The orderer image serves only chaguar-faultrecovery-arma, so CI pulls it for that target alone.
pull-images-chaguar: chaguar-committer-test-node ## Pull Chaguar images; chaguar-orderer-test-node pulls the Arma orderer

.PHONY: pull-images-monitoring explorer-db explorer prometheus grafana jaeger
pull-images-monitoring: explorer-db explorer prometheus grafana jaeger ## Pull images for monitoring

.PHONY: pull-images-database postgres
pull-images-database: postgres ## Pull images for system testing

.PHONY: pull-images-evm besu
pull-images-evm: besu ## Pull images for the EVM IOU example

fabric-baseos:
	docker pull ghcr.io/hyperledger/fabric-baseos:$(FABRIC_TWO_DIGIT_VERSION)
	docker tag ghcr.io/hyperledger/fabric-baseos:$(FABRIC_TWO_DIGIT_VERSION) hyperledger/fabric-baseos:latest

fabric-ccenv:
	docker pull ghcr.io/hyperledger/fabric-ccenv:$(FABRIC_TWO_DIGIT_VERSION)
	docker tag ghcr.io/hyperledger/fabric-ccenv:$(FABRIC_TWO_DIGIT_VERSION) hyperledger/fabric-ccenv:latest

chaguar-committer-test-node:
	docker pull ghcr.io/chaguar/committer-test-node:$(CHAGUAR_COMMITTER_VERSION)

chaguar-orderer-test-node:
	docker pull ghcr.io/chaguar/orderer-test-node:$(CHAGUAR_ORDERER_VERSION)

explorer-db:
	docker pull ghcr.io/hyperledger-labs/explorer-db:$(EXPLORER_VERSION)

explorer:
	docker pull ghcr.io/hyperledger-labs/explorer:$(EXPLORER_VERSION)

prometheus:
	docker pull ghcr.io/prometheus/prometheus:$(PROMETHEUS_VERSION)

grafana:
	docker pull docker.io/grafana/grafana:$(GRAFANA_VERSION)

jaeger:
	docker pull cr.jaegertracing.io/jaegertracing/jaeger:$(JAEGER_VERSION)

postgres:
	docker pull docker.io/library/postgres:$(POSTGRES_VERSION)

besu:
	docker pull docker.io/hyperledger/besu:$(BESU_VERSION)

.PHONY: chaincode-images
chaincode-images: ## Build container images for the in-tree CCaaS chaincodes
	@grep -vE '^\s*(#|$$)' scripts/chaincode/images.txt | \
	  while read -r image module pkg; do \
	    scripts/chaincode/build-image.sh "$$image" "$$module" "$$pkg" || exit 1; \
	  done

.PHONY: clean-fabric-peer-images
clean-fabric-peer-images: ## Clean up generated fabric peer images
	docker images -a | grep "_peer_" | awk '{print $$3}' | xargs docker rmi

#########################
# Unit tests
#########################

# we use a multi-module repo structure here and therefore need to carefully collect packages for unit tests
GO_PACKAGES = $$(go list ./...)
# Unit-testable packages of the integration module: the nwo harness plus the shared
# helpers the suites import, and ./chaguar, which checks the Chaguar suites' topologies
# without running them. The suites themselves are integration tests, not unit tests.
INTEGRATION_UNIT_PACKAGES = ./nwo/... ./fabric/common/... ./chaguar
# Unit-testable packages of the examples module: every package below a demo's
# directory. The module root and each demo's own directory, which holds its
# integration suite, are left out, so a new demo's subpackages need no entry.
EXAMPLES_UNIT_PACKAGES = $$(go -C examples list ./... | grep -Ev '/examples(/[^/]+)?$$')
# Extension modules: optional drivers with their own go.mod, invisible to the root
# `go list ./...`. Without stepping into them explicitly, the libp2p
# host-conformance tests (shared with the websocket host) never run.
EXTENSION_MODULES = platform/view/services/comm/host/libp2p
GO_PACKAGES_SDK = $$(go list ./... | grep -E '/platform/(view|fabric|chaguar)/sdk$$')
GO_TEST_PARAMS ?= -race -cover
# go test starts packages in argument order. Listing the slowest first keeps one of them
# from running alone at the end while the other slots idle. go test skips a package's
# second match.
SLOW_TEST_PKGS = ./scripts/release ./internal/fabric/storage/sqlstore/sqlite ./internal/view/comm/host/websocket/ws ./internal/view/comm/host/websocket
TEST_PKGS ?= $(SLOW_TEST_PKGS) $(GO_PACKAGES)
# The packages of TEST_PKGS with a test file that mentions Postgres. --run '(Postgres)'
# selects tests by top-level name, and test names live in _test.go files, so this set
# covers every package where the filter matches; unit-tests-postgres compiles only these.
POSTGRES_TEST_PKGS = $$(go list -f '{{.ImportPath}} {{.Dir}}' $(TEST_PKGS) | while read -r p d; do grep -qs Postgres "$$d"/*_test.go && echo "$$p"; done)

# Instrument every package under the root module so that coverage is credited
# even when a package is exercised only by tests living in another package
# (e.g. the helpers in .../sqlstore/sqlstoretest used by the sqlite/postgres tests).
# Kept separate from GO_TEST_PARAMS because CI overrides GO_TEST_PARAMS wholesale.
GO_COVERPKG ?= -coverpkg=./...

# Run the tests of each package in random order, so that a test relying on state an
# earlier test left behind fails. go test prints the seed it used (-test.shuffle N);
# GO_TEST_SHUFFLE=-shuffle=N replays that order and GO_TEST_SHUFFLE= turns it off. Kept
# separate from GO_TEST_PARAMS for the same reason as GO_COVERPKG.
GO_TEST_SHUFFLE ?= -shuffle=on

# COVERAGE=1 leaves a filtered profile in COVERAGE_PROFILE, which has to be
# absolute: `go test -C` resolves it inside the module it tested. -count=1
# because a cached result replays its summary line but writes no profile data.
COVERAGE_PROFILE ?= $(CURDIR)/coverage.profile
ifdef COVERAGE
COVER_FLAGS = -count=1 -coverprofile=$(COVERAGE_PROFILE)
FILTER_COVERAGE = ./scripts/filter-coverage.sh $(COVERAGE_PROFILE) $(COVERAGE_PROFILE)
else
FILTER_COVERAGE = true
endif

UNIT_TEST_ENV = FABRIC_LOGGING_SPEC=error FAB_BINS=$(FAB_BINS)

.PHONY: unit-tests
unit-tests: ## Run unit tests in every module
	@$(MAKE) -k unit-tests-root unit-tests-integration unit-tests-extensions unit-tests-examples

.PHONY: unit-tests-root
unit-tests-root: ## Run unit tests of the root module
	@env $(UNIT_TEST_ENV) go test $(GO_TEST_PARAMS) $(GO_TEST_SHUFFLE) $(GO_COVERPKG) $(COVER_FLAGS) --skip '(Postgres)' $(TEST_PKGS)
	@$(FILTER_COVERAGE)

.PHONY: unit-tests-integration
unit-tests-integration: ## Run unit tests of the integration module (nwo harness, shared helpers, Chaguar topologies)
	@env $(UNIT_TEST_ENV) go test -C integration $(GO_TEST_PARAMS) $(GO_TEST_SHUFFLE) $(COVER_FLAGS) $(INTEGRATION_UNIT_PACKAGES)
	@$(FILTER_COVERAGE)

.PHONY: unit-tests-examples
unit-tests-examples: ## Run unit tests of the examples module (FSC demos with their own go.mod)
	@env $(UNIT_TEST_ENV) go test -C examples $(GO_TEST_PARAMS) $(GO_TEST_SHUFFLE) $(COVER_FLAGS) $(EXAMPLES_UNIT_PACKAGES)
	@$(FILTER_COVERAGE)

.PHONY: unit-tests-extensions
unit-tests-extensions: ## Run unit tests of the extension modules (optional drivers with their own go.mod)
	@rc=0; raw=$$(mktemp -d); \
	for m in $(EXTENSION_MODULES); do \
		env $(UNIT_TEST_ENV) go test -C $$m $(GO_TEST_PARAMS) $(GO_TEST_SHUFFLE) $(GO_COVERPKG) \
			$(if $(COVERAGE),-count=1 -coverprofile=$$raw/$$(echo $$m | tr / _)) ./... || rc=1; \
	done; \
	if [ -n "$(COVERAGE)" ] && [ $$rc -eq 0 ]; then \
		cat $$raw/* > $(COVERAGE_PROFILE) && $(FILTER_COVERAGE); \
	fi; \
	rm -rf $$raw; exit $$rc

.PHONY: unit-tests-postgres
unit-tests-postgres: ## Run unit tests for postgres (requires the images from pull-images-database)
	@env $(UNIT_TEST_ENV) go test $(GO_TEST_PARAMS) $(GO_TEST_SHUFFLE) $(GO_COVERPKG) $(COVER_FLAGS) --run '(Postgres)' $(POSTGRES_TEST_PKGS)
	@$(FILTER_COVERAGE)

.PHONY: unit-tests-sdk
unit-tests-sdk: ## Run sdk wiring tests
	@env $(UNIT_TEST_ENV) go test $(GO_TEST_PARAMS) $(GO_TEST_SHUFFLE) --run "(TestWiring)" $(GO_PACKAGES_SDK)

.PHONY: coverage-local
coverage-local: ## Run unit tests and show filtered coverage
	@$(MAKE) unit-tests-root COVERAGE=1 COVERAGE_PROFILE=$(CURDIR)/coverage.out
	@go tool cover -func=coverage.out | tail -n 1

#########################
# Integration tests
#########################

# GINKGO_TEST_OPTS (from the environment or the make command line) passes
# extra ginkgo flags to every integration target, such as --focus. They come
# after the recipe's defaults, so they win: --timeout=0 turns the suite timeout
# off for debugging.

INTEGRATION_TARGETS =

## fsc section
INTEGRATION_TARGETS += fsc-pingpong
INTEGRATION_TARGETS += fsc-stoprestart

## fabric section
INTEGRATION_TARGETS += fabric-configupdate
INTEGRATION_TARGETS += fabric-endorsers
INTEGRATION_TARGETS += fabric-events
INTEGRATION_TARGETS += fabric-faultrecovery
# fabric/faultrecovery runs its long Postgres outage specs, which set a shortened
# commit retry budget before their network starts, in a second target, so CI
# runs them in parallel with the rest of the suite.
INTEGRATION_TARGETS += fabric-faultrecovery-postgres-outage
# Its specs on replicated nodes need a topology of their own, so they also run in a
# target of their own.
INTEGRATION_TARGETS += fabric-faultrecovery-replication
# Its specs cut links silently through fault proxies in a network of their own.
INTEGRATION_TARGETS += fabric-faultrecovery-partition
# Its specs on SmartBFT orderers need a topology of their own.
INTEGRATION_TARGETS += fabric-faultrecovery-bft
# Its crash and catch-up specs, labelled crash, run on the main network in a target of
# their own, so neither target outlasts CI's per-job limit.
INTEGRATION_TARGETS += fabric-faultrecovery-crash
# Its spec that rotates a node's identity changes the network for good, so it runs in a
# network and a target of its own.
INTEGRATION_TARGETS += fabric-faultrecovery-rotation
INTEGRATION_TARGETS += fabric-iou
# fabric/iou runs both comm types. They are split into two targets so CI runs
# them as parallel matrix entries rather than serially in one job.
INTEGRATION_TARGETS += fabric-iou-libp2p
# Needs softhsm (make install-softhsm) and the pkcs11 build tag, see INTEGRATION_GOFLAGS.
INTEGRATION_TARGETS += fabric-iouhsm
INTEGRATION_TARGETS += fabric-runtimeconfig
INTEGRATION_TARGETS += fabric-twonets
# A Fabric and a Chaguar network on the same nodes; needs the Chaguar binaries too.
INTEGRATION_TARGETS += fabric-mixednets

## chaguar section
INTEGRATION_TARGETS += chaguar-iou
INTEGRATION_TARGETS += chaguar-simple
INTEGRATION_TARGETS += chaguar-deployment
INTEGRATION_TARGETS += chaguar-multiendorsement
INTEGRATION_TARGETS += chaguar-configupdate
INTEGRATION_TARGETS += chaguar-endorsers
INTEGRATION_TARGETS += chaguar-faultrecovery
# Its specs on replicated nodes run in a target of their own, as on Fabric.
INTEGRATION_TARGETS += chaguar-faultrecovery-replication
INTEGRATION_TARGETS += chaguar-faultrecovery-partition
# Its crash and catch-up specs run in a target of their own, as on Fabric.
INTEGRATION_TARGETS += chaguar-faultrecovery-crash
# Its specs on a network where Org2 runs two committers run in a target of their own.
INTEGRATION_TARGETS += chaguar-faultrecovery-committer-failover
# Its identity rotation spec runs in a target of its own, as on Fabric.
INTEGRATION_TARGETS += chaguar-faultrecovery-rotation
# Its specs on a network ordered by Arma run in a target of their own.
INTEGRATION_TARGETS += chaguar-faultrecovery-arma

## examples section: the demos of the examples module, see examples/README.md
INTEGRATION_TARGETS += examples-auction
INTEGRATION_TARGETS += examples-tickets
INTEGRATION_TARGETS += examples-tlog
INTEGRATION_TARGETS += examples-evmiou
INTEGRATION_TARGETS += examples-trading
INTEGRATION_TARGETS += examples-chat
INTEGRATION_TARGETS += examples-assettransfer
INTEGRATION_TARGETS += examples-assettransfer-chaguar
INTEGRATION_TARGETS += examples-signedpingpong

# Integration targets that CI runs on a schedule, not on every pull request (see
# .github/workflows/mixedversion.yml): `make list-integration-tests`, which feeds
# the pull request matrix, leaves them out.
NIGHTLY_INTEGRATION_TARGETS = fabric-mixedversion chaguar-mixedversion

# The latest release tag other than one at HEAD itself, the default previous release of
# the mixed-version suites.
LATEST_RELEASE_TAG = $(shell git tag --list 'v[0-9]*.[0-9]*.[0-9]*' --sort=-v:refname --no-contains HEAD 2>/dev/null | grep -E '^v[0-9]+\.[0-9]+\.[0-9]+$$' | head -n1)

# fabric-mixedversion runs nodes of FSC_PREVIOUS_RELEASE and of FSC_OLDER_RELEASE, and
# chaguar-mixedversion nodes of FSC_PREVIOUS_RELEASE: a module version, or the absolute path
# of a checkout. FSC_PREVIOUS_RELEASE defaults to LATEST_RELEASE_TAG; FSC_OLDER_RELEASE to
# v0.27.0, the last release without version negotiation, which the current tree refuses.
# See docs/dev/integration-tests/authoring.md.
integration-tests-fabric-mixedversion: export FSC_OLDER_RELEASE ?= v0.27.0
integration-tests-fabric-mixedversion: export FSC_PREVIOUS_RELEASE ?= $(LATEST_RELEASE_TAG)
integration-tests-chaguar-mixedversion: export FSC_PREVIOUS_RELEASE ?= $(LATEST_RELEASE_TAG)

# Targets are normally named <platform>-<suite> and map onto
# ./integration/<platform>/<suite>. Targets that run one suite under a
# different name need an explicit directory.
INTEGRATION_DIR_fabric-iou-libp2p = fabric/iou
INTEGRATION_DIR_fabric-faultrecovery-postgres-outage = fabric/faultrecovery
INTEGRATION_DIR_fabric-faultrecovery-replication = fabric/faultrecovery
INTEGRATION_DIR_fabric-faultrecovery-partition = fabric/faultrecovery
INTEGRATION_DIR_fabric-faultrecovery-bft = fabric/faultrecovery
INTEGRATION_DIR_fabric-faultrecovery-crash = fabric/faultrecovery
INTEGRATION_DIR_fabric-faultrecovery-rotation = fabric/faultrecovery
INTEGRATION_DIR_chaguar-faultrecovery-replication = chaguar/faultrecovery
INTEGRATION_DIR_chaguar-faultrecovery-partition = chaguar/faultrecovery
INTEGRATION_DIR_chaguar-faultrecovery-crash = chaguar/faultrecovery
INTEGRATION_DIR_chaguar-faultrecovery-committer-failover = chaguar/faultrecovery
INTEGRATION_DIR_chaguar-faultrecovery-arma = chaguar/faultrecovery
INTEGRATION_DIR_chaguar-faultrecovery-rotation = chaguar/faultrecovery
# Relative to ./integration, where the rule changes directory first.
INTEGRATION_DIR_examples-auction = ../examples/auction
EXAMPLE_NETWORK_examples-auction = chaguar
INTEGRATION_DIR_examples-tickets = ../examples/tickets
EXAMPLE_NETWORK_examples-tickets = chaguar
INTEGRATION_DIR_examples-tlog = ../examples/tlog
EXAMPLE_NETWORK_examples-tlog = chaguar
INTEGRATION_DIR_examples-evmiou = ../examples/evmiou
EXAMPLE_NETWORK_examples-evmiou = evm
INTEGRATION_DIR_examples-trading = ../examples/trading
EXAMPLE_NETWORK_examples-trading = chaguar
INTEGRATION_DIR_examples-chat = ../examples/chat
INTEGRATION_DIR_examples-assettransfer = ../examples/assettransfer
EXAMPLE_NETWORK_examples-assettransfer = fabric
INTEGRATION_DIR_examples-assettransfer-chaguar = ../examples/assettransfer
EXAMPLE_NETWORK_examples-assettransfer-chaguar = chaguar
INTEGRATION_DIR_examples-signedpingpong = ../examples/signedpingpong

# Per-target ginkgo flags. A suite split into several targets selects each
# target's specs by label. The suite's default target uses a negative filter
# so a spec added later without the other targets' labels still runs there,
# rather than silently running in neither job.
INTEGRATION_FLAGS_fabric-iou        = --label-filter='!libp2p'
INTEGRATION_FLAGS_fabric-iou-libp2p = --label-filter=libp2p
INTEGRATION_FLAGS_fabric-faultrecovery                 = --label-filter='!postgres-outage && !replication && !partition && !bft && !crash && !rotation'
INTEGRATION_FLAGS_fabric-faultrecovery-postgres-outage = --label-filter=postgres-outage
INTEGRATION_FLAGS_fabric-faultrecovery-replication     = --label-filter=replication
INTEGRATION_FLAGS_fabric-faultrecovery-partition       = --label-filter=partition
INTEGRATION_FLAGS_fabric-faultrecovery-bft             = --label-filter=bft
INTEGRATION_FLAGS_fabric-faultrecovery-crash           = --label-filter=crash
INTEGRATION_FLAGS_fabric-faultrecovery-rotation        = --label-filter=rotation
INTEGRATION_FLAGS_chaguar-faultrecovery                    = --label-filter='!replication && !partition && !crash && !committer-failover && !rotation && !arma'
INTEGRATION_FLAGS_chaguar-faultrecovery-replication        = --label-filter=replication
INTEGRATION_FLAGS_chaguar-faultrecovery-partition          = --label-filter=partition
INTEGRATION_FLAGS_chaguar-faultrecovery-crash              = --label-filter=crash
INTEGRATION_FLAGS_chaguar-faultrecovery-committer-failover = --label-filter=committer-failover
INTEGRATION_FLAGS_chaguar-faultrecovery-arma               = --label-filter=arma
INTEGRATION_FLAGS_chaguar-faultrecovery-rotation           = --label-filter=rotation
# The keep-running spec only runs from `make run-examples-tickets`.
INTEGRATION_FLAGS_examples-tickets = --label-filter='!keep-running'
# The asset transfer example runs on Fabric and on Chaguar, which CI sets up
# differently, so its suite runs as two targets split by label.
INTEGRATION_FLAGS_examples-assettransfer         = --label-filter='!chaguar'
INTEGRATION_FLAGS_examples-assettransfer-chaguar = --label-filter=chaguar

# Per-target GOFLAGS for the test binary. Every file of fabric/iouhsm is built
# with the pkcs11 tag; without it the suite compiles to no specs and passes.
INTEGRATION_GOFLAGS_fabric-iouhsm = -tags=pkcs11

# Per-target suite timeout; the default is 20m. The timer includes compiling
# the test binary, and the mixed-version suites also build the previous release.
INTEGRATION_TIMEOUT_fabric-mixedversion = 40m
INTEGRATION_TIMEOUT_chaguar-mixedversion = 40m

integration_default_dir = $(firstword $(subst -, ,$(1)))/$(subst $(firstword $(subst -, ,$(1)))-,,$(1))
integration_dir = $(or $(INTEGRATION_DIR_$(1)),$(call integration_default_dir,$(1)))

.PHONY: list-integration-tests
list-integration-tests: ## List all integration tests
	@$(foreach t,$(INTEGRATION_TARGETS),echo "$(t)";)

.PHONY: integration-tests
integration-tests: $(addprefix integration-tests-,$(INTEGRATION_TARGETS)) ## Run all integration tests

$(addprefix integration-tests-,$(INTEGRATION_TARGETS) $(NIGHTLY_INTEGRATION_TARGETS)) : integration-tests-%:
	export FAB_BINS=$(FAB_BINS); \
		cd ./integration/$(call integration_dir,$*); \
		$(if $(INTEGRATION_GOFLAGS_$*),GOFLAGS="$(INTEGRATION_GOFLAGS_$*)" )ginkgo --timeout=$(or $(INTEGRATION_TIMEOUT_$*),20m) --poll-progress-after=5m --poll-progress-interval=1m $(GINKGO_TEST_OPTS) $(INTEGRATION_FLAGS_$*) .

# examples-<name> is short for integration-tests-examples-<name>, the name the
# demos' READMEs use. CI and `make list-integration-tests` keep the long name.
EXAMPLES = $(patsubst examples-%,%,$(filter examples-%,$(INTEGRATION_TARGETS)))
.PHONY: $(addprefix examples-,$(EXAMPLES))
$(addprefix examples-,$(EXAMPLES)): examples-%: integration-tests-examples-%

# EXAMPLE_NETWORK_<target> names the network an example's suite runs on, so CI
# knows what to install for it: fabric for Fabric, chaguar for Chaguar, evm
# for a Besu dev node, and nothing for a demo without a ledger.
# `make print-example-network-<target>` prints it.
.PHONY: print-example-network-%
print-example-network-%:
	@echo $(EXAMPLE_NETWORK_$*)

.PHONY: run-examples-tickets
run-examples-tickets: ## Start the ticket demo network and keep it running for a browser (Ctrl-C stops it)
	export FAB_BINS=$(FAB_BINS); \
		cd ./examples/tickets; \
		TICKETS_KEEP_RUNNING=1 ginkgo -v --label-filter=keep-running --timeout=24h .

#########################
# Release
#########################

.PHONY: tag-release
tag-release: ## Create git tags for all modules at HEAD. Usage: make tag-release VERSION=v0.13.0 [DRY=1] [PUSH=<remote>]
ifndef VERSION
	$(error VERSION is required. Usage: make tag-release VERSION=v0.13.0)
endif
	./scripts/tag-release.sh $(if $(DRY),--dry) $(if $(PUSH),--push=$(PUSH)) $(VERSION)

# The release steps of docs/dev/releasing.md. Each asks before it changes anything outside
# the checkout. VERSION, DRY_RUN, RELEASE_REPO, REMOTE and YES reach the script from the make
# command line or the environment; scripts/release.sh describes them.
.PHONY: release-prepare release-pr release-publish
release-prepare: ## Generate the release files of the next minor, or of VERSION, on release/vX.Y.Z, staged
	@./scripts/release.sh prepare
release-pr: ## Commit the release files, push the branch and open the release PR
	@./scripts/release.sh pr
release-publish: ## Tag the merged release commit, push the tags and create the GitHub release
	@./scripts/release.sh publish

#########################
# Housekeeping
#########################

.PHONY: tidy
tidy: ## Run go mod tidy everywhere
	@./scripts/gomate.sh tidy

.PHONY: clean
clean: $(addprefix clean-,$(INTEGRATION_TARGETS) $(NIGHTLY_INTEGRATION_TARGETS)) ## Clean generated testdata
	rm -rf ./integration/nwo/cmd/fsccli/out
	rm -rf ./out

$(addprefix clean-,$(INTEGRATION_TARGETS) $(NIGHTLY_INTEGRATION_TARGETS)) : clean-%:
	rm -rf ./integration/$(call integration_dir,$*)/out
