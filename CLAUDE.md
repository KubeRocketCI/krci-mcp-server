# krci-mcp-server

`github.com/KubeRocketCI/krci-mcp-server`: the MCP server of KubeRocketCI. It exposes pipeline run operations, the create of a Branch and reads of Projects, Branches, Deployments, Environments, SCA results and SAST results to AI assistants as MCP tools.

Terms: `GLOSSARY.md`. Decisions: `docs/adr/`.

## Agent skills

- Before filing, reading or closing an issue, or opening a PR: `docs/agents/issue-tracker.md` (Jira `EPMDEDP`, PRs on GitHub). A close always sets resolution Done.
- Before triage or labeling: `docs/agents/triage-labels.md` (default five labels).
- Before domain work: `GLOSSARY.md`, then the ADRs of the area in `docs/adr/` (`docs/agents/domain.md`, single-context).
- A statement about how MCP, a host, an SDK or a comparable MCP server works cites the MCP specification or the source code (file and line, or URL). Mark an item with no source "not confirmed"; name a proposal with no precedent as such.

## Commands

- `make ci`: lint, test, build. `make test`: tests with the race detector.
- `make generate`: copy the contract document at `PORTAL_API_VERSION` and generate the client. `make verify-spec`: the CI check of the two.
- `internal/krciapi/openapi/spec.json` and `internal/krciapi/restapi/api_gen.go`: no hand edit; change `PORTAL_API_VERSION` in the `Makefile` and run `make generate`.
- A tool calls the KubeRocketCI API only through `krciapi.Client.Call`.
- `make eval`: the evaluation set on Sonnet 5.5 and Haiku 5.5 against the stub API; needs a Claude Code login. Run it after a change of a tool name, description or input schema and commit `evals/results.json` (`evals/README.md`). A case over its token budget on each model fails the run; a new or changed case gets its budget from `make eval-budgets`, committed in `evals/budgets.json`.
- `internal/apistub/fixtures/`: answers of the KubeRocketCI API to real runs, with fake names. No invented answer; a new file is a new capture from a cluster. Two derived kinds, each checked by a test: a `-basic` file holds the `PipelineRunBasic` fields of the full file at the same place; a field that a new contract version adds to a run object is set in the captured files in place, `gitTag` as the `VCS_TAG` result of the run, null before the run ends. The tests of the tools and the evaluation set use them.
- `cmd/krci-api-stub` and `internal/apistub`: no import from `cmd/krci-mcp-server`; no release holds the stub.
- Release: `make changelog NEXT_RELEASE_TAG=X.Y.Z`, commit `CHANGELOG.md`, tag `vX.Y.Z` on that commit. The tag runs `.github/workflows/release.yml` (GoReleaser, version in `GORELEASER_VERSION` of the `Makefile`); GoReleaser writes the release notes.
- `make release-check`: validate `.goreleaser.yaml`. `make release-snapshot`: build all archives into `dist/` without signing or publishing.

## Conventions

- Commit title: `EPMDEDP-<id>: <type>: <description>`, 10 to 85 characters, type one of `feat`, `fix`, `docs`, `style`, `refactor`, `test`, `chore` (`.github/workflows/pr-validation.yml`). Sign off (`git commit -s`).
- Branch names start with the ticket key: `EPMDEDP-<id>-<slug>`.
- `CHANGELOG.md`: git-chglog, config in `.chglog/`, `make changelog`. GitHub release notes: `changelog` groups of `.goreleaser.yaml`, the same as the `cli` repository.
