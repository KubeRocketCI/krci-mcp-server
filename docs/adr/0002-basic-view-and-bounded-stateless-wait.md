# MCP reads the basic view and waits within one request, with no server state

Status: accepted for `view`; draft for `waitSeconds`.

`krci_get_pipeline_run` sends `view=basic` by default. `view` is an AIP-157 view enum (`basic`, `full`) on the existing PipelineRun read route of the KubeRocketCI API; the contract default stays `full`, so the krci CLI and the Portal UI get the answer they get today. The `basic` view is defined in the contract and only gains fields. A model asks for `full` to diagnose.

`krci_get_pipeline_run` waits up to `waitSeconds`: default 110, maximum 3,600; 0 reads once. The server reads `GET /pipelineruns/{name}?view=basic` every 10 seconds, as `krci pipelinerun get --wait` does, sends a progress notification every 30 seconds, retries transient reads until the deadline, and returns the route answer at an end status or at the deadline; an in-progress `status` at the deadline means the run has not ended, with no extra field. The server keeps no state between calls: a resume is a new call with the PipelineRun reference.

## Considered Options

- The MCP server trims the API answer: CLI agents keep the full size, and the tool result is no longer the response body (ADR 0001).
- A `fields` list or a field mask: the model must know and write field names; AIP-157 names the view enum the primary pattern.
- Projection routes per use case (`/pipelineruns/{name}/status`): new routes for data that an existing route holds.
- A separate wait tool: the CLI waits with a flag of `get`; one more tool in a catalog that each turn sends again.
- MCP tasks: go-sdk v1.9.1 has no task support, and the 2026-07-28 tasks extension needs task state on the server until `ttlMs`.
- A long-poll query on the Portal route: holds Portal connections and meets ingress timeouts.

## Consequences

- The contract gains `view` on the PipelineRun read in one minor version. The run list and the Branch routes have no `view`: their items hold no large part. Removing a field from `basic` is a breaking change.
- The MCP default of `view` differs from the contract default; the tool input field keeps the route field name.
- Default 110 seconds stays under the Claude Code move of a call over 2 minutes to a background task and under the Codex tool timeout of 300 seconds. Claude Code has no tool timeout by default. On HTTP the forwarded token is fixed for the request: a wait cannot outlive it.
- MCP tasks are the upgrade path when go-sdk supports them and the task id can derive from the PipelineRun reference.
- A wait longer than one request is the job of the user or the host.
- Sources: https://google.aip.dev/157; MCP specification 2026-07-28, progress and tasks; https://code.claude.com/docs/en/mcp (tool timeouts, auto-background); Codex `codex-rs/codex-mcp/src/rmcp_client.rs` (default tool timeout); go-sdk issue #626 (tasks).
