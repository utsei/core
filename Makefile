.DEFAULT_GOAL := help

GO ?= go
AIR ?= air
BUILD_PATH ?= bin/core
DOCKER_COMPOSE := docker compose

.PHONY: help build run dev test docker-up docker-down docker-logs

help: ## Show available make commands
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | sort | awk 'BEGIN {FS = ":.*?## "}; {printf "\033[36m%-18s\033[0m %s\n", $$1, $$2}'

build: ## Build Go binary
	$(GO) build -o "$(BUILD_PATH)" .

run: ## Run Go server
	$(GO) run main.go

dev: ## Run Core with Air and reload when Go sources change
	GO="$(GO)" $(AIR) -c air.toml

test: ## Run all Go tests
	$(GO) test ./...

docker-up: ## Build and run core with Docker Compose
	$(DOCKER_COMPOSE) up --build -d

docker-down: ## Stop Docker Compose stack
	$(DOCKER_COMPOSE) down

docker-logs: ## Follow container logs
	$(DOCKER_COMPOSE) logs -f
