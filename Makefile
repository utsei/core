.DEFAULT_GOAL := help

GO ?= go
AIR ?= air
BUILD_PATH ?= bin/core
DOCKER_COMPOSE := docker compose -f docker-compose.yml
KOKORO_COMPOSE := docker compose -f docker-compose.kokoro.yml
WHISPER_COMPOSE := docker compose -f docker-compose.whisper.yml

.PHONY: docker-network help build run dev test docker-up docker-down docker-logs kokoro-up kokoro-down kokoro-logs whisper-up whisper-down whisper-logs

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

docker-network: ## Ensure the shared Core/Kokoro/Whisper network exists
	@docker network inspect utsei >/dev/null 2>&1 || docker network create utsei >/dev/null || docker network inspect utsei >/dev/null

docker-up: docker-network ## Build and run Core independently
	$(DOCKER_COMPOSE) up --build -d

docker-down: ## Stop and remove only Core
	$(DOCKER_COMPOSE) down

docker-logs: ## Follow container logs
	$(DOCKER_COMPOSE) logs -f

kokoro-up: docker-network ## Build and run Kokoro TTS sidecar with Docker Compose
	$(KOKORO_COMPOSE) up --build -d

kokoro-down: ## Stop Kokoro TTS Docker Compose service
	$(KOKORO_COMPOSE) down

kokoro-logs: ## Follow Kokoro TTS container logs
	$(KOKORO_COMPOSE) logs -f

whisper-up: docker-network ## Build and run whisper.cpp STT sidecar with Docker Compose
	$(WHISPER_COMPOSE) up --build -d

whisper-down: ## Stop whisper.cpp STT Docker Compose service
	$(WHISPER_COMPOSE) down

whisper-logs: ## Follow whisper.cpp STT container logs
	$(WHISPER_COMPOSE) logs -f
