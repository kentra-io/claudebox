.PHONY: build test test-e2e test-e2e-short clean install help guard

help: ## Show available commands
	@grep -E '^[a-zA-Z0-9_-]+:.*?## .*$$' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  %-18s %s\n", $$1, $$2}'

build: ## Build the cb binary
	go build -buildvcs=false -o cb .

test: ## Run unit tests
	GOTMPDIR=$(CURDIR)/.tmp go test ./...

guard: build ## Check for active Claude sessions before destructive operations
	@./cb guard

test-e2e: guard ## Run E2E tests (requires Docker + Claude auth)
	cd test/e2e && go test -v -count=1

test-e2e-short: guard ## Run E2E tests without Claude API calls (requires Docker)
	cd test/e2e && go test -v -short -count=1

images: build ## Build Docker images via the CLI
	./cb build

install: ## Install to GOPATH/bin
	go install .
	@mkdir -p $(HOME)/.claude/skills/claudebox
	@cp skills/SKILL.md $(HOME)/.claude/skills/claudebox/SKILL.md
	@mkdir -p $(HOME)/.claude/skills/continuous-learning
	@cp -R .claude/skills/continuous-learning/ $(HOME)/.claude/skills/continuous-learning/

clean: ## Remove build artifacts
	rm -f cb
	rm -f /tmp/cb-e2e-test
	rm -rf .tmp

.DEFAULT_GOAL := help
