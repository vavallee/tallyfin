.PHONY: help web-install web-build web-check e2e build image container-test fuzz licences test cover test-race lint lint-rules ci-scripts go-version-check vuln secrets-scan check clean

# Pinned so `make vuln` locally and the govulncheck job in
# .github/workflows/security.yml resolve the same tool; @latest would let a
# local run disagree with CI in either direction.
GOVULNCHECK_VERSION ?= d1f380186385b4f64e00313f31743df8e4b89a77

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo "dev")
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo "unknown")
VERSION_PKG := github.com/vavallee/tallyfin/internal/version
LDFLAGS := -ldflags "-w -s -X $(VERSION_PKG).version=$(VERSION) -X $(VERSION_PKG).commit=$(COMMIT)"

help: ## Show this help
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | sort | awk 'BEGIN {FS = ":.*?## "}; {printf "\033[36m%-20s\033[0m %s\n", $$1, $$2}'

web-install: ## Install the web app's dependencies as locked
	cd web && npm ci

web-build: web-install ## Build the web app into internal/webui/dist
	cd web && npm run build

web-check: web-install ## Lint, type-check, test and build the web app
	cd web && npm run lint && npm run openapi:check && npm run typecheck && npm run coverage && npm run build
	TALLYFIN_REQUIRE_WEB=1 go test ./internal/webui

e2e: build ## End-to-end test; needs TALLYFIN_E2E_DATABASE_URL (an empty database) and a browser
	bash scripts/ci/e2e.sh

build: web-build ## Build bin/tallyfin with the web app in it
	CGO_ENABLED=0 go build $(LDFLAGS) -o bin/tallyfin ./cmd/tallyfin

image: ## Build the container image as tallyfin:local
	docker build --build-arg VERSION=$(VERSION) --build-arg COMMIT=$(COMMIT) -t tallyfin:local .

container-test: ## Boot compose.example.yaml with tallyfin:local and check the container (needs docker)
	bash scripts/ci/container-test.sh tallyfin:local

test: ## Run the Go tests
	go test ./...

cover: ## Run the Go tests and write coverage.out (what CI uploads to Codecov)
	go test -coverprofile=coverage.out -covermode=atomic ./...

test-race: ## Run the Go tests under the race detector
	go test -race ./...

lint: ## Run golangci-lint (gofmt, go vet and the linters in .golangci.yml)
	golangci-lint run ./...

lint-rules: ## Prove the layering and forbidden-construct lint rules still fire (needs golangci-lint and jq)
	bash scripts/ci/lint-rules_test.sh

ci-scripts: ## Shellcheck scripts/ci and run their tests
	shellcheck scripts/*.sh scripts/ci/*.sh
	bash scripts/ci/go-version-check_test.sh
	bash scripts/ci/integration-needed_test.sh
	bash scripts/ci/fuzz_test.sh
	bash scripts/ci/licence-check_test.sh
	bash scripts/ci/npm-licence-check_test.sh

FUZZTIME ?= 30s

fuzz: ## Fuzz every target for FUZZTIME each
	bash scripts/ci/fuzz.sh run $(FUZZTIME)

licences: ## Fail on a dependency licence not compatible with GPL-3.0
	bash scripts/ci/licence-check.sh
	node scripts/ci/npm-licence-check.mjs web/package-lock.json

go-version-check: ## Fail if a Dockerfile or workflow uses a Go other than go.mod's toolchain
	@bash scripts/ci/go-version-check.sh

vuln: ## Run govulncheck at the revision CI uses
	go run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION) ./...

secrets-scan: ## Scan the whole git history for secrets (needs gitleaks)
	gitleaks git --redact --no-banner .

check: ci-scripts go-version-check lint lint-rules cover test-race web-check vuln licences ## Run what the gating CI jobs run (do this before opening a pull request)

clean: ## Remove build and coverage output
	rm -rf bin coverage.out web/coverage
