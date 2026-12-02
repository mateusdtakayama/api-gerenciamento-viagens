.PHONY: up down run build test test-docker cover lint tidy

GO ?= go
COVER_PKGS := ./internal/...

up: ## Sobe API + Postgres via docker compose
	docker compose up --build

down: ## Derruba os containers e volumes
	docker compose down -v

run: ## Roda a API localmente (requer DATABASE_URL)
	$(GO) run ./cmd/api

build:
	$(GO) build -o bin/api ./cmd/api

test: ## Roda todos os testes (integração usa testcontainers -> requer Docker)
	$(GO) test -race -count=1 ./...

test-docker: ## Roda os testes num container (não precisa de Go no host; precisa de Docker)
	docker compose --profile test run --rm tests

cover: ## Testes com relatório de cobertura
	$(GO) test -race -count=1 -coverpkg=$(COVER_PKGS) -coverprofile=coverage.out ./...
	$(GO) tool cover -func=coverage.out | tail -n 1

lint:
	$(GO) vet ./...
	@if command -v golangci-lint >/dev/null 2>&1; then golangci-lint run ./...; else echo "golangci-lint não instalado, pulando"; fi

tidy:
	$(GO) mod tidy
