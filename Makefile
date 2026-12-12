AWS_PROFILE  ?= hackmajoris-aws
AWS_REGION   ?= eu-central-1
# Empty AWS_PROFILE (e.g. in CI) → no --profile flag; OIDC/env credentials are used instead.
PROFILE_ARG   = $(if $(AWS_PROFILE),--profile $(AWS_PROFILE))
# make >= 4.4 exports command-line vars to $(shell); an empty AWS_PROFILE there breaks the aws CLI.
unexport AWS_PROFILE
AWS_ACCOUNT  ?= $(shell aws sts get-caller-identity $(PROFILE_ARG) --query Account --output text)

.DEFAULT_GOAL := help

.PHONY: help \
        check-web fix-web \
        dev dev-mock build build-web build-server run run-watchlist \
        compose-up compose-build compose-up-d compose-logs compose-down \
        cdk-diff cdk-deploy cdk-destroy analytics \
        cdk-bootstrap ecr-setup

help: ## Show this help
	@awk 'BEGIN {FS = ":.*?## "} \
		/^## ====/ {sub(/^## ==== /, ""); sub(/ ====$$/, ""); printf "\n\033[1m%s\033[0m\n", $$0; next} \
		/^[a-zA-Z_-]+:.*?## / {printf "  \033[36m%-16s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

## ==== Quality ====

test: ## Run Go tests
	go test -race -cover ./...

lint: ## Run Go lint
	golangci-lint run ./...

fmt: ## Run Go formatters
	find . -name "*.go" -not -path "*/vendor/*" | xargs gofmt -w
	find . -name "*.go" -not -path "*/vendor/*" | xargs goimports -w

check-web: ## Run web format, lint and type checks (vp check)
	cd web && npm run check

fix-web: ## Auto-fix web format and lint issues (vp check --fix)
	cd web && npm run check:fix

## ==== Local development ====

dev: build-web ## Build web, then run Go server (live-reload via air) and Vite dev server together
	@trap 'kill 0' EXIT; \
	go run github.com/air-verse/air@latest & \
	cd web && npm run dev

dev-mock: ## Run Vite alone with the in-memory mock /api (no Go server, no real data)
	cd web && npm run dev:mock

build: build-web build-server ## Build web and server

build-web: ## Build the React frontends (brokers-sync and standalone watchlist)
	cd web && npm run build && npm run build:watchlist

build-server: ## Build the Go server binary
	go build -o bin/server ./cmd/server

run: build ## Build, then run the server locally
	./bin/server -data data -web web/dist

run-watchlist: build ## Build, then run the standalone watchlist server locally
	./bin/server -app watchlist -web web/dist-watchlist

## ==== Docker Compose ====

compose-up: ## Run full stack (server + web) at http://localhost:8080
	docker compose up

compose-build: ## Rebuild image and run (use after code changes)
	docker compose up --build

compose-up-d: ## Run in the background (detached)
	docker compose up -d

compose-logs: ## Stream logs from running containers
	docker compose logs -f

compose-down: ## Stop and remove containers
	docker compose down

## ==== AWS / CDK ====

cdk-diff: ## Show pending CDK changes for all stacks
	cd infra && CDK_DEFAULT_ACCOUNT=$(AWS_ACCOUNT) CDK_DEFAULT_REGION=$(AWS_REGION) \
		cdk diff $(PROFILE_ARG)

cdk-deploy: build-web ## Build web and deploy all CDK stacks
	cd infra && CDK_DEFAULT_ACCOUNT=$(AWS_ACCOUNT) CDK_DEFAULT_REGION=$(AWS_REGION) \
		cdk deploy --all $(PROFILE_ARG) --require-approval never --outputs-file cdk-outputs.json

cdk-destroy: ## Destroy all CDK stacks
	cd infra && CDK_DEFAULT_ACCOUNT=$(AWS_ACCOUNT) CDK_DEFAULT_REGION=$(AWS_REGION) \
		cdk destroy --all $(PROFILE_ARG) --force

## ==== Analytics ====

analytics: ## Print watchlist usage stats (scans the live table; read-only)
	go run ./scripts/watchlist-stats -region $(AWS_REGION) $(if $(AWS_PROFILE),-profile $(AWS_PROFILE))

## ==== One-time setup ====

cdk-bootstrap: ## Bootstrap CDK in this account/region
	cd infra && cdk bootstrap aws://$(AWS_ACCOUNT)/$(AWS_REGION) $(PROFILE_ARG)

# Run once after bootstrapping a new environment to cap the CDK asset ECR repo at 2 images.
ecr-setup: ## Cap CDK asset ECR repo at 2 images
	aws ecr put-lifecycle-policy \
		--repository-name cdk-hnb659fds-container-assets-$(AWS_ACCOUNT)-$(AWS_REGION) \
		--lifecycle-policy-text '{"rules":[{"rulePriority":1,"description":"keep last 2 images","selection":{"tagStatus":"any","countType":"imageCountMoreThan","countNumber":2},"action":{"type":"expire"}}]}' \
		$(PROFILE_ARG) \
		--region $(AWS_REGION)
