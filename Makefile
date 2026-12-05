SHELL := /usr/bin/env bash
.DEFAULT_GOAL := help

DEV_POSTGRES_URL ?= postgres://orpheus:orpheus@127.0.0.1:54329/orpheus?sslmode=disable
DEV_TEST_POSTGRES_URL ?= postgres://orpheus:orpheus@127.0.0.1:54329/postgres?sslmode=disable
DEV_MUSIC_DIR ?= $(CURDIR)/.local/music
DEV_PORT ?= 8080
VITE_PORT ?= 5173
DEV_EMAIL ?= dev@orpheus.local
DEV_PASSWORD ?= orpheus-dev-password

.PHONY: help setup format-check check test-go test-frontend test test-integration test-consumer-e2e test-e2e build bundle-check bench perf dev-up dev-down seed preview preview-ui verify

help: ## Show available targets
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z0-9_-]+:.*## / {printf "  \033[36m%-20s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

setup: ## Install Go and frontend dependencies
	go mod download
	bun install --cwd frontend --frozen-lockfile

format-check: ## Check frontend formatting with Prettier
	bun run --cwd frontend format:check

check: ## Run Svelte and TypeScript type checks
	bun run --cwd frontend check

test-go: ## Run Go unit tests with race detector
	go test -race ./...

test-frontend: ## Run frontend Vitest suite
	bun run --cwd frontend test

test: format-check check test-frontend test-go ## Run all fast unit and static checks

test-integration: ## Run Go integration tests (uses ORPHEUS_TEST_POSTGRES_URL if set, else Testcontainers)
	go test -race -tags=integration ./internal/... -count=1

test-consumer-e2e: ## Run full outbox + orpheus-consumer E2E integration test
	go test -race -tags=integration ./integration/... -count=1

build: ## Build frontend into web/ and compile Go binary
	bun run --cwd frontend build
	go build ./cmd/orpheus

bundle-check: ## Verify frontend bundle sizes stay within budget
	bun run --cwd frontend bundle:check

bench: ## Run Go benchmarks with allocation stats
	go test -bench=. -benchmem -run='^$$' ./internal/store ./internal/services

perf: ## Run local HTTP latency & cache SLO benchmark against a seeded server
	go run ./cmd/perfcheck

test-e2e: ## Run Playwright browser smoke tests
	bun run --cwd frontend test:e2e

dev-up: ## Start local Postgres (and optional RabbitMQ via --profile rabbitmq) in Docker
	docker compose -f compose.dev.yaml up -d --wait postgres

dev-down: ## Stop local dev containers
	docker compose -f compose.dev.yaml down

seed: ## Migrate and seed the local dev Postgres database and silent audio files
	DATABASE_URL="$(DEV_POSTGRES_URL)" MUSIC_LIBRARY_PATH="$(DEV_MUSIC_DIR)" \
		go run ./cmd/devseed -email "$(DEV_EMAIL)" -password "$(DEV_PASSWORD)"

preview: ## Boot full-stack local dev preview (Postgres + seeded data + built UI on :8080)
	./scripts/preview.sh

preview-ui: build ## Run synthetic UI-only preview server (no Docker/DB required) on :8082
	python3 frontend/tests/preview_server.py

verify: test build bundle-check test-integration ## Full pre-commit verification gate
