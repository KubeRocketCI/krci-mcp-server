BINARY := krci-mcp-server

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo "v0.0.0-dev")

GO_BUILD_FLAGS ?= -trimpath
GO_LDFLAGS = -s -w -X main.version=$(VERSION)

DIST_DIR := dist
BIN_DIR := bin

# The version is in the file name: a new version installs a new binary.
GOLANGCI_LINT_VERSION ?= v2.15.0
OAPICODEGEN_VERSION ?= v2.9.0
GOLANGCI_LINT := $(BIN_DIR)/golangci-lint-$(GOLANGCI_LINT_VERSION)
OAPICODEGEN := $(BIN_DIR)/oapi-codegen-$(OAPICODEGEN_VERSION)

# PORTAL_API_VERSION: the krci-portal commit SHA or release tag of the contract document.
# SPEC is a byte copy of that document. The krci CLI pins the same ref.
PORTAL_API_VERSION ?= 28f8c9a313414f1f6d3b1c4d89f1619b8f219b89
PORTAL_SPEC_URL := https://raw.githubusercontent.com/KubeRocketCI/krci-portal/$(PORTAL_API_VERSION)/packages/trpc/api/openapi.json
SPEC := internal/krciapi/openapi/spec.json
OAPICODEGEN_CONFIG := internal/krciapi/openapi/config.yaml
GENERATED_CLIENT_DIR := internal/krciapi/restapi

.PHONY: build test tool-schemas lint lint-fix clean generate verify-spec tools tools-key golangci-lint oapi-codegen ci

generate: $(OAPICODEGEN) ## Copy the contract document at PORTAL_API_VERSION and generate the client
	@tmp=$$(mktemp) && trap 'rm -f "$$tmp"' EXIT && \
		curl -fsSL --retry 3 --retry-all-errors -o "$$tmp" $(PORTAL_SPEC_URL) && \
		jq -e .openapi "$$tmp" > /dev/null && \
		cp "$$tmp" $(SPEC)
	$(OAPICODEGEN) --config=$(OAPICODEGEN_CONFIG) $(SPEC)

verify-spec: $(OAPICODEGEN) ## Fail if the spec copy or the generated client differs from PORTAL_API_VERSION
	@tmp=$$(mktemp) && trap 'rm -f "$$tmp"' EXIT && \
		curl -fsSL --retry 3 --retry-all-errors -o "$$tmp" $(PORTAL_SPEC_URL) && \
		if ! cmp -s "$$tmp" $(SPEC); then \
			echo "$(SPEC) is not a byte copy of the contract document at $(PORTAL_API_VERSION). Run 'make generate'."; \
			exit 1; \
		fi
	$(OAPICODEGEN) --config=$(OAPICODEGEN_CONFIG) $(SPEC)
	@changes="$$(git status --porcelain --untracked-files=all -- $(GENERATED_CLIENT_DIR))"; \
		if [ -n "$$changes" ]; then \
			echo "$(GENERATED_CLIENT_DIR) is not the generator output of $(SPEC). Run 'make generate' and commit the result."; \
			echo "$$changes"; \
			exit 1; \
		fi

build: ## Build the server binary
	@mkdir -p $(DIST_DIR)
	CGO_ENABLED=0 go build $(GO_BUILD_FLAGS) -ldflags "$(GO_LDFLAGS)" -o $(DIST_DIR)/$(BINARY) ./cmd/krci-mcp-server

test: ## Run tests with race detector and coverage
	go test -race -count=1 -cover -coverprofile=coverage.out ./...

tool-schemas: ## Write the stored copy of each tool schema from tools/list
	UPDATE_TOOL_SCHEMAS=1 go test -count=1 -run '^TestEachToolSchemaEqualsItsStoredCopy$$' ./internal/mcpserver
	@echo "Stored copies updated in internal/mcpserver/testdata/tools. Run the evaluation set before you commit them."

lint: $(GOLANGCI_LINT) ## Run golangci-lint
	$(GOLANGCI_LINT) run

lint-fix: $(GOLANGCI_LINT) ## Run golangci-lint with auto-fix
	$(GOLANGCI_LINT) run --fix

clean: ## Remove build artifacts
	rm -rf $(DIST_DIR) $(BIN_DIR) coverage.out

ci: lint test build ## Run the CI pipeline locally

$(BIN_DIR):
	mkdir -p $(BIN_DIR)

$(GOLANGCI_LINT): | $(BIN_DIR)
	GOBIN=$(abspath $(BIN_DIR)) go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)
	mv $(BIN_DIR)/golangci-lint $@

$(OAPICODEGEN): | $(BIN_DIR)
	GOBIN=$(abspath $(BIN_DIR)) go install github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen@$(OAPICODEGEN_VERSION)
	mv $(BIN_DIR)/oapi-codegen $@

golangci-lint: $(GOLANGCI_LINT) ## Install golangci-lint

oapi-codegen: $(OAPICODEGEN) ## Install oapi-codegen

tools: golangci-lint oapi-codegen ## Install all development tools

# Read from go.mod without the Go toolchain: tools-key runs before Go is set up.
GO_MOD_VERSION := $(shell awk '$$1 == "go" {print $$2; exit}' go.mod)

# golangci-lint refuses to run when built with a Go version below the go directive of go.mod.
TOOL_VERSION_golangci-lint = $(GOLANGCI_LINT_VERSION)-go$(GO_MOD_VERSION)
TOOL_VERSION_oapi-codegen = $(OAPICODEGEN_VERSION)

tools-key: ## Print <tool>-<version> of each target in TOOLS, joined by '-' (CI cache key)
	@echo $(foreach tool,$(or $(TOOLS),$(error TOOLS is required)),$(tool)-$(or $(TOOL_VERSION_$(tool)),$(error no version for tool $(tool)))) | tr ' ' '-'
