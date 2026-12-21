# krci-mcp-server

The MCP server of KubeRocketCI. It exposes KubeRocketCI operations to AI assistants as MCP tools.

- Transport: stdio.
- Each tool is one call of the KubeRocketCI API, with the field names of the API and the `krci` CLI.
- Each call carries the token of the Caller. Kubernetes RBAC and the KubeRocketCI API decide access.
- The `sca` and `sonar` toolsets read through the server-wide Dependency-Track and SonarQube credentials of the Portal, with no Kubernetes read: any valid token reads the SCA and SAST results of every Project.
- Minimum Portal: contract version 4.10.0. A Portal with a lower contract version, or with none, gives each tool call `api_version_mismatch` and no tool request.

## Route moves in contract 3.0.0

Tool names stay. Changes of the tools:

- `branch` of `krci_start_build` is now required.
- The result of `krci_stop_pipeline_run` is one outcome object: no `results` list and no `summary`.
- The results of `krci_start_pipeline_run` and `krci_start_build` have no `row`.
- `pipeline` of `krci_start_pipeline_run` and `name` of `krci_stop_pipeline_run` take the name rules of the contract; the server refuses another value with no request.

| Tool | Route |
|---|---|
| `krci_start_pipeline_run` | `POST /v1/pipelineruns` (was `POST /v1/pipelineruns/start`) |
| `krci_start_build` | `POST /v1/projects/{project}/branches/{branch}/builds` (was `POST /v1/pipelineruns/build`) |
| `krci_stop_pipeline_run` | `PATCH /v1/pipelineruns/{name}` with `state: stopped` (was `POST /v1/pipelineruns/stop`) |

## Toolsets

| Toolset | Tools |
|---|---|
| `pipeline_runs` | `krci_list_pipeline_runs`, `krci_get_pipeline_run`, `krci_get_pipeline_run_logs`, `krci_start_pipeline_run`, `krci_rerun_pipeline_run`, `krci_stop_pipeline_run` |
| `projects` | `krci_list_projects`, `krci_get_project`, `krci_list_branches`, `krci_get_branch`, `krci_create_branch`, `krci_start_build` |
| `deployments` | `krci_list_deployments`, `krci_list_environments`, `krci_list_environment_projects`, `krci_start_deploy` |
| `sca` | `krci_get_sca`, `krci_list_sca_findings`, `krci_list_sca_components` |
| `sonar` | `krci_get_sonar_project`, `krci_get_sonar_quality_gate`, `krci_list_sonar_issues` |

