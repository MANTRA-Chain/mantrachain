#!/usr/bin/make -f

# the subcommands are located in the specific makefiles
include scripts/makefiles/lint.mk
include scripts/makefiles/proto.mk

.DEFAULT_GOAL := help
help:
	@echo "Available top-level commands:"
	@echo ""
	@echo "Usage:"
	@echo "    make [command]"
	@echo ""
	@echo "  make build                 Build mantrachaind binary"
	@echo "  make lint                  Show available lint commands"
	@echo "  make test                  Show available test commands"
	@echo "  make proto                 Show available proto commands"
	@echo ""
	@echo "Run 'make [subcommand]' to see the available commands for each subcommand."

LEDGER_ENABLED ?= true
BINDIR ?= $(GOPATH)/bin
BUILDDIR ?= $(CURDIR)/build
DOCKER := $(shell which docker)

BRANCH := $(shell git rev-parse --abbrev-ref HEAD 2> /dev/null)
BRANCH_PRETTY := $(subst /,-,$(BRANCH))
export CMT_VERSION := $(shell go list -m github.com/cometbft/cometbft 2> /dev/null | sed 's:.* ::')
COMMIT := $(shell git log -1 --format='%h' 2> /dev/null)
# don't override user values
ifeq (,$(VERSION))
  VERSION := $(shell git describe --exact-match --tags 2>/dev/null)
  # if VERSION is empty, then populate it with branch's name and raw commit hash
  ifeq (,$(VERSION))
    VERSION := $(BRANCH_PRETTY)-$(COMMIT)
  endif
endif

# Go version to be used in docker images
GO_VERSION := $(shell cat go.mod | grep -E 'go [0-9].[0-9]+' | cut -d ' ' -f 2)
# currently installed Go version
GO_MODULE := $(shell cat go.mod | grep "module " | cut -d ' ' -f 2)

###############################################################################
###                            Build Flags/Tags                             ###
###############################################################################

