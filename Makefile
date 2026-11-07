# API Auto Test — developer entry points. Run `make help` for the list.
# GNU make 3.81 (macOS default) ignores .SHELLFLAGS, so recipes guard loops with `|| exit 1`.
SHELL := /bin/bash
.SHELLFLAGS := -eu -o pipefail -c
.DEFAULT_GOAL := help
MAKEFLAGS += --no-print-directory

ROOT       := $(CURDIR)
BIN        := $(ROOT)/bin
WEB        := apps/web
GO_MODULES := apps/api testbed
WITH_ENV   := $(ROOT)/scripts/with-env.sh
COMPOSE    := docker compose -f deploy/docker-compose.yml --env-file .env

# Pinned tool versions (installed into ./bin by `make tools`).
GOLANGCI_LINT_VERSION := v2.15.0
GOLANGCI_LINT         := $(BIN)/golangci-lint
GOLANGCI_LINT_STAMP   := $(BIN)/.golangci-lint-$(GOLANGCI_LINT_VERSION)

WEB_DEPS_STAMP := $(WEB)/node_modules/.package-lock.json

GO_LDFLAGS := -X github.com/williamthadd/api-auto-test/apps/api/internal/version.Version=$(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

##@ General

.PHONY: help
help: ## Show this help
	@awk 'BEGIN {FS = ":.*##"; printf "Usage: make \033[36m<target>\033[0m\n"} \
		/^[a-zA-Z0-9_-]+:.*?##/ { printf "  \033[36m%-18s\033[0m %s\n", $$1, $$2 } \
		/^##@/ { printf "\n\033[1m%s\033[0m\n", substr($$0, 5) }' $(MAKEFILE_LIST)

.PHONY: env
env: ## Create .env from .env.example if it is missing or empty
	@if [[ ! -s .env ]]; then cp .env.example .env && echo "created .env from .env.example"; fi

.PHONY: tools
tools: $(GOLANGCI_LINT_STAMP) ## Install pinned dev tools into ./bin

$(GOLANGCI_LINT_STAMP):
	@mkdir -p $(BIN)
	GOBIN=$(BIN) go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)
	@rm -f $(BIN)/.golangci-lint-* && touch $@

.PHONY: deps
deps: web-deps ## Download Go modules and install web dependencies
	@for m in $(GO_MODULES); do (cd $$m && go mod download) || exit 1; done

.PHONY: web-deps
web-deps: $(WEB_DEPS_STAMP)

$(WEB_DEPS_STAMP): $(WEB)/package.json $(WEB)/package-lock.json
	npm --prefix $(WEB) ci --no-fund --no-audit
	@touch $@

##@ Development

.PHONY: dev
dev: env web-deps infra-up migrate-up build-go ## Start infra, migrate, then run api + worker + web
	./scripts/dev.sh

.PHONY: infra-up
infra-up: env ## Start MySQL, Redis and the testbed (waits until healthy)
	$(COMPOSE) up -d --build --wait

.PHONY: infra-down
infra-down: ## Stop the infrastructure containers (keeps data)
	$(COMPOSE) down

.PHONY: infra-reset
infra-reset: ## Stop the infrastructure and DELETE its volumes (local MySQL data)
	$(COMPOSE) down -v

.PHONY: infra-logs
infra-logs: ## Follow infrastructure logs
	$(COMPOSE) logs -f

##@ Database

.PHONY: migrate-up
migrate-up: build-migrate ## Apply all pending migrations
	$(WITH_ENV) $(BIN)/migrate up

.PHONY: migrate-down
migrate-down: build-migrate ## Roll back the most recent migration
	$(WITH_ENV) $(BIN)/migrate down 1

.PHONY: migrate-version
migrate-version: build-migrate ## Print the current schema version
	$(WITH_ENV) $(BIN)/migrate version

.PHONY: migrate-create
migrate-create: build-migrate ## Create a migration pair: make migrate-create NAME=add_things
	@test -n "$(NAME)" || (echo "usage: make migrate-create NAME=description" >&2; exit 1)
	$(BIN)/migrate -dir apps/api/migrations create $(NAME)

##@ Build

.PHONY: build
build: build-go build-web ## Build all binaries and the web bundle

.PHONY: build-go
build-go: ## Build api, worker, migrate and testbed into ./bin
	@mkdir -p $(BIN)
	cd apps/api && go build -ldflags "$(GO_LDFLAGS)" -o $(BIN)/ ./cmd/...
	cd testbed && go build -o $(BIN)/testbed .

.PHONY: build-migrate
build-migrate:
	@mkdir -p $(BIN)
	cd apps/api && go build -o $(BIN)/migrate ./cmd/migrate

.PHONY: build-web
build-web: web-deps ## Type-check and build the web bundle
	npm --prefix $(WEB) run build

##@ Quality

.PHONY: test
test: test-go test-web ## Run unit tests (integration tests skip unless AAT_TEST_* is set)

.PHONY: test-go
test-go:
	@for m in $(GO_MODULES); do echo "==> go test $$m"; (cd $$m && go test -race -count=1 ./...) || exit 1; done

.PHONY: test-web
test-web: web-deps
	npm --prefix $(WEB) test

.PHONY: test-integration
test-integration: infra-up ## Run all Go tests including MySQL/Redis integration tests
	@for m in $(GO_MODULES); do echo "==> go test (integration) $$m"; (cd $$m && $(WITH_ENV) go test -race -count=1 ./...) || exit 1; done

.PHONY: lint
lint: lint-go lint-web ## Run all linters and format checks

.PHONY: lint-go
lint-go: tools
	@for m in $(GO_MODULES); do echo "==> golangci-lint $$m"; (cd $$m && $(GOLANGCI_LINT) run ./...) || exit 1; done

.PHONY: lint-web
lint-web: web-deps
	npm --prefix $(WEB) run lint
	npm --prefix $(WEB) run format:check
	npm --prefix $(WEB) run typecheck

.PHONY: fmt
fmt: tools web-deps ## Format Go and web sources
	@for m in $(GO_MODULES); do (cd $$m && $(GOLANGCI_LINT) fmt ./...) || exit 1; done
	npm --prefix $(WEB) run format

.PHONY: clean
clean: ## Remove build output (keeps tools and node_modules)
	rm -f $(BIN)/api $(BIN)/worker $(BIN)/migrate $(BIN)/testbed
	rm -rf $(WEB)/dist
