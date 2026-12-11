# The MCP server is a separate Go program and a client of the Portal REST contract

An AI assistant reaches KubeRocketCI through `krci-mcp-server`: one Go binary with two transports, stdio and Streamable HTTP. It calls only the Portal `/rest/v1` routes, through a Go client generated from a copy of the Portal `openapi.json`, the same contract as the krci CLI. Each call carries the token of the user; the server has no identity of its own toward the Portal. The target state serves local hosts, web and cloud hosts, and in-cluster agents; the first slice ships stdio only.

## Considered Options

- An `/mcp` endpoint inside the Portal server, the GitLab and Jenkins form: every MCP protocol change needs a Portal release; the TypeScript SDK needs zod 4, the Portal is on zod 3; MCP traffic runs in the Portal pod.
- A `krci mcp` subcommand of the CLI: a local process cannot serve in-cluster agents or web hosts, and the release cycle of the MCP surface follows the CLI.
- An MCP endpoint that calls tRPC procedures in process: goes around the REST contract that the CLI and the Portal UI share.
- No MCP surface, the CLI and skills only: a host with no shell cannot run `krci`, and host approval prompts read the MCP tool hints.

## Consequences

- The tools and the CLI are siblings over one contract and share no code. One tool is one REST call and one CLI command. Tool input fields are the request fields with the same names; a tool result is one text block with the response body as compact JSON, with the same fields and values. No `outputSchema` and no `structuredContent` in the first slice: a text block reaches the model in each host, and a strict output schema lets a host reject a result with a new field. A test fails when a tool field is not in the spec copy. The spec copy changes in the CLI and in this repository together.
- stdio input is `KRCI_API_URL`, the base address of the KubeRocketCI API with no `/rest` path, and one token source: `KRCI_TOKEN`, as in the Argo CD, Grafana and Buildkite servers, or `KRCI_TOKEN_FILE`, read before each call, as in the Grafana server. At most one read of the file is in flight: calls that overlap one read share its token, which can predate a rotation of the file, and the first read that starts after it ends takes the rotated token. No token is kept after a read. Both set is a start error. The token is the Keycloak ID token from the Portal, or a Kubernetes ServiceAccount token for a headless host; the MCP specification tells stdio servers to take credentials from the environment. Cluster and default namespace come from `GET /rest/v1/config`.
- No token in a host config file: host snippets refer to `KRCI_TOKEN` or a secret prompt of the host.
- The server accepts protocol revision 2026-07-28 and the older `initialize` handshake: VS Code and Codex send older revisions.
- The HTTP mode forwards the `Authorization` header of each request to the Portal and has no shared token, as the Buildkite and kubernetes-mcp-server passthrough modes do. Its token source reads the forwarded bearer from the context of the call, beside `KRCI_TOKEN` and `KRCI_TOKEN_FILE`; one client serves all requests. The MCP authorization text forbids a server to pass through the token it received; the Portal and kube-apiserver validate the token, and a local audience check, protected resource metadata and OAuth are a later stage. Keycloak resource indicators and Client ID Metadata Documents are experimental in 26.8.
- The server and the Portal are released apart. The additive rule of the REST contract and the rule that clients ignore unknown response fields keep an older server working against a newer Portal.
