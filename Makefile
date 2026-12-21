BINARY := krci-mcp-server

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo "v0.0.0-dev")

GO_BUILD_FLAGS ?= -trimpath
GO_LDFLAGS = -s -w -X main.version=$(VERSION)

DIST_DIR := dist
BIN_DIR := bin

# The version is in the file name: a new version installs a new binary.
GOLANGCI_LINT_VERSION ?= v2.15.0
OAPICODEGEN_VERSION ?= v2.9.0
GORELEASER_VERSION ?= v2.20.6
GITCHGLOG_VERSION ?= v0.15.4
GOLANGCI_LINT := $(BIN_DIR)/golangci-lint-$(GOLANGCI_LINT_VERSION)
OAPICODEGEN := $(BIN_DIR)/oapi-codegen-$(OAPICODEGEN_VERSION)
GORELEASER := $(BIN_DIR)/goreleaser-$(GORELEASER_VERSION)
GITCHGLOG := $(BIN_DIR)/git-chglog-$(GITCHGLOG_VERSION)

# Evaluation set: the runner and the adapter that connects it to Claude Code.
MCPCHECKER_VERSION ?= v0.0.23
CLAUDE_AGENT_ACP_VERSION ?= 0.117.0
MCPCHECKER := $(BIN_DIR)/mcpchecker-$(MCPCHECKER_VERSION)
CLAUDE_AGENT_ACP_DIR := $(BIN_DIR)/claude-agent-acp-$(CLAUDE_AGENT_ACP_VERSION)
CLAUDE_AGENT_ACP := $(CLAUDE_AGENT_ACP_DIR)/node_modules/.bin/claude-agent-acp
STUB := $(DIST_DIR)/krci-api-stub

EVAL_MODELS ?= claude-sonnet-5-5 claude-haiku-5-5
# EVAL_SHARDS: shards of each model. Agent sessions at the same time: models times shards.
EVAL_SHARDS ?= 6
# EVAL_STUB_ADDR: stub of shard j of model i of EVAL_MODELS, from 0, on port+i*EVAL_SHARDS+j.
EVAL_STUB_ADDR ?= 127.0.0.1:8787
# EVAL_AGENT_DIR: parent of the session directories of the agent, <EVAL_AGENT_DIR>/<model>/shard-<j>. Outside the repository: no CLAUDE.md of it loads.
EVAL_AGENT_DIR ?= /tmp/krci-mcp-server-eval

# PORTAL_API_VERSION: the krci-portal commit SHA or release tag of the contract document.
# SPEC is a byte copy of that document.
PORTAL_API_VERSION ?= 99e253a9efb912c4a0736bc34a4a17d0a6fcd9e7
PORTAL_SPEC_URL := https://raw.githubusercontent.com/KubeRocketCI/krci-portal/$(PORTAL_API_VERSION)/packages/trpc/api/openapi.json
SPEC := internal/krciapi/openapi/spec.json
OAPICODEGEN_CONFIG := internal/krciapi/openapi/config.yaml
GENERATED_CLIENT_DIR := internal/krciapi/restapi

.PHONY: build build-stub eval eval-budgets test tool-schemas lint lint-fix clean generate verify-spec tools tools-key golangci-lint oapi-codegen goreleaser git-chglog changelog release-check release-snapshot release ci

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

build-stub: ## Build the stub of the KubeRocketCI API; no release holds it
	@mkdir -p $(DIST_DIR)
	CGO_ENABLED=0 go build $(GO_BUILD_FLAGS) -o $(STUB) ./cmd/krci-api-stub

# Needs a Claude Code login, node, jq and curl. EVAL_ARGS: mcpchecker flags for a part of the set, e.g. EVAL_ARGS="--run 05 --verbose".
eval: build build-stub $(MCPCHECKER) $(CLAUDE_AGENT_ACP) ## Run the evaluation set on each model of EVAL_MODELS; write evals/results.json; fail a case over its budget on each model
	go test -count=1 -run '^TestEachToolSchemaEqualsItsStoredCopy$$' ./internal/mcpserver
	MCPCHECKER=$(abspath $(MCPCHECKER)) ACP_BIN_DIR=$(abspath $(dir $(CLAUDE_AGENT_ACP))) \
		SERVER_BIN_DIR=$(abspath $(DIST_DIR)) STUB=$(abspath $(STUB)) \
		EVAL_MODELS="$(EVAL_MODELS)" EVAL_SHARDS=$(EVAL_SHARDS) EVAL_STUB_ADDR=$(EVAL_STUB_ADDR) EVAL_AGENT_DIR=$(EVAL_AGENT_DIR) EVAL_RUNNER="mcpchecker $(MCPCHECKER_VERSION)" \
		EVAL_ARGS="$(EVAL_ARGS)" bash evals/run.sh

eval-budgets: ## Set the budgets of evals/budgets.json from evals/results.json: tokens plus 20% plus one turn at the mean cost of the run
	bash evals/seed-budgets.sh $(CASES)