- `krci_list_projects` inputs: `namespace`, `type`, `search`, `limit`, `cursor`. Sorted by name; `search` is a part of the name, not case sensitive. `nextCursor` is null on the last page; a page after a cursor can be empty; a cursor is valid only with the same `namespace`, `type` and `search`. An empty first page: no Project of the namespace matches the filters.
- `krci_get_project` inputs: `project`, `namespace`. A wrong name gives `project_not_found`.
- `krci_list_branches` inputs: `project`, `namespace`, `limit`, `cursor`. Sorted by the Git branch name. `nextCursor` is null on the last page; a page after a cursor can be empty; a cursor is valid only with the same `namespace` and `project`. An empty first page: the Project has no Branch. A wrong Project gives `project_not_found`.
- `krci_get_branch` inputs: `project`, `branch`, `namespace`. `branch` is the Git branch name; the server sends each slash as `%2F` and refuses `.` and `..` with no request. Needs a proxy in front of the Portal that passes `%2F` unchanged; through a proxy that decodes it, a Git branch name with a slash gives `NOT_FOUND` with no `reason`. A wrong name gives `branch_not_found`; a Git branch name of two Branches gives `branch_ambiguous`.
- `krci_create_branch` inputs: `project`, `name`, `fromCommit`, `buildPipeline`, `reviewPipeline`, `namespace`. `project` and `name` are required. `name` is the Git branch name, 1 to 253 characters, each slash as it is; `fromCommit` is a Git branch name or a full commit hash, default the Git branch of the default Branch; `buildPipeline` and `reviewPipeline` take the Pipeline name rule of the contract, default from the default Branch. Set the three optional fields only when the user names them. The result is the Branch object of `krci_get_branch`. The call does not wait and the server does not poll. The result is the state at the create, not the final state; `available` can be false. Read the Branch with `krci_get_branch` before you report it available, and again while `available` is false and `status` is not `failed`. The API does not check `fromCommit` or a Pipeline name: a `fromCommit` that does not resolve gives a Branch whose `status` becomes `failed` later, with the reason in `message`. A Git branch that exists in the Git repository and has no Branch in the Project is onboarded: the call gives 201. A name of a Branch of the Project gives `branch_exists`; a wrong Project gives `project_not_found`. After a timeout or a 5xx error the Branch can exist: read it before a second create. Not read only, not destructive, not idempotent.
- `krci_list_deployments` inputs: `namespace`, `limit`, `cursor`. Sorted by name; an item has its Projects and its Environment names by order, then by name. `nextCursor` is null on the last page; a page after a cursor can be empty; a cursor is valid only with the same `namespace`. An empty first page: the namespace has no Deployment.
- `krci_list_environments` inputs: `deployment`, `namespace`, `limit`, `cursor`. Sorted by order, then by name; `namespace` and `cluster` of an Environment are the deploy target, not the namespace of the request. `nextCursor` is null on the last page; a page after a cursor can be empty; a cursor is valid only with the same `namespace` and `deployment`. An empty first page: the Deployment has no Environment. A wrong Deployment gives `deployment_not_found`.
- `krci_list_environment_projects` inputs: `deployment`, `environment`, `namespace`; `deployment` and `environment` are required. The deployed state of one Environment, as the route answers it: one row for each Project of the Deployment, by name, with `deployedVersion`, `health` and `sync` of the Argo CD application, `customValues`, `imageDigest`, `versionSource` (null when the source cannot be determined), `latestVersion` and `stableVersion`. `environment` is 1 to 253 characters; the server refuses `.` and `..` with no request. `deployedVersion` is the Version that Argo CD is told to run, not proof that the workload runs it. `deployed` false: the Project was never deployed, and its `deployedVersion` is null. The Versions to deploy are `latestVersion` and `stableVersion`. Verify a deploy: wait for an end status of the Deploy run with `krci_get_pipeline_run` and `waitSeconds`; when it is `Succeeded`, read the deployed state once; when a Project is `Progressing` or `OutOfSync`, read again later. The deploy is good when the run is `Succeeded` and every Project is `Healthy` and `Synced` at the requested Version. A wrong Deployment gives `deployment_not_found`; a wrong Environment gives `environment_not_found`.
- `krci_start_deploy` inputs: `deployment`, `environment`, `versions`, `dryRun`, `namespace`; `deployment`, `environment` and `versions` are required. Route `POST /v1/deployments/{deployment}/environments/{environment}/deploys`, in contract 4.10.0. `versions` has one item for each Project of the Deployment, each with `project`, `version` and an optional `customValues`; an omitted `customValues` keeps the current value. There is no `latest` or `stable` keyword: take the Version from `latestVersion` or `stableVersion` of `krci_list_environment_projects`. `environment` is 1 to 253 characters; the server refuses `.` and `..` with no request. With `dryRun` true the result is `kind` `dryRun` with the manifest and no run exists; otherwise it is `kind` `created` with `pipelineRun`, which has `autoDeploy` false and the requested `versions`. Follow the run with `krci_get_pipeline_run` and `waitSeconds`, and verify the deploy as under `krci_list_environment_projects`. A Portal refusal passes unchanged: `deploy_in_progress` names the running Deploy run or Clean run of the Environment; `version_not_found`, `project_version_missing` and `project_not_in_deployment` name the Project. After a timeout or a 5xx error the Deploy run can exist: list the PipelineRuns with `krci_list_pipeline_runs`, the Deployment, the Environment and the type Deploy, before a second deploy. Not read only, destructive, not idempotent.
- `krci_get_pipeline_run` and `krci_list_pipeline_runs` pass `rerunOf` of the PipelineRun: the name of the Source run of a Rerun, or null. A list item of an archived PipelineRun has `rerunOf` only when the Tekton Results watcher of the cluster stores the label `dashboard.tekton.dev/rerunOf` with `-summary_labels`; otherwise it is null for a Rerun too, and the read gives the value. Source: `packages/shared/src/models/tektonResults/adapters.ts` of `krci-portal` at `6c5998eb`, lines 268 to 280.
- `krci_get_pipeline_run` and `krci_get_pipeline_run_logs`: `name` takes the PipelineRun name rule of the contract, lowercase letters, digits, dashes and dots, at most 253 characters. The server refuses another name, `.` and `..` among them, with no request.
- `krci_get_pipeline_run` inputs: `name`, `namespace`, `view`, `waitSeconds`. `view` is `basic` or `full`; with no `view` the request carries `basic`, while the contract default is `full`. `basic` holds the identity, the Git facts, `status`, `message`, the times, `gitTag`, `rerunOf`, `portalUrl` and `failureCause`; `full` adds `tasks` with their Steps, `results`, `sourceBranch`, `changeUrl`, `author`, `pipeline`, `autoDeploy`, `versions` and `origin`. `autoDeploy` is true for an AutoDeploy run, which the platform starts after a Build run; a Rerun of it keeps the flag. `versions` are the Versions that a Deploy run requests, with `customValues` null for an AutoDeploy run; it is null for another run. The Task names of a run, other than the failed Task in `failureCause`, come with `full` only. `failureCause` is in both views when the run failed. The result is the answer of the route, unchanged.
- `krci_get_pipeline_run` waits within one call: `waitSeconds` is 0 to 3600, default 110; 0 reads once. The server reads the PipelineRun with the `view` of the call every 10 seconds, as `krci pipelinerun get --wait`, and returns at once at an end status. A read with the HTTP status 429, 502, 503 or 504, or `api_timeout`, is read again until the end of the wait; any other error, 401 and 403 among them, returns at once. At the end of the wait the result is the last answer of the route, unchanged, or the last error when no read succeeded; an in-progress `status` means the run has not ended, and a new call with the same PipelineRun reference resumes. With a progress token in the request, a progress notification every 30 seconds. The server keeps no state between calls (ADR 0002). A read that starts before the end of the wait keeps the time limit of a call, so a call can last up to that limit longer than `waitSeconds`. Limits: Codex ends a tool call after 300 seconds by default (`codex-rs/codex-mcp/src/rmcp_client.rs` of Codex, the source of ADR 0002); on an HTTP transport the forwarded token is fixed for the request, so a wait cannot outlive it. This server serves stdio only.
- `krci_start_build` inputs: `project`, `branch`, `namespace`, `params`. `project` and `branch` are required; no default Branch exists. The result has no `row`. `project` takes the PipelineRun name rule of the contract: lowercase letters, digits, dashes and dots, at most 253 characters; the server refuses another name with no request. `branch` is the Git branch name; the server sends it in the URL path with each slash as `%2F`. Needs a proxy in front of the Portal that passes `%2F` unchanged. The default Branch of a Project is `defaultBranch` of `krci_get_project`. A Branch whose `available` is false gives `branch_not_ready` (its status is not `created`) or `branch_stale` (the codebase operator did not find the Git branch at its last check).
- `krci_start_pipeline_run` inputs: `pipeline`, `namespace`, `params`. `pipeline` takes lowercase letters, digits and dashes, at most 253 characters. The result has no `row`. The Pipeline runs with its default values plus `params`; the API sets no Git, Project or Branch value. The new PipelineRun has no Project and no Branch: read it by its PipelineRun reference.
- `krci_rerun_pipeline_run` inputs: `name`, `namespace`, `params`, `dryRun`; `name`, the Source run, is required and takes the PipelineRun name rule of the contract. Route `POST /v1/pipelineruns/{name}/reruns`, in contract 4.6.0. The Rerun copies the Source run and changes only the named `params`, text values that the user names. With `dryRun` true the result is `kind` `dryRun` with the manifest and no run exists; otherwise it is `kind` `created` with `pipelineRun`, whose `rerunOf` is the Source run. Follow the new run with `krci_get_pipeline_run`. A Portal refusal passes unchanged: `build_in_progress` and `deploy_in_progress` name the running run; `rerun_superseded` names the newer run; `managed_param_override` and `param_not_declared` name the param; a Build run of a Branch that is not ready or is stale gives `branch_not_ready` or `branch_stale`. A GitLab Build or Review run builds the same commit; a GitHub run and a Build run that the Portal started build the current head of the Branch; Gerrit and Bitbucket are not confirmed. After a timeout or a 5xx error the Rerun can exist: list the PipelineRuns with `krci_list_pipeline_runs` and look for `rerunOf` equal to the Source run before a second call. For a Review run, suggest `/recheck` first. Not read only, destructive, not idempotent.
- `krci_stop_pipeline_run` inputs: `name`, `namespace`. `name` takes lowercase letters, digits, dashes and dots, at most 253 characters. One PipelineRun for each call; the result is one outcome object, with no `results` list and no `summary`. The outcome is a result, not an error: `stopping`; `skipped` with the reason `already_done`, `already_stopping` or `not_found`; `failed` with the reason `forbidden` or `error`.
- `krci_get_sca` inputs: `project`, `branch`; both required, no default Branch. The SCA overview of the Branch from Dependency-Track: the status `OK` or `NONE`, the Dependency-Track project and the counts of SCA findings by severity. `project` and `branch` are the name and the version of the Dependency-Track project. `NONE` is a result: Dependency-Track has no project for that Project and Branch; the route does not check that the Project exists. `branch` is the Git branch name; the server sends each slash as `%2F` and refuses `.` and `..` with no request. No `namespace`: the route reads no Kubernetes resource. Without a configured Dependency-Track the API gives `SERVICE_UNAVAILABLE`.
- `krci_list_sca_findings` inputs: `project`, `branch`, `suppressed`, `source`, `severity`; `project` and `branch` as in `krci_get_sca`, both required. The SCA findings of the Branch from Dependency-Track, most severe first, with the full answer of the route: the status, `items` and `truncated`. Not paged: at most 1000 items, `truncated` when more exist; `severity` applies before the limit. An item is the full Dependency-Track record with the advisory text, so a long list is large: narrow it with `severity`. Suppressed SCA findings are left out unless `suppressed` is true. `source` is the vulnerability source, for example `NVD`. `severity` is the exact comma list `CRITICAL`, `HIGH`, `MEDIUM`, `LOW`, `INFO`, `UNASSIGNED`, not "this level and above" as in the `krci` CLI. `NONE` is a result, as in `krci_get_sca`. No `namespace`.
- `krci_list_sca_components` inputs: `project`, `branch`, `pageNumber`, `pageSize`, `onlyOutdated`, `onlyDirect`, `severity`; `project` and `branch` as in `krci_get_sca`, both required. The SCA components of the Branch from Dependency-Track, with the full answer of the route: the status, `items`, `totalCount` and `truncated`. Paged by `pageNumber` (from 1, default 1) and `pageSize` (default 25, at most 100). An item is the full Dependency-Track record, so a long page is large: narrow it with `severity` and a small `pageSize`. `repositoryMeta.latestVersion` of a component is the version to upgrade to. With `severity` the route reads at most 5000 components and sets `truncated`. `severity` as in `krci_list_sca_findings`. No `namespace`.
- `krci_get_sonar_project` inputs: `projectKey`, `branch`, `pullRequest`. The SAST project of SonarQube with its measures and `qualityGateStatus`; `qualityGateStatus` is absent when the measures hold no status of the SAST quality gate. The KubeRocketCI pipelines use the Project name as `projectKey`, the Git branch name as `branch` of a Build run, and the change number as `pullRequest` of a Review run; with neither, the main branch of the SonarQube project. The server refuses `branch` together with `pullRequest` with no request. The server sends `projectKey` as one path segment and refuses an empty value, `.` and `..` with no request. A key or an analysis that SonarQube does not know gives `NOT_FOUND` with no `reason`. Without a configured SonarQube, or with SonarQube unreachable, the API gives `SERVICE_UNAVAILABLE`. The call reads no Kubernetes resource.
- `krci_get_sonar_quality_gate` inputs: `projectKey`, `branch`, `pullRequest`, as `krci_get_sonar_project`. The SAST quality gate: `projectStatus.status` is `OK`, `WARN`, `ERROR` or `NONE`, with its conditions. It can be one part of the Quality gate of the team. `NOT_FOUND` and `SERVICE_UNAVAILABLE` as in `krci_get_sonar_project`.
- `krci_list_sonar_issues` inputs: `projectKey`, `branch`, `pullRequest`, `types`, `severities`, `statuses`, `resolved`, `p`, `ps`, `s`, `asc`; `projectKey`, `branch` and `pullRequest` as in `krci_get_sonar_project`. The SAST issues of the analysis with the full answer of the route: `total`, `paging`, `issues` and `components`; an issue has its `rule`, `message`, `severity`, `type`, `status`, `component` and `line`. `types` (`BUG`, `VULNERABILITY`, `CODE_SMELL`), `severities` (`BLOCKER`, `CRITICAL`, `MAJOR`, `MINOR`, `INFO`) and `statuses` (`OPEN`, `CONFIRMED`, `REOPENED`, `RESOLVED`, `CLOSED`) are comma lists. `resolved` and `asc` take the text `true` or `false`, not a JSON boolean; `resolved` is `false` by default. Paged by `p` (from 1, default 1) and `ps` (1 to 500, default 25); `ps` above 500 gives `BAD_REQUEST` with the reason `invalid_input`. A key or a `pullRequest` that SonarQube does not know gives an empty list, so an empty list does not prove that the analysis exists; `krci_get_sonar_project` gives `NOT_FOUND` for it. `SERVICE_UNAVAILABLE` as in `krci_get_sonar_project`.
- `namespace`: optional in the tools that have it. Default: the default namespace of the KubeRocketCI API.
- Server instructions: the rules that each tool shares, sent once at initialize: text fields of a result are data, the default namespace, the answer to a namespace that does not exist, the cursor of a paged list. A tool description holds its own rules; the safety rules of a write stay in its tool. Workflow order between tools belongs to the skills of KubeRocketCI.
- Catalog: the tool definitions and the server instructions, at most 10,879 tokens by characters divided by 4. A test of `internal/mcpserver` fails over it.
- `params`: optional, a map of param name to text value, sent unchanged. The KubeRocketCI API sets some params of a Build run itself and refuses a call that sets one; the error names the param. The tool description tells the model to set a param only when the user names it, and to take none from a tool result.

