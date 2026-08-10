GO ?= go
NPM ?= npm
BASH ?= bash
BIN ?= argora
CMD ?= ./cmd/argora
PKG ?= ./...
OUT_DIR ?= bin
DIST_DIR ?= dist
PLATFORMS ?= linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo v0.1.0-dev)
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
BUILD_TIME ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
GOOS ?= $(shell go env GOOS)
GOARCH ?= $(shell go env GOARCH)
PLATFORM ?=
DOCKER_IMAGE ?= argora:local
RUNTIME_IMAGE ?= argora:runtime
LDFLAGS ?= -s -w -X 'argora/internal/cli.Version=$(VERSION)' -X 'argora/internal/cli.Commit=$(COMMIT)' -X 'argora/internal/cli.BuildTime=$(BUILD_TIME)'

.PHONY: help fmt test vet lint web-install web-test web-build check build build-one build-cross release-check release-smoke release-version-check release docker-build docker-runtime-build run web tidy clean

help:
	@echo "Targets:"
	@echo "  make fmt                  - gofmt all Go packages"
	@echo "  make test                 - run Go tests"
	@echo "  make vet                  - run go vet"
	@echo "  make lint                 - run Web lint"
	@echo "  make web-install          - install Web dependencies with npm ci"
	@echo "  make web-test             - run Web tests"
	@echo "  make web-build            - build embedded Web assets"
	@echo "  make check                - run Go and Web checks"
	@echo "  make build                - build local binary to ./$(OUT_DIR)"
	@echo "  make build-one            - build one platform (PLATFORM=os/arch or GOOS/GOARCH)"
	@echo "  make build-cross          - cross-compile for PLATFORMS to ./$(DIST_DIR)"
	@echo "  make release-check        - run release checks, metadata check, and deterministic smoke"
	@echo "  make release-smoke        - run deterministic owner-gated release smoke"
	@echo "  make release-version-check - verify release metadata in argora version"
	@echo "  make release              - release-check + clean + web-build + build-cross"
	@echo "  make docker-build         - build Dockerfile image"
	@echo "  make docker-runtime-build - build Dockerfile.runtime image"
	@echo "  make run                  - run Argora CLI (ARGS='...')"
	@echo "  make web                  - run local Web console"
	@echo "  make tidy                 - tidy Go modules"
	@echo "  make clean                - remove build artifacts"
	@echo ""
	@echo "Examples:"
	@echo "  make build-one PLATFORM=linux/amd64 VERSION=v0.1.0"
	@echo "  make build-cross VERSION=v0.1.0"
	@echo "  make run ARGS='version'"

fmt:
	@$(GO) fmt $(PKG)

test:
	@$(GO) test $(PKG)

vet:
	@$(GO) vet $(PKG)

lint:
	@$(NPM) --prefix web run lint

web-install:
	@$(NPM) --prefix web ci

web-test:
	@$(NPM) --prefix web run test

web-build:
	@$(NPM) --prefix web run build

check: test lint web-test web-build

release-check:
	@$(MAKE) check
	@$(MAKE) release-version-check
	@$(MAKE) release-smoke

build:
	@mkdir -p "$(OUT_DIR)"
	@set -e; \
	ext=""; \
	if [ "$(GOOS)" = "windows" ]; then ext=".exe"; fi; \
	out="$(OUT_DIR)/$(BIN)$$ext"; \
	echo "==> local $(GOOS)/$(GOARCH) -> $$out"; \
	CGO_ENABLED=0 GOOS="$(GOOS)" GOARCH="$(GOARCH)" $(GO) build -ldflags "$(LDFLAGS)" -o "$$out" $(CMD)

build-one:
	@set -e; \
	if [ -n "$(PLATFORM)" ]; then \
		os="$${PLATFORM%/*}"; \
		arch="$${PLATFORM#*/}"; \
	else \
		os="$(GOOS)"; \
		arch="$(GOARCH)"; \
	fi; \
	ext=""; \
	if [ "$$os" = "windows" ]; then ext=".exe"; fi; \
	mkdir -p "$(DIST_DIR)"; \
	out="$(DIST_DIR)/$(BIN)-$(VERSION)-$$os-$$arch$$ext"; \
	echo "==> $$os/$$arch -> $$out"; \
	CGO_ENABLED=0 GOOS="$$os" GOARCH="$$arch" $(GO) build -ldflags "$(LDFLAGS)" -o "$$out" $(CMD)

build-cross:
	@mkdir -p "$(DIST_DIR)"
	@set -e; \
	for platform in $(PLATFORMS); do \
		os="$${platform%/*}"; \
		arch="$${platform#*/}"; \
		ext=""; \
		if [ "$$os" = "windows" ]; then ext=".exe"; fi; \
		out="$(DIST_DIR)/$(BIN)-$(VERSION)-$$os-$$arch$$ext"; \
		echo "==> $$os/$$arch -> $$out"; \
		CGO_ENABLED=0 GOOS="$$os" GOARCH="$$arch" $(GO) build -ldflags "$(LDFLAGS)" -o "$$out" $(CMD); \
	done

release-smoke:
	@$(BASH) scripts/release-smoke.sh

release-version-check:
	@VERSION="$(VERSION)" $(BASH) scripts/release-version-check.sh

release: release-check clean web-build build-cross

docker-build:
	@docker build \
		--build-arg VERSION="$(VERSION)" \
		--build-arg COMMIT="$(COMMIT)" \
		--build-arg BUILD_TIME="$(BUILD_TIME)" \
		-t "$(DOCKER_IMAGE)" .

docker-runtime-build:
	@$(MAKE) build-one PLATFORM=linux/amd64 VERSION="$(VERSION)"
	@mkdir -p "$(OUT_DIR)"
	@cp "$(DIST_DIR)/$(BIN)-$(VERSION)-linux-amd64" "$(OUT_DIR)/argora-linux-amd64"
	@docker build -f Dockerfile.runtime -t "$(RUNTIME_IMAGE)" .

run:
	@$(GO) run $(CMD) $(ARGS)

web:
	@$(GO) run $(CMD) web --addr 127.0.0.1:8080

tidy:
	@$(GO) mod tidy

clean:
	@rm -rf "$(OUT_DIR)" "$(DIST_DIR)"