build_tags = netgo
LEDGER_ZEMU ?= false
ifeq ($(LEDGER_ENABLED),true)
  ifeq ($(OS),Windows_NT)
    GCCEXE = $(shell where gcc.exe 2> NUL)
    ifeq ($(GCCEXE),)
      $(error gcc.exe not installed for ledger support, please install or set LEDGER_ENABLED=false)
    else
      ifeq ($(LEDGER_ZEMU),true)
        build_tags += ledger ledger_zemu pebbledb
      else
        build_tags += ledger pebbledb
      endif
    endif
  else
    UNAME_S = $(shell uname -s)
    ifeq ($(UNAME_S),OpenBSD)
      $(warning OpenBSD detected, disabling ledger support (https://github.com/cosmos/cosmos-sdk/issues/1988))
    else
      GCC = $(shell command -v gcc 2> /dev/null)
      ifeq ($(GCC),)
        $(error gcc not installed for ledger support, please install or set LEDGER_ENABLED=false)
      else
        ifeq ($(LEDGER_ZEMU),true)
          build_tags += ledger ledger_zemu pebbledb
        else
          build_tags += ledger pebbledb
        endif
      endif
    endif
  endif
endif

ifeq (cleveldb,$(findstring cleveldb,$(MANTRACHAIN_BUILD_OPTIONS)))
  build_tags += gcc
else ifeq (rocksdb,$(findstring rocksdb,$(MANTRACHAIN_BUILD_OPTIONS)))
  build_tags += gcc
endif
build_tags += $(BUILD_TAGS)
build_tags := $(strip $(build_tags))

whitespace :=
whitespace := $(whitespace) $(whitespace)
comma := ,
build_tags_comma_sep := $(subst $(whitespace),$(comma),$(build_tags))

# process linker flags

ldflags = -X github.com/cosmos/cosmos-sdk/version.Name=mantrachain \
	-X github.com/cosmos/cosmos-sdk/version.AppName=mantrachaind \
	-X github.com/cosmos/cosmos-sdk/version.Version=$(VERSION) \
	-X github.com/cosmos/cosmos-sdk/version.Commit=$(COMMIT) \
	-X github.com/cosmos/cosmos-sdk/version.BuildTags=$(build_tags_comma_sep) \
	-X github.com/cometbft/cometbft/version.TMCoreSemVer=$(CMT_VERSION)

ifeq (cleveldb,$(findstring cleveldb,$(MANTRACHAIN_BUILD_OPTIONS)))
  ldflags += -X github.com/cosmos/cosmos-sdk/types.DBBackend=cleveldb
else ifeq (rocksdb,$(findstring rocksdb,$(MANTRACHAIN_BUILD_OPTIONS)))
  ldflags += -X github.com/cosmos/cosmos-sdk/types.DBBackend=rocksdb
endif
ifeq (,$(findstring nostrip,$(MANTRACHAIN_BUILD_OPTIONS)))
  ldflags += -w -s
endif
# Inherited flags go first: the last -extldflags wins, and heighliner's builder
# exports -extldflags "-static", which would drop PIE.
ldflags += $(LDFLAGS)
ifeq ($(LINK_STATICALLY),true)
	# -static rules out PIE; a static PIE needs -static-pie, hence musl.
	ldflags += -linkmode=external -extldflags "-Wl,-z,muldefs -static-pie -lm"
endif
ldflags := $(strip $(ldflags))

# PIE gives ASLR something to randomise; keep it on every build.
BUILD_FLAGS := -tags "$(build_tags)" -ldflags '$(ldflags)' -buildmode=pie
# check for nostrip option
ifeq (,$(findstring nostrip,$(MANTRACHAIN_BUILD_OPTIONS)))
  BUILD_FLAGS += -trimpath
endif

# Losing -buildmode=pie is silent, so refuse to hand over a non-PIE binary.
# ELF e_type is the little-endian uint16 at offset 16; ET_DYN is 3. od keeps
# this free of binutils, which heighliner's builder and validator hosts may lack.
define check_pie
	@if [ "$$(uname -s)" = Linux ]; then \
		t=$$(od -An -tu2 -j16 -N2 $(1) | tr -d ' '); \
		[ "$$t" = 3 ] || { echo "ERROR: $(1) is not position-independent (e_type=$$t)" >&2; exit 1; }; \
	fi
endef

###############################################################################
###                                  Build                                  ###
###############################################################################

BUILD_TARGETS := build install

build: BUILD_ARGS=-o $(BUILDDIR)/
build-arm:
	GOOS=darwin GOARCH=arm64 $(MAKE) build
build-linux:
	GOOS=linux GOARCH=$(if $(findstring aarch64,$(shell uname -m)) || $(findstring arm64,$(shell uname -m)),arm64,amd64) $(MAKE) build
build-image: modcache
	DOCKER_BUILDKIT=1 docker build -f Dockerfile -t mantra-chain/mantrachain .

# Stage the private modules go.mod pins (the MANTRA-Chain *-internal and priv-*
# repos) for builds that run without git credentials (the goreleaser container,
# the docker build). Module cache paths escape capitals as !lower.
PRIV_MODCACHE := .modcache/github.com/!m!a!n!t!r!a-!chain
PRIV_MODULES := $(shell grep -oE 'MANTRA-Chain/([a-z0-9-]+-internal|priv-[a-z0-9-]+)' go.mod | cut -d/ -f2 | sort -u)
modcache:
	GOPRIVATE='github.com/MANTRA-Chain/*-internal,github.com/MANTRA-Chain/priv-*' go mod download
	rm -rf .modcache && mkdir -p '$(PRIV_MODCACHE)'
	cp -r $(foreach m,$(PRIV_MODULES),'$(shell go env GOMODCACHE)/cache/download/github.com/!m!a!n!t!r!a-!chain/$(m)') '$(PRIV_MODCACHE)/'

build: BIN=$(BUILDDIR)/mantrachaind
install: BIN=$(or $(shell go env GOBIN),$(shell go env GOPATH)/bin)/mantrachaind
$(BUILD_TARGETS): go.sum $(BUILDDIR)/
	go $@ -mod=readonly $(BUILD_FLAGS) $(BUILD_ARGS) $(GO_MODULE)/cmd/mantrachaind
	$(call check_pie,$(BIN))
$(BUILDDIR)/:
	mkdir -p $(BUILDDIR)/

###############################################################################
###                           Tests                            		        ###
###############################################################################

PACKAGES_UNIT=$(shell go list ./... | grep -v -e '/tests/e2e' | grep -v '/simulation')
PACKAGES_E2E=$(shell cd tests/e2e && go list ./... | grep '/e2e')
TEST_PACKAGES=./...
TEST_TARGETS := test-unit test-e2e test-cover

DIR=$(CURDIR)
test-unit: ARGS=-timeout=5m -tags='norace'
test-unit: TEST_PACKAGES=$(PACKAGES_UNIT)
test-e2e: ARGS=-timeout=35m -v
test-e2e: TEST_PACKAGES=$(PACKAGES_E2E)
test-e2e: build-image
test-cover: ARGS=-timeout=30m -coverprofile=coverage.txt -covermode=atomic -tags='norace'
test-cover: TEST_PACKAGES=$(PACKAGES_UNIT)
$(TEST_TARGETS): run-tests

run-tests:
ifneq (,$(shell which tparse 2>/dev/null))
	@echo "--> Running tests"
	@cd $(DIR) && go test -mod=readonly -json $(ARGS) $(TEST_PACKAGES) | tparse
else
	@echo "--> Running tests"
	cd $(DIR) && go test -mod=readonly $(ARGS) $(TEST_PACKAGES)
endif

###############################################################################
###                                Release                                  ###
###############################################################################
ifeq ($(strip $(GORELEASER_CROSS_DISABLE)),true)
GORELEASER_IMAGE := goreleaser/goreleaser:v2.15.3
else
# its MacOSX26 SDK has the libunwind symbols the darwin wasmvm links against
GORELEASER_IMAGE := ghcr.io/goreleaser/goreleaser-cross:v1.26.10
endif
# the images set GOTOOLCHAIN=local; auto lets go fetch the go.mod version when the image's is older
GORELEASER_PLATFORM ?= linux/amd64
COSMWASM_VERSION := $(shell go list -m github.com/CosmWasm/wasmvm/v3 | sed 's/.* //')
REPO_OWNER ?= MANTRA-Chain
REPO_NAME ?= mantrachain

# Check if GITHUB_TOKEN is defined
ifndef GITHUB_TOKEN
MISSING_TOKEN := GITHUB_TOKEN
endif

# The goreleaser container has no credentials for the private modules, so it
# reads them from the `make modcache` staging directory.
GORELEASER_GOPROXY := file:///go/src/mantrachaind/.modcache,https://proxy.golang.org,direct

ifeq ($(strip $(MISSING_TOKEN)),)
release: modcache
	docker run \
		--rm \
		-e GOTOOLCHAIN=auto \
		-e GITHUB_TOKEN=$(GITHUB_TOKEN) \
		-e COSMWASM_VERSION=$(COSMWASM_VERSION) \
		-e GOPROXY=$(GORELEASER_GOPROXY) \
		-e GPG_PASSWORD=$(GPG_PASSWORD) \
		-e GPG_FINGERPRINT=$(GPG_FINGERPRINT) \
		-e CMT_VERSION=$(CMT_VERSION) \
		-e REPO_OWNER=$(REPO_OWNER) \
		-e REPO_NAME=$(REPO_NAME) \
		-v `pwd`:/go/src/mantrachaind \
		-v $(HOME)/.gnupg:/root/.gnupg:rw \
		-w /go/src/mantrachaind \
		--platform=$(GORELEASER_PLATFORM) \
		$(GORELEASER_IMAGE) \
		release $(if $(GORELEASER_SKIP),--skip=$(GORELEASER_SKIP)) $(if $(GORELEASER_CONFIG),--config=$(GORELEASER_CONFIG)) \
		--clean
else
release:
	@echo "Error: $(MISSING_TOKEN) is not defined. Please define it before running 'make release'."
endif

# uses goreleaser to create static binaries for linux and darwin on local machine
# platform is set because not setting it results in broken builds for linux-amd64
goreleaser-build-local: modcache
	docker run \
		--rm \
		-e GOTOOLCHAIN=auto \
		-e COSMWASM_VERSION=$(COSMWASM_VERSION) \
		-e GOPROXY=$(GORELEASER_GOPROXY) \
		-e CMT_VERSION=$(CMT_VERSION) \
		-e REPO_OWNER=$(REPO_OWNER) \
		-e REPO_NAME=$(REPO_NAME) \
		-v `pwd`:/go/src/mantrachaind \
		-w /go/src/mantrachaind \
		--platform=$(GORELEASER_PLATFORM) \
		$(GORELEASER_IMAGE) \
		build $(if $(GORELEASER_IDS),$(shell echo $(GORELEASER_IDS) | tr ',' ' ' | sed 's/[^ ]*/--id=&/g')) \
		--skip=validate $(if $(filter true,$(GORELEASER_SNAPSHOT)),--snapshot) \
		--clean \
		--timeout 90m \
		--verbose

.PHONY: build build-linux lint release modcache build-image goreleaser-build-local

###############################################################################
###                           Mocks                            		    ###
###############################################################################

mocks:
	go generate ./...


###############################################################################
###                           Single Node Test                              ###
###############################################################################

build-and-run-single-node: build
	@echo "Building and running a single node for testing..."
	@mkdir -p .mantrasinglenodetest
	@if [ ! -f .mantrasinglenodetest/config/config.toml ]; then \
		./build/mantrachaind init single-node-test --chain-id test-chain --home .mantrasinglenodetest --default-denom amantra; \
		./build/mantrachaind keys add validator --keyring-backend test --home .mantrasinglenodetest; \
		./build/mantrachaind genesis add-genesis-account $$(./build/mantrachaind keys show validator -a --keyring-backend test --home .mantrasinglenodetest) 100000000000000000000000000amantra --home .mantrasinglenodetest; \
		./build/mantrachaind genesis gentx validator 100000000000000000000amantra --chain-id test-chain --keyring-backend test --home .mantrasinglenodetest; \
		./build/mantrachaind genesis collect-gentxs --home .mantrasinglenodetest; \
		sed -i'' -e 's/"fee_denom": "stake"/"fee_denom": "amantra"/' .mantrasinglenodetest/config/genesis.json; \
	fi
	./build/mantrachaind start --home .mantrasinglenodetest --minimum-gas-prices 0amantra

.PHONY: build-and-run-single-node