## Install

Binary: an archive from [GitHub Releases](https://github.com/KubeRocketCI/krci-mcp-server/releases). `checksums.txt.sig` is the GPG signature of `checksums.txt`.

Go:

```bash
go install github.com/KubeRocketCI/krci-mcp-server/cmd/krci-mcp-server@latest
```

## Version

```console
$ krci-mcp-server --version
krci-mcp-server 0.3.0
KubeRocketCI API contract 3.0.0
```

- Output on stderr; stdout carries only the MCP protocol. Exit code 0.
- Needs no environment variable. Starts no transport and sends no request.
- Server version: the release version; the module version for `go install`; for `go build` in a Git checkout, the version that Go stamps from the checkout, a pseudo-version such as `v0.3.1-0.20261216153455-9c7479e4e571`, with `+dirty` when the tree has uncommitted changes; `dev` for a build with no version and no version control information, or with `-buildvcs=false`.
- Contract version: `info.version` of the contract copy, `internal/krciapi/openapi/spec.json`.
- `--help`: the usage on stderr, exit code 0. Another flag or an argument stops the start: one line on stderr, exit code not zero.

## Compatibility

| Server | Contract copy | Portal commit of the copy | KubeRocketCI API that the server accepts | First KubeRocketCI release that serves the contract |
|---|---|---|---|---|
| v0.3.0 | 3.0.0 | `14bbcb8` | Contract 3.0.0 or a newer 3.x | None yet |
| v0.2.0 | 2.6.0 | `87a3a7e` | Contract 2.6.0 or a newer 2.x | None yet |
| v0.1.0 | 1.3.0 | `28f8c9a` | No contract version check; the routes of contract 1.3.0 | None yet |

- Sources: the release tags, `CHANGELOG.md`, `PORTAL_API_VERSION` of the `Makefile` at each tag; `RELEASES.md` and `deploy-templates/Chart.yaml` of `edp-install`; the tags of `krci-portal`.
- The three Portal commits are on `main` of `krci-portal` after its tag `v0.10.0`, in no Portal release.
- KubeRocketCI 3.16.1, the latest release, ships Portal 0.10.0: contract 1.0.0, no `contractVersion` in `GET /rest/v1/config`, no `/v1/pipelineruns/{name}` routes. v0.2.0 and v0.3.0 give each tool call `api_version_mismatch` against it.
- Rule from v0.2.0 on: the same major version and the same or a newer minor version. The patch version is not compared.

## Configuration

| Variable | Value |
|---|---|
| `KRCI_API_URL` | Base address of the KubeRocketCI API, with no `/rest` path. `https`, or `http` of a loopback host. |
| `KRCI_TOKEN` | Token of the Caller. |
| `KRCI_TOKEN_FILE` | File with the token of the Caller. Read before each call. |

- Set `KRCI_API_URL` and exactly one of `KRCI_TOKEN` and `KRCI_TOKEN_FILE`.
- A configuration that can never work stops the start: one line on stderr, exit code not zero.
- An expired token, a missing token file or an API that does not answer does not stop the start: each tool call returns the error.
- The token goes only to the origin of `KRCI_API_URL`. No log, tool result or error text holds it.

## Connect a host

The Portal dialog "Connect an AI assistant" gives the Claude Code, VS Code and Codex snippets with the address of the Portal. No snippet holds a token value: the host reads `KRCI_TOKEN` from its environment, or the server reads the token file that `KRCI_TOKEN_FILE` names. Replace the address with the address of your Portal.

Claude Code, `.mcp.json`:

```json
{
  "mcpServers": {
    "krci": {
      "type": "stdio",
      "command": "krci-mcp-server",
      "env": {
        "KRCI_API_URL": "https://portal.example.com",
        "KRCI_TOKEN": "${KRCI_TOKEN}"
      }
    }
  }
}
```

<details>
<summary>VS Code, <code>.vscode/mcp.json</code></summary>

```json
{
  "servers": {
    "krci": {
      "type": "stdio",
      "command": "krci-mcp-server",
      "env": {
        "KRCI_API_URL": "https://portal.example.com",
        "KRCI_TOKEN": "${env:KRCI_TOKEN}"
      }
    }
  }
}
```

</details>

<details>
<summary>Codex, <code>~/.codex/config.toml</code></summary>

```toml
[mcp_servers.krci]
command = "krci-mcp-server"
env_vars = ["KRCI_TOKEN"]

[mcp_servers.krci.env]
KRCI_API_URL = "https://portal.example.com"
```

</details>

<details>
<summary>Cursor, <code>.cursor/mcp.json</code> or <code>~/.cursor/mcp.json</code></summary>

```json
{
  "mcpServers": {
    "krci": {
      "type": "stdio",
      "command": "krci-mcp-server",
      "env": {
        "KRCI_API_URL": "https://portal.example.com",
        "KRCI_TOKEN": "${env:KRCI_TOKEN}"
      }
    }
  }
}
```

- The two file places, the `type`, `command` and `env` keys and the `${env:NAME}` form, resolved in `command`, `args`, `env`, `url` and `headers`: <https://cursor.com/docs/mcp>.
- Start Cursor from the shell that sets `KRCI_TOKEN`. Whether Cursor started from the desktop reads the variables of a login shell: not confirmed.

</details>

<details>
<summary>Claude Desktop, <code>claude_desktop_config.json</code></summary>

```json
{
  "mcpServers": {
    "krci": {
      "command": "/absolute/path/to/krci-mcp-server",
      "env": {
        "KRCI_API_URL": "https://portal.example.com",
        "KRCI_TOKEN_FILE": "/absolute/path/to/krci-token"
      }
    }
  }
}
```

- Claude Desktop does not pass `KRCI_TOKEN` of a shell: a stdio server gets only a limited, platform-dependent set of environment variables, plus the `env` of its entry: <https://modelcontextprotocol.io/docs/2026-07-28/tools/debugging>, Environment variables.
- The token goes to a file: Copy Token in the Portal, write the token to the file, make the file readable only by you. A new token in the file needs no restart: the server reads the file before each call.
- `command` is an absolute path: `PATH` can be one of the variables that Claude Desktop does not pass. Whether Claude Desktop expands `~` or a variable in `command` or `env`: not confirmed.
- File place, macOS `~/Library/Application Support/Claude/claude_desktop_config.json`, Windows `%APPDATA%\Claude\claude_desktop_config.json`: <https://modelcontextprotocol.io/docs/2026-07-28/develop/build-server>, Testing your server with Claude for Desktop.

</details>

Start of a session, host that reads `KRCI_TOKEN`:

1. In the Portal: Copy Token.
1. In the shell that starts the host: `export KRCI_TOKEN=<token>`.
1. Start the host from that shell.

## Token

| Host | Token | Source | Renewal |
|---|---|---|---|
| Interactive | Portal user token: Copy Token | `KRCI_TOKEN` | Copy a new token, set `KRCI_TOKEN`, start the host again |
| Interactive, no shell environment (Claude Desktop) | Portal user token: Copy Token | `KRCI_TOKEN_FILE` | Copy a new token, write it to the file |
| Headless (CI job, in-cluster agent) | Kubernetes ServiceAccount token | `KRCI_TOKEN_FILE` | The platform replaces the file |

### Renewal for an interactive host

- The server reads `KRCI_TOKEN` one time, at its start. It does not renew the token and has no browser login.
- An expired token gives each tool call the error `unauthenticated` with the renewal instruction. A second call with the same token fails.
- Renew: Copy Token in the Portal, set `KRCI_TOKEN`, start the host again.
- The token lifetime is a setting of the Keycloak realm. The Portal shows the expiry time next to Copy Token.
- Limit: a realm with a token lifetime of 5 to 15 minutes needs a new token for each session, and a session ends with the token.

### Headless host

- Set `KRCI_TOKEN_FILE` to the file of a Kubernetes ServiceAccount token, for example a projected token volume. Do not set `KRCI_TOKEN`.
- The server reads the file before each call, with the whitespace at the two ends removed. A replaced file needs no restart.
- An empty file or a file that cannot be read gives the tool error `token_unavailable`; the server sends no request.
- Rights of the ServiceAccount in the namespace for the sixteen tools of the toolsets `pipeline_runs`, `projects` and `deployments`; the toolsets `sca` and `sonar` need none:

| API group | Resource | Verbs |
|---|---|---|
| `tekton.dev` | `pipelineruns` | `get`, `list`, `create`, `patch` |
| `tekton.dev` | `taskruns` | `list` |
| `tekton.dev` | `pipelines` | `get` |
| `triggers.tekton.dev` | `triggertemplates` | `get` |
| `v2.edp.epam.com` | `codebases` | `get`, `list` |
| `v2.edp.epam.com` | `codebasebranches` | `get`, `list`, `create` |
| `v2.edp.epam.com` | `codebaseimagestreams` | `get` |
| `v2.edp.epam.com` | `gitservers` | `get` |
| `v2.edp.epam.com` | `cdpipelines` | `get`, `list` |
| `v2.edp.epam.com` | `stages` | `list` |
| `v2.edp.epam.com` | `quicklinks` | `get` |
| `argoproj.io` | `applications` | `list` |

- A missing right on PipelineRuns, TaskRuns, Projects, Deployments (`cdpipelines`) or Environments (`stages`), on TriggerTemplates in `krci_list_environments`, on Applications, QuickLinks, Versions (`codebaseimagestreams`) or Branches in `krci_list_environment_projects`, or on Branches (`codebasebranches`) in `krci_list_branches`, `krci_get_branch` and `krci_create_branch`, gives the error `permission_denied` with the namespace and the verb. A missing right on a different resource gives `FORBIDDEN` with no `reason`.

Pod of the headless host:

```yaml
env:
  - name: KRCI_API_URL
    value: https://portal.example.com
  - name: KRCI_TOKEN_FILE
    value: /var/run/secrets/tokens/krci-token
volumeMounts:
  - name: krci-token
    mountPath: /var/run/secrets/tokens
volumes:
  - name: krci-token
    projected:
      sources:
        - serviceAccountToken:
            path: krci-token
            expirationSeconds: 3600
```

## Results

- Success: one text block, the API response as compact JSON.
- API error: `isError`, the API error object unchanged.
- Input that fails the tool input schema: `isError`, the validation text of the MCP SDK with the path of the field, no `reason`, no request.
- Error of the server: `isError`, `reason` and `message`, no error code: `token_unavailable`, `api_unreachable`, `api_timeout`, `api_response_invalid`, `api_version_mismatch`.
- One tool request for each tool call; the contract version read can precede it. Time limit: 45 seconds, for the read and the tool request together. No retry.
- Contract version read: `contractVersion` of `GET /rest/v1/config`, before a tool request when no match is kept. A match is kept 5 minutes; a mismatch or a failed read is not kept. Calls that start together with no kept match each send a read: N such calls send N reads.
- Contract version of the server: `info.version` of `internal/krciapi/openapi/spec.json`. A match: the same major version and the same or a newer minor version; the patch version is not compared. A KubeRocketCI API of another major version, of the same major version and an older minor version, with no `contractVersion`, or with a `contractVersion` that is not major.minor.patch gives the tool call `api_version_mismatch` and no tool request. The message names the version of the server, the version of the API when it is major.minor.patch, and the action: update the KubeRocketCI Portal (older major or minor version, or no version), update the MCP server (newer major version), or bring the two to a matching contract version (a version that is not major.minor.patch). A failed read gives its error: the API error object, or an error of the server.

## Development

| Command | Action |
|---|---|
| `make ci` | Lint, test, build |
| `make test` | Tests with the race detector; needs `bash` and `jq` |
| `make build` | Binary in `dist/` |
| `make generate` | Copy the API contract at `PORTAL_API_VERSION`, generate the client |
| `make verify-spec` | Fail if the contract copy or the generated client is not current |
| `make tool-schemas` | Write the stored tool schemas; run `make eval` before commit |
| `make eval` | Run the evaluation set on Sonnet 5.5 and Haiku 5.5; write `evals/results.json`; fail a case over its token budget on both models |
| `make eval-budgets` | Set the token budgets in `evals/budgets.json` from `evals/results.json` |
| `make build-stub` | Stub of the KubeRocketCI API in `dist/`; no release holds it |

- A change of a tool name, description, annotation or input schema fails the build until the stored copy in `internal/mcpserver/testdata/tools/` is updated.
- A tool input field that is not a request field of the API contract fails a test, and so does a field whose type, values, `pattern`, `minLength` or `maxLength` differ from the request field.
- Tool names, descriptions and input schemas change only with a pass of the evaluation set: [evals/README.md](./evals/README.md).
- The tests of the tools and the evaluation set use the fixed files in `internal/apistub/fixtures/`. A file that is not an answer of its call in the API contract fails a test.

## License

Apache License 2.0. See [LICENSE](./LICENSE).
