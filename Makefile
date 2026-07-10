LOCAL_BIN := $(CURDIR)/.tmp/bin
STATICCHECK := $(LOCAL_BIN)/staticcheck
GOLANGCI_LINT := $(LOCAL_BIN)/golangci-lint
CYCLONEDX_GOMOD := $(LOCAL_BIN)/cyclonedx-gomod
GOVULNCHECK := $(LOCAL_BIN)/govulncheck

.PHONY: build test test-state test-recovery test-runners test-platform-plugin test-herdr-cli test-adapters-capture verify fmt-check fmt vet staticcheck lint generate-check tools release-check supply-chain-check acceptance clean-tools

# Local verification tools live under .tmp/bin so make verify works on fresh clones
# without relying on globally installed binaries.

build:
	@echo ">>> build"
	CGO_ENABLED=0 go build ./...

test:
	@echo ">>> test"
	CGO_ENABLED=0 go test ./...

test-state:
	@echo ">>> test-state"
	CGO_ENABLED=0 go test -count=1 ./internal/state/...

test-recovery:
	@echo ">>> test-recovery"
	CGO_ENABLED=0 go test -count=1 ./internal/recovery/...

test-runners:
	@echo ">>> test-runners"
	CGO_ENABLED=0 go test -count=1 ./internal/runner/...

test-platform-plugin:
	@echo ">>> test-platform-plugin"
	CGO_ENABLED=0 go test -count=1 ./internal/plugin/... ./internal/platform/... ./internal/command/...

test-herdr-cli:
	@echo ">>> test-herdr-cli"
	CGO_ENABLED=0 go test ./...

test-adapters-capture:
	@echo ">>> test-adapters-capture"
	CGO_ENABLED=0 go test -count=1 ./internal/adapter/... ./internal/inject/... ./internal/capture/...

verify: fmt-check vet staticcheck lint generate-check build test

fmt: fmt-check

fmt-check:
	@echo ">>> fmt-check"
	@files="$$(gofmt -l .)"; \
	if [ -n "$$files" ]; then \
		printf '%s\n' "$$files"; \
		exit 1; \
	fi

vet:
	@echo ">>> vet"
	CGO_ENABLED=0 go vet ./...

staticcheck: $(STATICCHECK)
	@echo ">>> staticcheck"
	CGO_ENABLED=0 $(STATICCHECK) ./...

lint: $(GOLANGCI_LINT)
	@echo ">>> lint"
	CGO_ENABLED=0 $(GOLANGCI_LINT) run

generate-check:
	@echo ">>> generate-check"
	@before="$$(mktemp)"; \
	after="$$(mktemp)"; \
	trap 'rm -f "$$before" "$$after"' EXIT; \
	git status --porcelain=v1 --untracked-files=all -- . > "$$before"; \
	go generate ./... || { echo "go generate failed"; exit 1; }; \
	git status --porcelain=v1 --untracked-files=all -- . > "$$after"; \
	if ! cmp -s "$$before" "$$after"; then \
		echo "generated files drifted; run go generate ./... and review the diff"; \
		echo "status before:"; \
		cat "$$before"; \
		echo "status after:"; \
		cat "$$after"; \
		git diff -- .; \
		exit 1; \
	fi

tools: $(STATICCHECK) $(GOLANGCI_LINT) $(GOVULNCHECK)

release-check: $(CYCLONEDX_GOMOD)
	@echo ">>> release-check"
	CGO_ENABLED=0 go run ./cmd/release-check --sbom-tool $(CYCLONEDX_GOMOD)

supply-chain-check: $(GOVULNCHECK)
	@echo ">>> supply-chain-check"
	@before="$$(mktemp)"; \
	after="$$(mktemp)"; \
	trap 'rm -f "$$before" "$$after"' EXIT; \
	git status --porcelain=v1 --untracked-files=all -- . > "$$before"; \
	CGO_ENABLED=0 go run ./cmd/supply-chain-check --govulncheck $(GOVULNCHECK) || { echo "supply-chain-check failed"; exit 1; }; \
	git status --porcelain=v1 --untracked-files=all -- . > "$$after"; \
	if ! cmp -s "$$before" "$$after"; then \
		echo "third-party notices drifted; run make supply-chain-check and review the diff"; \
		echo "status before:"; \
		cat "$$before"; \
		echo "status after:"; \
		cat "$$after"; \
		git diff -- THIRD_PARTY_NOTICES.md go.mod go.sum; \
		exit 1; \
	fi

acceptance: release-check supply-chain-check
	@echo ">>> acceptance"
	CGO_ENABLED=0 go test -count=1 ./internal/command/... ./internal/runner/...

$(STATICCHECK):
	mkdir -p $(LOCAL_BIN)
	GOBIN=$(LOCAL_BIN) go install honnef.co/go/tools/cmd/staticcheck@latest

$(GOLANGCI_LINT):
	mkdir -p $(LOCAL_BIN)
	GOBIN=$(LOCAL_BIN) go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest

$(CYCLONEDX_GOMOD):
	mkdir -p $(LOCAL_BIN)
	GOBIN=$(LOCAL_BIN) go install github.com/CycloneDX/cyclonedx-gomod/cmd/cyclonedx-gomod@latest

$(GOVULNCHECK):
	mkdir -p $(LOCAL_BIN)
	GOBIN=$(LOCAL_BIN) go install golang.org/x/vuln/cmd/govulncheck@latest

clean-tools:
	rm -rf $(LOCAL_BIN)
