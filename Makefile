.PHONY: help build image container-test test cover test-race lint lint-rules ci-scripts go-version-check vuln secrets-scan check clean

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

build: ## Build bin/tallyfin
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

go-version-check: ## Fail if a Dockerfile or workflow uses a Go other than go.mod's toolchain
	@bash scripts/ci/go-version-check.sh

vuln: ## Run govulncheck at the revision CI uses
	go run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION) ./...

secrets-scan: ## Scan the whole git history for secrets (needs gitleaks)
	gitleaks git --redact --no-banner .

check: ci-scripts go-version-check lint lint-rules cover test-race vuln ## Run what the gating CI jobs run (do this before opening a pull request)

clean: ## Remove build and coverage output
	rm -rf bin coverage.out
