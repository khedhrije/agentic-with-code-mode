SHELL := /bin/bash
GO ?= go
COMPOSE ?= docker compose

.PHONY: help up up-web down build rebuild logs ps seed test test-db lint fmt vet tidy clean

help: ## List targets
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "%-12s %s\n", $$1, $$2}'

up: ## Start the stack (postgres, mcp-crm, mcp-billing, sandbox, api)
	$(COMPOSE) up -d --build

up-web: ## Start the stack including the web frontend
	$(COMPOSE) --profile web up -d --build

down: ## Stop the stack
	$(COMPOSE) --profile web down

build: ## Build all service images
	$(COMPOSE) --profile web build

rebuild: ## Force a rebuild without cache
	$(COMPOSE) build --no-cache

logs: ## Tail the Go services logs
	$(COMPOSE) logs -f api sandbox mcp-crm mcp-billing

ps: ## Show service status
	$(COMPOSE) ps

seed: ## Seed the demo business database (schema biz)
	$(COMPOSE) --profile seed run --rm seed

test: ## Run all Go tests (database-dependent tests skip without APP_TEST_DB_DSN)
	$(GO) test -race ./...

test-db: ## Run all tests against the compose postgres
	APP_TEST_DB_DSN='postgres://codemode:codemode@localhost:5433/codemode?sslmode=disable' $(GO) test -race ./...

lint: ## vet + gofmt check
	$(GO) vet ./...
	@files=$$(gofmt -l . 2>/dev/null); if [ -n "$$files" ]; then echo "gofmt needed on:"; echo "$$files"; exit 1; fi

fmt: ## gofmt the tree
	gofmt -w .

vet: ## go vet only
	$(GO) vet ./...

tidy: ## go mod tidy
	$(GO) mod tidy

clean: ## Remove build artifacts and stop the stack
	$(COMPOSE) --profile web down -v --remove-orphans
	rm -rf bin
