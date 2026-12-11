# krci-mcp-server

The MCP server of KubeRocketCI. It exposes KubeRocketCI operations to AI assistants as MCP tools.

- Transport: stdio.
- Each tool is one call of the KubeRocketCI API, with the field names of the API and the `krci` CLI.
- Each call carries the token of the Caller. Kubernetes RBAC and the KubeRocketCI API decide access.

## Toolsets

| Toolset | Tools |
|---|---|
| `pipeline_runs` | `krci_list_pipeline_runs`, `krci_get_pipeline_run`, `krci_get_pipeline_run_logs` |
| `projects` | `krci_start_build` |

## Install

Binary: an archive from [GitHub Releases](https://github.com/KubeRocketCI/krci-mcp-server/releases). `checksums.txt.sig` is the GPG signature of `checksums.txt`.

Go:

```bash
go install github.com/KubeRocketCI/krci-mcp-server/cmd/krci-mcp-server@latest
```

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

## Token

| Host | Token | Renewal |
|---|---|---|
| Interactive | Portal user token: Copy Token | Copy a new token, start the server again |
| Headless | Kubernetes ServiceAccount token | The platform replaces the file of `KRCI_TOKEN_FILE` |

- A realm with a token lifetime of 5 to 15 minutes needs a new token for each session.
- No token in a host config file.

## Results

- Success: one text block, the API response as compact JSON.
- API error: `isError`, the API error object unchanged.
- Error of the server: `isError`, `reason` and `message`, no error code: `token_unavailable`, `api_unreachable`, `api_timeout`, `api_response_invalid`.
- One request for each tool call. Time limit: 45 seconds. No retry.

## Development

| Command | Action |
|---|---|
| `make ci` | Lint, test, build |
| `make test` | Tests with the race detector |
| `make build` | Binary in `dist/` |
| `make generate` | Copy the API contract at `PORTAL_API_VERSION`, generate the client |
| `make verify-spec` | Fail if the contract copy or the generated client is not current |
| `make tool-schemas` | Write the stored tool schemas; run the evaluation set before commit |

- A change of a tool name, description, annotation or input schema fails the build until the stored copy in `internal/mcpserver/testdata/tools/` is updated.
- A tool input field that is not a request field of the API contract fails a test.

## License

Apache License 2.0. See [LICENSE](./LICENSE).
