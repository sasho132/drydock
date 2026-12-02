SHELL := /bin/bash

BINARY  := drydock
MODULE  := github.com/sasho132/drydock
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
DATE    ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)

# Optional docker build settings. DOCKER_NETWORK=host makes module downloads
# follow the host's routing (needed when host traffic uses a VPN or Tailscale
# exit node that bridged build containers cannot reach).
DOCKER_PLATFORM ?=
DOCKER_NETWORK  ?=

# make release: where the image goes and for which platforms. PUSH=false builds
# without pushing; LATEST=false leaves the latest tag alone.
IMAGE     ?= ghcr.io/sasho132/drydock
PLATFORMS ?= linux/amd64,linux/arm64
PUSH      ?= true
LATEST    ?= true

# Shown on the GitHub package page. A multi-platform image carries them as
# annotations on its index; the Dockerfile's labels cover single-platform builds.
IMAGE_SOURCE      := https://github.com/sasho132/drydock
IMAGE_DESCRIPTION := Docker auto-updater that verifies each update and rolls back the ones that fail.
IMAGE_LICENSES    := MIT

LDFLAGS := -s -w \
  -X $(MODULE)/internal/version.Version=$(VERSION) \
  -X $(MODULE)/internal/version.Commit=$(COMMIT) \
  -X $(MODULE)/internal/version.Date=$(DATE)

.PHONY: all build install dev test test-race vet fmt fmt-check check docker release smoke hooks clean help

all: check build

build: ## Build the binary into ./drydock
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o $(BINARY) .

install: ## Install into GOBIN
	CGO_ENABLED=0 go install -trimpath -ldflags "$(LDFLAGS)" .

dev: build ## Run from source with debug logs and a loopback dashboard (ONLY=<name> to restrict)
	DRYDOCK_LOG_LEVEL=debug \
	DRYDOCK_STATE_FILE=./drydock-state.json \
	./$(BINARY) run --api --api-addr 127.0.0.1:8080 --monitor-only \
	  $(if $(ONLY),--only $(ONLY),)

test: ## Run unit tests
	go test ./...

test-race: ## Run unit tests with the race detector
	go test -race ./...

vet: ## Run go vet
	go vet ./...

fmt: ## Format all Go files
	gofmt -w .

fmt-check: ## Fail if any Go file is not formatted
	@out=$$(gofmt -l .); if [ -n "$$out" ]; then echo "unformatted files:"; echo "$$out"; exit 1; fi

check: fmt-check vet test ## Format check, vet, and test

docker: ## Build the container image (DOCKER_PLATFORM=linux/amd64 DOCKER_NETWORK=host)
	docker build \
	  $(if $(DOCKER_PLATFORM),--platform=$(DOCKER_PLATFORM),) \
	  $(if $(DOCKER_NETWORK),--network=$(DOCKER_NETWORK),) \
	  --build-arg VERSION=$(VERSION) \
	  --build-arg COMMIT=$(COMMIT) \
	  --build-arg DATE=$(DATE) \
	  -t drydock:$(VERSION) -t drydock:latest .

release: ## Build and push a multi-platform image of the tagged commit; refuses a branch behind its upstream (IMAGE, PLATFORMS, PUSH, LATEST)
	@branch=$$(git symbolic-ref --quiet --short HEAD || true); \
	upstream=$$(git rev-parse --abbrev-ref --symbolic-full-name '@{u}' 2>/dev/null || true); \
	if [ -n "$$branch" ] && [ -n "$$upstream" ]; then \
	  git fetch --quiet "$${upstream%%/*}" || { echo "release: could not fetch $$upstream to check that $$branch is current"; exit 1; }; \
	  behind=$$(git rev-list --count "HEAD..$$upstream"); \
	  if [ "$$behind" -gt 0 ]; then \
	    echo "release: $$branch is $$behind commit(s) behind $$upstream; run git pull and tag the new tip"; \
	    echo "         (a tag already pushed for this commit stays as it is; use the next version)"; exit 1; fi; \
	fi; \
	tag=$$(git tag --points-at HEAD --sort=-version:refname | head -n 1); \
	if [ -z "$$tag" ]; then echo "release: HEAD has no tag; tag it first, e.g. git tag v1.2.3"; exit 1; fi; \
	if [ -n "$$(git status --porcelain)" ]; then echo "release: commit or stash your changes first"; exit 1; fi; \
	if [ "$(PUSH)" = true ] && ! git ls-remote --exit-code --tags origin "refs/tags/$$tag" >/dev/null; then \
	  echo "release: push the tag first: git push origin $$tag"; exit 1; fi; \
	tags="-t $(IMAGE):$$tag"; \
	if [ "$(LATEST)" = true ]; then tags="$$tags -t $(IMAGE):latest"; fi; \
	echo "release: $(IMAGE):$$tag for $(PLATFORMS)"; \
	set -x; docker buildx build \
	  --platform $(PLATFORMS) \
	  $(if $(DOCKER_NETWORK),--network=$(DOCKER_NETWORK),) \
	  --build-arg VERSION=$$tag \
	  --build-arg COMMIT=$(COMMIT) \
	  --build-arg DATE=$(DATE) \
	  --annotation "index:org.opencontainers.image.source=$(IMAGE_SOURCE)" \
	  --annotation "index:org.opencontainers.image.description=$(IMAGE_DESCRIPTION)" \
	  --annotation "index:org.opencontainers.image.licenses=$(IMAGE_LICENSES)" \
	  $$tags $(if $(filter true,$(PUSH)),--push,) .

smoke: build ## End-to-end update/rollback test against the local Docker daemon
	./scripts/smoke.sh

hooks: ## Run the checks before every git push (once per clone)
	git config core.hooksPath .githooks

clean: ## Remove build artefacts
	rm -f $(BINARY) coverage.out

help: ## Show this help
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  %-12s %s\n", $$1, $$2}'
