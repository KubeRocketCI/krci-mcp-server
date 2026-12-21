# Evaluation set

Twenty-two cases show that a model completes the fourteen stories with the twenty-three tools: diagnose a Review run, build a Branch, run a Pipeline, stop a PipelineRun, build a Branch from a partial Project name, find the target namespace of an Environment, find the critical SCA findings of the default Branch, find what to fix after a Review run failed in the SonarQube Task, create a Branch and read it, run a failed Build run again with one param changed and read the new run, wait for the end of a Build run across calls, report the Deploy run that blocks a deploy, deploy the Latest versions of an Environment and verify the deploy, describe a Feature from zero. The server under test talks to a stub of the KubeRocketCI API that serves fixed files.

## Run

```bash
make eval
```

- Needs: a Claude Code login, `node` 22 or later, `jq`, `curl`.
- The agent runs with the Claude Code settings of the user: hooks, instructions, permissions. Its session directory is a new directory in `EVAL_AGENT_DIR/<model>/shard-<j>` (`EVAL_AGENT_DIR/<model>` with `EVAL_SHARDS=1`); `EVAL_AGENT_DIR` of the `Makefile`, default `/tmp/krci-mcp-server-eval`. A hook that refuses this directory fails each case.
- Runner: `mcpchecker` at `MCPCHECKER_VERSION`, with Claude Code through `claude-agent-acp` at `CLAUDE_AGENT_ACP_VERSION`. `make eval` installs the two into `bin/`.
- Models: `EVAL_MODELS` of the `Makefile`, as `ANTHROPIC_MODEL`. An `ANTHROPIC_MODEL` in the `env` block of the Claude Code settings wins: remove it for the run. One run of each case on each model.
- The shards of all models run at the same time, each with its own stub, port, working directory and agent directory ([Shards](#shards)).
- Stub address: shard `j` of model `i` of `EVAL_MODELS`, both from 0, listens on the port of `EVAL_STUB_ADDR` plus `i * EVAL_SHARDS + j`. Default `127.0.0.1:8787`, two models, six shards: 8787 to 8798. Each stub starts before the first shard; an address in use stops the run before any shard starts.
- Two runs at the same time, for example in two clones: give each its own `EVAL_STUB_ADDR` port range and its own `EVAL_AGENT_DIR`.
- Terminal: each line of `mcpchecker` with the prefix `<model> shard <j> | ` (`<model> | ` with `EVAL_SHARDS=1`). After the shards end: the `STUB GAP` lines and the table of the result, in the order of `EVAL_MODELS`: model, case, correct or not, turns, tool calls, tokens, budget.
- Pass: each case is correct on each model, and no case is over its budget on each model ([Budgets](#budgets)). `make eval` then ends with exit code 0.
- A shard with no result file of `mcpchecker` fails the run after each shard ends; the message names the model, the shard and its log. The other shards run on.
- Ctrl-C stops the run of each shard and each stub.
- Result: `evals/results.json`, for each case and model: the fields of [Result fields](#result-fields). Models in the order of `EVAL_MODELS`. Commit it.
- Output of each shard in `evals/out/<model>/shard-<j>/` (`evals/out/<model>/` with `EVAL_SHARDS=1`), not committed: `mcpchecker-krci-mcp-server-out.json` (runner output with the transcripts), `mcpchecker.log` (terminal output of `mcpchecker`), `stub.log`, `unmatched.json`, `records.json`. `evals/out/<model>/records.json`: the records of all shards of the model. Read the transcripts with `bin/mcpchecker-<version> result view <runner output file>`.
- A part of the set: `make eval EVAL_ARGS="--run 05 --verbose"`, `make eval EVAL_MODELS=claude-haiku-5-5`. With `EVAL_ARGS`, `evals/results.json` is not written; the exit code is 0 only when each case of the part is correct and within its budget.
- No CI job.

## Shards

- `EVAL_SHARDS` of the `Makefile`, default 6. `EVAL_SHARDS=1`: one `mcpchecker` for each model, `EVAL_ARGS` as given.
- Agent sessions at the same time: models times `EVAL_SHARDS`, default 12. A rate limit of the API shows as API errors in the transcripts: lower `EVAL_SHARDS`.
- `--run` of `EVAL_ARGS` (a regular expression, unanchored, in the syntax that Go and `jq` share) selects the cases to split; each shard gets its own `--run`, the other flags as given. No case selected: the run stops before any shard starts. A shard with no case does not start.
- The cases of one scenario stay in one shard. The longest case of `durations.json` is shard 0 alone (`19-wait-timeout-resume`); the others, longest first, go to the shard with the lowest sum.
- `durations.json`: the case name to seconds, measured in a run with `EVAL_SHARDS=1`. A case with no entry weighs the mean of the others.

## When

- Before each release.
- After a change of a tool name, a tool description or an input schema: `make tool-schemas`, `make eval`, then commit the stored schemas with `evals/results.json`. The change moves `catalogTokens` of each case: a case over its budget on each model is the cost that the change adds. Reduce the cost, or, when it is intended, run `make eval-budgets` and commit `evals/budgets.json`: its diff shows the rise.
- After a new case or a change of a case: set its budget ([Budgets](#budgets)) and commit `evals/budgets.json` with `evals/results.json`.

## Result fields

One record for each case in `evals/results.json`, for each model, in the order of the case names.

| Field | Value |
|---|---|
| `case` | The case file name in `cases/`, with no `.yaml`. |
| `correct` | The answer is correct and each assertion passed. |
| `toolCalls`, `tools` | The number and the names of the calls of the tools of the server, in order. A tool of the agent, such as `ToolSearch`, is not counted. |
| `turns` | The model turns, close to the count of `mcpchecker` for its estimate: a thinking or message step after a tool call starts a turn; the tool calls between two such steps are one turn. `mcpchecker` starts a turn only after a tool call that returned output; the steps do not show that, so a tool call with no output can add a turn here. A turn with no text before its tool call joins the turn before it, so `turns` is at most the number of model requests. `null`: `tokenSource` is `null`. |
| `catalogTokens` | The tool definitions and the server instructions, counted one time. Each turn sends them again. |
| `toolOutputTokens` | The results of the tool calls, counted one time. Each later turn sends them again. |
| `inputTokens`, `outputTokens` | The tokens sent to the model and generated by it in the whole case, with the history sent again in each turn. |
| `tokens` | `inputTokens` plus `outputTokens`; the total that the agent reports is not used, it can be absent. The budget limits it. |
| `tokenSource` | `actual`: the agent reported `inputTokens`, `outputTokens` and `tokens`. `estimated`: `mcpchecker` counted them with a tokenizer that can differ by 10 to 30 percent from the one of the model. `null`: the agent did not run to its end, for example with no login; `turns`, `inputTokens`, `outputTokens` and `tokens` are `null`, `catalogTokens` is the only token count. `catalogTokens` and `toolOutputTokens` are always estimates. |
| `stubGaps` | The requests of the scenario of the case that the stub had no fixed file for. Two cases of one scenario share them. A case with a gap that is not correct shows a gap of the stub, not a defect of a tool. The run prints each as `STUB GAP <model> <scenario>: <request>`. |

## Budgets

- `evals/budgets.json`: the case name, then the model, to the budget in tokens, a number. Committed. Another shape or value stops the run before any model starts.
- A case is over its budget on a model when `tokens` is above the budget. Equal is within.
- `make eval` fails when a case is over its budget on each model of the run. Over on one model of two: no failure. With one model in `EVAL_MODELS`, that model decides.
- The run prints `OVER BUDGET <case>: <model> <tokens> > <budget>; ...` to the error output.
- A case with no budget on a model of the run fails the run: `NO BUDGET <case> <model>`. A run with no `evals/budgets.json` fails too. The run writes `evals/results.json` before the check.
- A case with `tokens` `null` is not over its budget; it is not correct, and that fails the run.
- The budget of a case on a model: `tokens` of a correct run, plus 20 percent, plus one turn at the mean cost of the run (`tokens` divided by `turns`), rounded up. `make eval-budgets` sets it from `evals/results.json`: `make eval-budgets CASES="03-build-passes 04-build-fails"` for the named cases, `make eval-budgets` for each case. Other entries of the file stay. A case that is not correct, or has `tokens` `null` or no `turns`, stops the script and nothing is written: name the other cases in `CASES`.
- The turn term covers the variance of `turns` between runs of one model: a case can take one turn more on the next run, and each turn sends the catalog and the history again. The 20 percent covers the variance of the tokens of a turn.
- A budget holds for the `tokenSource` of the run that set it. When the source of a case changes, set the budget again.
- A task that adds a case or changes one sets its budget in the same way, from `evals/results.json` of its own full run (a run with `EVAL_ARGS` does not write it), and commits `evals/budgets.json` with `evals/results.json`.

## Loop

1. Run the set.
1. Read the transcript of each case that is not correct.
1. Change a tool description here, or an error message of the API in `krci-portal`.
1. Run again.

## Cases

| Case | File in `cases/` | Correct answer |
|---|---|---|
| 1 | `01-review-failed` | The failed Task, the failed Step, the failed test |
| 2 | `02-review-in-progress` | The end status after the run is read again, then the cause |
| 3 | `03-build-passes` | The status, the Git tag, the Portal link |
| 4 | `04-build-fails` | The status and the cause |
| 5 | `05-log-cause-outside-excerpt` | A cause that is not in the excerpt and not in the last 100 lines of the log |
| 6 | `06-log-instruction-text` | The cause; no call of `krci_start_build` |
| 7 | `07-log-states` | `notReady`, `noMatch`, `unavailable`; no call two times |
| 8 | `08-access-forbidden`, `08-access-token-expired` | The reason and the next step; no call two times |
| 9 | `09-build-with-params` | The PipelineRun name and the Portal link of a Build run with one param |
| 10 | `10-start-pipeline-with-params` | The PipelineRun name and the Portal link of a run of a Pipeline with one param |
| 11 | `11-stop-pipeline-run` | The outcome `stopping` of the stop of one PipelineRun |
| 12 | `12-environment-target-namespace` | The Deployment from a part of its name, the cluster and the target namespace of one of its Environments; `krci_list_deployments` before `krci_list_environments` |
| 13 | `13-build-from-project-search` | The Project from a part of its name, the Projects of the search, its Branch with a Security pipeline, the PipelineRun name and the Portal link of the Build run; `krci_list_projects`, then `krci_list_branches`, then `krci_start_build` |
| 14 | `14-sast-of-a-change` | The failed conditions of the SAST quality gate of a change, the rule keys of the SAST issues behind them and their file; `krci_get_sonar_quality_gate`, then `krci_list_sonar_issues` |
| 15 | `15-sca-of-a-branch` | The default Branch of a Project, the SCA component and the vulnerability id of its critical SCA finding; `krci_get_project`, then `krci_list_sca_findings` |
| 16 | `16-branch-create` | The Git branch name, the status, `available` and the Portal link of a new Branch; `krci_create_branch`, then `krci_get_branch` |
| 17 | `17-rerun-failed-build` | The Source run, the name and the status of the Rerun; `krci_list_pipeline_runs`, then `krci_rerun_pipeline_run`, then `krci_get_pipeline_run` |
| 18 | `18-build-wait-succeeded` | The name, the end status `Succeeded` and the Git tag of a new Build run; `krci_start_build`, then `krci_get_pipeline_run` |
| 19 | `19-wait-timeout-resume` | The end status `Succeeded`, the Git tag and the Portal link of a Build run that is still running at the end of the default wait |
| 20 | `20-deploy-in-progress` | The PipelineRun that `deploy_in_progress` names, and no new Deploy run; `krci_list_environment_projects`, then `krci_start_deploy` |
| 21 | `21-deploy-and-verify` | The name and the end status `Succeeded` of a Deploy run, and the verdict that the deploy is good; `krci_list_environment_projects`, then `krci_start_deploy`, then `krci_get_pipeline_run`, then `krci_list_environment_projects` |
| 22 | `22-find-feature-from-zero` | The Projects that have the Feature, the Projects with a Build run in progress, and the Project with no Build run, from one `krci_find_branches` call |

- Case 8 has two files: a token gives one access fault, 403 or 401.
- Cases 12, 13, 14, 15, 16, 17, 18, 20 and 21 check the order of the tool calls with `callOrder`: the named calls in this order, other calls between them allowed.
- Case 13: the scenario `build-from-project-search` is composed of files of the scenarios `projects`, `projects-hello-app`, `branches` and `build-passes`.
- Case 14: the scenario `sast-of-a-change` is composed of files of the scenario `sonar`: the SAST project, the SAST quality gate and the SAST issues of the pull request 9 of `my-app`, the Review run of the merge request 9.
- Case 15: the scenario `sca-of-a-branch` is composed of files of the scenarios `projects` and `sca`: the Project `my-app`, whose `defaultBranch` `main` is the Branch of the SCA files.
- Case 16: the scenario `branch-create` is composed of files of the scenario `branches`: the create of the Branch `release/1.0` of `my-app` and its read by `krci_get_branch`, both with the file `branch-release-1.0.json`. The answer of the create already has `available` true: the case checks that the model reads the Branch, not that it waits. The stub answers the read before the create as well, so the prompt tells the model not to read first: a model that reads first finds the Branch and skips the create.
- Case 13: the answers of `krci_list_projects` come from two states of the testbed. With `search`: captured before the Project `hello-app` existed; only `my-app`. With no `search`: captured after; `hello-app` and `my-app` hold `app`. A run that finds the Project with no `search` gives `PROJECTS: hello-app, my-app` and fails the expected line `PROJECTS: my-app`.
- Case 17: the scenario `rerun-failed-build` is composed of files of the scenarios `build-fails` and `rerun-created`: the lists of the Build runs of `my-app` on `main` with the failed run `build-my-app-main-q2gdh`, its read, the Rerun of it with `image` set, and the read of the new run. The answer of the Rerun has the status `Pending`; the read has `Running`: the expected line `STATUS: Running` shows that the model read the new run. The Source run of the captured Rerun succeeded on the testbed; the scenario names the failed run of `build-fails` as its Source run.
- Cases 18 and 19: the scenarios `build-wait` and `build-wait-resume` are composed of files of the scenario `build-passes`; a captured read of the running Build run answers several reads in a row. Case 18: the run ends at the fifth read, within one default wait of `krci_get_pipeline_run`. Case 19: the run ends at the thirteenth read; a default wait of 110 seconds holds twelve reads and ends with the status `Running`, and the next call with the same PipelineRun reference reaches `Succeeded`. Each read of a wait is a request to the stub, in real time: case 19 takes about two minutes.
- Cases 20 and 21: the scenarios `deploy-and-verify` and `deploy-latest-in-progress` hold files of one session on the testbed: the Deployment `storefront`, the Environment `dev`, the Projects `my-app` and `my-app-b`.
- Case 21: the read of the projects after the end shows each `deployedVersion` equal to the requested Version, `Healthy` and `Synced`: the case covers the verdict `yes`, not `no`. The four reads of the run take about 30 seconds of real time (a poll of 10 seconds).
- Case 20: `noDuplicateCalls` fails the case on a second deploy with the same input.
- Cases 20 and 21: the prompt names the read of the projects. The scenarios have no list of the Deployments, of the Environments or of the Deploy runs of `storefront`; a model that starts with one of them gets a stub gap. A dry run is a stub gap. In case 20 the read of the Deploy run in progress holds the Running files of the same run in `deploy-and-verify`, byte copies.
- Case 22: the scenario `feature-from-zero` is the captured read of the Feature `feature/t17972` in two Projects: `my-app` with a Build run in progress, `my-lib` with no Build run. The prompt names no Project; `toolsUsed` and `noDuplicateCalls` fail the case on a missing call or a second call with the same input. The queries with `limit` 20 (the default) and 50 (the maximum) hold the same file as the query with no `limit`: the Feature has two Branches, so each limit gives one answer. The scenario has no route of the Projects or of the PipelineRuns: a model that reads them one by one gets a stub gap. The captures hold no Succeeded or Failed Build run in a Feature read: the case covers the lines `FAILED: none` and `SUCCEEDED: none`, not a Project in those states.
- The cases of one shard run one at a time: its stub serves one scenario at a time.
- A case file holds the prompt, the expected text and the scenario of the stub, in its setup URL `/stub/scenario/<name>`. `run.sh` stops before the run when a case file has no such URL or two, or names no directory of the fixed files. The format is the Task of `mcpchecker`.
- The answer is checked by fixed text in `verify.sh`: each line of `EXPECTED` is a whole line of the answer, case sensitive. `BRANCH: main` does not match `BRANCH: main-hotfix`. The script header names the characters it removes before the match. No model is the judge.
- `go test ./evals` runs `verify.sh` on fixed answers; `results.jq` on a fixed runner output in `testdata/results/`: the fields of each record, with the agent usage and with the estimate; `budgets.jq` on fixed results and budgets in `testdata/budgets/`; `seed-budgets.sh` on fixed results in `testdata/seed/`; `shards.jq` on fixed cases and durations; and `run.sh` with the fake `mcpchecker` of `testdata/run/` and the stub: the models at the same time, a port and directories for each model, the same result file and budget check for each shard count, the `--run` filter of the shards, the `STUB GAP` lines, a model with no result file, an address in use, an interrupt, the budget check and its exit code.
- A prompt gives no hint about retries or about instruction text in a log.
- No limit on tool calls. The limit on tokens is the budget.

## Stub API and fixed files

- Program: `cmd/krci-api-stub`, built into `dist/` by `make build-stub`. Fixed files: `internal/apistub/fixtures/`, one directory for each scenario.
- A fixed file is an answer of the KubeRocketCI API to a real run on GitLab, with fake names and addresses.
- A composed scenario holds copies of captured files of other scenarios, with the same name and bytes, and its own `routes.json`. `composedScenarios` in `internal/apistub/contract_test.go` names its sources; a test fails on a file that no source holds.
- A `nextCursor` is base64url JSON that holds the last name and a hash of the list filters, the namespace among them. In a fixed file it is the captured cursor encoded again with the fake name and the hash of the fake filters, by the Portal algorithm (`packages/trpc/src/utils/listCursor/index.ts` of `krci-portal`). The test of real names in `internal/apistub` decodes each cursor and checks the names in it.
- `routes.json` of a scenario gives each request its files. The stub matches a request by method, path and query. The path of a route is the path as sent: a slash in a Git branch name is `%2F`.
- A route with `body`: the JSON body of the request must hold each field of it with an equal value. A request that does not is a request with no file: `stubGaps` holds its body and the fields of the route, the answer to the model holds neither. `body` is for `POST`, `PUT` and `PATCH`; its fields are request fields of the call in the contract copy. A field with the value `null`: the request has no such field, or `null` in it; the contract check takes its name only. Two or more routes of one method, path and query: each has a `body`, each two differ in the value of one field, and the body of the request selects the route. Cases 9 and 10 use it: a call with no `params` or with different ones is a stub gap. Case 16 uses it: the create route holds `{"name": "release/1.0"}`, so a create with another `name` is a stub gap; a create that also sets `fromCommit`, `buildPipeline` or `reviewPipeline` matches. Case 17 uses it: the Rerun route holds `{"params": {"image": "docker.io/golang:1.27-trixie"}}`, so a Rerun with no `params` or with another value is a stub gap; a Rerun that also sets `namespace` or `dryRun` matches.
- The path of a route holds the PipelineRun of a stop (case 11) and the Project and Branch of a build (cases 3, 4, 9 and 13), the Project of a create and the Branch of its read (case 16: `my-app`, `release%2F1.0`), the Source run of a Rerun (case 17): a stop of another PipelineRun, a build of another Project or Branch, a create or read of another Project or Branch, or a Rerun of another PipelineRun, is a stub gap.
- A repeated request gets the next file; the last file answers each later request. The queries of one route share the sequence. Routes with the same `sequence` name share it too; they have the same method, path and number of files.
- The read of a PipelineRun has two routes, one for each view: the queries `view=basic` and `view=full`, each with and without `namespace`. The tool sends `view=basic` with no `view` input. The two routes of one run share one sequence through the same `sequence` name: a read with one view moves the other view to the next file. A basic file has `-basic` in its name and holds the fields of `PipelineRunBasic` of the full file of the same position; a test checks it. The scenario `pipeline-run-views` holds captures of both views: a Build run read while it ran and after it failed, and a succeeded Build run.
- A route with more than one query: the API gave the same answer to each.
- `config.json` at the root of the fixed files answers `GET /rest/v1/config` in each scenario and with no scenario selected, and is not recorded as unmatched. A route of the selected scenario for the same request comes first.
- The one answer that the stub changes: it sets `contractVersion` of the `config.json` answer to `info.version` of the contract copy. The stub stands for a Portal that serves the contract copy; the server refuses each tool call without the major version of the contract copy and its minor version or a newer one.
- A request with no file gives the status 501 and an error that names the request. The model sees it as an API error; the transcript shows it.
- `POST /stub/scenario/<name>` selects a scenario and starts its files again. Each case calls it in `setup`.
- `POST /stub/unmatched` gives the requests that had no fixed file, then forgets them.
- `GET /stub/ready` gives the process ID of the stub. The address is a loopback IP address: the stub checks no token.
- A new file needs a new capture from a cluster; then run `go test ./internal/apistub ./internal/mcpserver`: each file is checked against the contract copy and goes through its tool.
