.DEFAULT_GOAL := help

GO ?= go
DOCKER_COMPOSE := docker compose

.PHONY: help build run test docker-up docker-down docker-logs

help: ## Show available make commands
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | sort | awk 'BEGIN {FS = ":.*?## "}; {printf "\033[36m%-18s\033[0m %s\n", $$1, $$2}'

build: ## Build Go binary
	$(GO) build -o bin/relay .

run: ## Run Go server
	$(GO) run main.go

test: ## Run all Go tests
	$(GO) test ./...

docker-up: ## Build and run relay with Docker Compose
	$(DOCKER_COMPOSE) up --build -d

docker-down: ## Stop Docker Compose stack
	$(DOCKER_COMPOSE) down

docker-logs: ## Follow container logs
	$(DOCKER_COMPOSE) logs -f