test: ## Run tests with race detector and coverage
	go test -race -count=1 -cover -coverprofile=coverage.out ./...

tool-schemas: ## Write the stored copy of each tool schema from tools/list
	UPDATE_TOOL_SCHEMAS=1 go test -count=1 -run '^TestEachToolSchemaEqualsItsStoredCopy$$' ./internal/mcpserver
	@echo "Stored copies updated in internal/mcpserver/testdata/tools. Run 'make eval' before you commit them."

lint: $(GOLANGCI_LINT) ## Run golangci-lint
	$(GOLANGCI_LINT) run

lint-fix: $(GOLANGCI_LINT) ## Run golangci-lint with auto-fix
	$(GOLANGCI_LINT) run --fix

clean: ## Remove build artifacts
	rm -rf $(DIST_DIR) $(BIN_DIR) coverage.out

# NEXT_RELEASE_TAG: version of the coming tag, no v prefix. Commits after the last tag go under it.
changelog: $(GITCHGLOG) ## Write CHANGELOG.md from the git history (NEXT_RELEASE_TAG=X.Y.Z before a release)
ifneq ($(NEXT_RELEASE_TAG),)
	$(GITCHGLOG) --next-tag v$(NEXT_RELEASE_TAG) -o CHANGELOG.md
else
	$(GITCHGLOG) -o CHANGELOG.md
endif

release-check: $(GORELEASER) ## Validate the GoReleaser configuration
	$(GORELEASER) check

# No signature, no SBOM: no GPG key and no syft needed.
release-snapshot: $(GORELEASER) ## Build all release archives into dist/ without publishing
	$(GORELEASER) release --snapshot --clean --skip=sign,sbom

# Needs GITHUB_TOKEN, GPG_FINGERPRINT and syft on PATH.
release: $(GORELEASER) ## Publish the release of the tag at HEAD
	$(GORELEASER) release --clean

ci: lint test build ## Run the CI pipeline locally

$(BIN_DIR):
	mkdir -p $(BIN_DIR)

$(GOLANGCI_LINT): | $(BIN_DIR)
	GOBIN=$(abspath $(BIN_DIR)) go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)
	mv $(BIN_DIR)/golangci-lint $@

$(OAPICODEGEN): | $(BIN_DIR)
	GOBIN=$(abspath $(BIN_DIR)) go install github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen@$(OAPICODEGEN_VERSION)
	mv $(BIN_DIR)/oapi-codegen $@

$(GORELEASER): | $(BIN_DIR)
	GOBIN=$(abspath $(BIN_DIR)) go install github.com/goreleaser/goreleaser/v2@$(GORELEASER_VERSION)
	mv $(BIN_DIR)/goreleaser $@

$(GITCHGLOG): | $(BIN_DIR)
	GOBIN=$(abspath $(BIN_DIR)) go install github.com/git-chglog/git-chglog/cmd/git-chglog@$(GITCHGLOG_VERSION)
	mv $(BIN_DIR)/git-chglog $@

$(MCPCHECKER): | $(BIN_DIR)
	GOBIN=$(abspath $(BIN_DIR)) go install github.com/mcpchecker/mcpchecker/cmd/mcpchecker@$(MCPCHECKER_VERSION)
	mv $(BIN_DIR)/mcpchecker $@

$(CLAUDE_AGENT_ACP): | $(BIN_DIR)
	npm --prefix $(CLAUDE_AGENT_ACP_DIR) install --no-fund --no-audit @agentclientprotocol/claude-agent-acp@$(CLAUDE_AGENT_ACP_VERSION)

golangci-lint: $(GOLANGCI_LINT) ## Install golangci-lint

oapi-codegen: $(OAPICODEGEN) ## Install oapi-codegen

goreleaser: $(GORELEASER) ## Install goreleaser

git-chglog: $(GITCHGLOG) ## Install git-chglog

tools: golangci-lint oapi-codegen goreleaser git-chglog ## Install all development tools

# Read from go.mod without the Go toolchain: tools-key runs before Go is set up.
GO_MOD_VERSION := $(shell awk '$$1 == "go" {print $$2; exit}' go.mod)

# golangci-lint refuses to run when built with a Go version below the go directive of go.mod.
TOOL_VERSION_golangci-lint = $(GOLANGCI_LINT_VERSION)-go$(GO_MOD_VERSION)
TOOL_VERSION_oapi-codegen = $(OAPICODEGEN_VERSION)
TOOL_VERSION_goreleaser = $(GORELEASER_VERSION)
TOOL_VERSION_git-chglog = $(GITCHGLOG_VERSION)

tools-key: ## Print <tool>-<version> of each target in TOOLS, joined by '-' (CI cache key)
	@echo $(foreach tool,$(or $(TOOLS),$(error TOOLS is required)),$(tool)-$(or $(TOOL_VERSION_$(tool)),$(error no version for tool $(tool)))) | tr ' ' '-'
