#!/usr/bin/env bash
# Runs the evaluation set one time on each model and writes evals/results.json.
# Run with `make eval` from the repository root: the target builds the binaries and sets the variables.
#
# MCPCHECKER        mcpchecker binary
# ACP_BIN_DIR       directory of claude-agent-acp
# SERVER_BIN_DIR    directory of krci-mcp-server
# STUB              krci-api-stub binary
# EVAL_MODELS       model IDs, separated by spaces
# EVAL_STUB_ADDR    listen address of the stub, loopback
# EVAL_AGENT_DIR    parent of the session directories of the agent
# EVAL_RUNNER       runner name and version for the result file
# EVAL_ARGS         optional mcpchecker flags, for example: --run 05 --verbose
set -euo pipefail

: "${MCPCHECKER:?}" "${ACP_BIN_DIR:?}" "${SERVER_BIN_DIR:?}" "${STUB:?}" "${EVAL_MODELS:?}" "${EVAL_STUB_ADDR:?}" "${EVAL_AGENT_DIR:?}" "${EVAL_RUNNER:?}"

evals="$(cd "$(dirname "$0")" && pwd)"
out="$evals/out"
mkdir -p "$out" "$EVAL_AGENT_DIR"

# The scenario of each case: the name in its setup URL /stub/scenario/<name>. Key: the file name with no .yaml.
cases=("$evals"/cases/*.yaml)
found="$(jq -nR '
  reduce inputs as $line ({};
    (($line | capture("/stub/scenario/(?<name>[A-Za-z0-9._-]+)").name) // null) as $scenario
    | if $scenario then .[input_filename | split("/") | last | rtrimstr(".yaml")] += [$scenario] else . end)
' "${cases[@]}")"

if ! jq -e --argjson count "${#cases[@]}" 'length == $count and all(.[]; length == 1)' <<< "$found" > /dev/null; then
  echo "Each case file needs one setup URL /stub/scenario/<name>. Found: $(jq -c . <<< "$found")" >&2
  exit 1
fi

jq 'map_values(.[0])' <<< "$found" > "$out/scenarios.json"

while IFS= read -r scenario; do
  if [ ! -d "$evals/../internal/apistub/fixtures/$scenario" ]; then
    echo "A case selects the scenario $scenario; internal/apistub/fixtures has no such directory." >&2
    exit 1
  fi
done < <(jq -r '.[]' "$out/scenarios.json")

export PATH="$SERVER_BIN_DIR:$ACP_BIN_DIR:$PATH"
export KRCI_API_URL="http://$EVAL_STUB_ADDR"
# The stub checks no token.
export KRCI_TOKEN="evaluation-set-token"

# One token source: the variable of this run.
unset KRCI_TOKEN_FILE

"$STUB" -addr "$EVAL_STUB_ADDR" &
stub_pid=$!
trap 'kill "$stub_pid" 2> /dev/null || true' EXIT

# Ready: the listener on the address is the stub of this run. A different process ID means the address is in use.
ready=""
for _ in $(seq 1 50); do
  if [ "$(curl -sS "$KRCI_API_URL/stub/ready" 2> /dev/null | jq -r '.pid' 2> /dev/null)" = "$stub_pid" ]; then
    ready=1
    break
  fi
  kill -0 "$stub_pid" 2> /dev/null || break
  sleep 0.1
done

if [ -z "$ready" ]; then
  echo "The stub API of this run did not start on $EVAL_STUB_ADDR." >&2
  exit 1
fi

cd "$out"

records=()
for model in $EVAL_MODELS; do
  echo "==> $model"
  rm -f mcpchecker-krci-mcp-server-out.json

  # A failed case gives an exit code that is not zero; the result file has the record.
  # mcpchecker makes the session directory of the agent in TMPDIR.
  # shellcheck disable=SC2086
  TMPDIR="$EVAL_AGENT_DIR" ANTHROPIC_MODEL="$model" "$MCPCHECKER" check "$evals/eval.yaml" ${EVAL_ARGS:-} || true

  if [ ! -s mcpchecker-krci-mcp-server-out.json ]; then
    echo "mcpchecker wrote no result file for $model." >&2
    exit 1
  fi

  mv mcpchecker-krci-mcp-server-out.json "$model.json"
  curl -sS -X POST "$KRCI_API_URL/stub/unmatched" > "$model.unmatched.json"
  jq --slurpfile unmatched "$model.unmatched.json" --slurpfile scenarios scenarios.json -f "$evals/results.jq" "$model.json" > "$model.records.json"

  # A request with no fixed file is a gap of the stub, not a result of the tools.
  jq -r --arg model "$model" '.[] | "STUB GAP \($model) \(.scenario): \(.request)"' "$model.unmatched.json"
  records+=("$model")
done

if [ -n "${EVAL_ARGS:-}" ]; then
  echo "EVAL_ARGS is set: evals/results.json is not written. Records: $out/<model>.records.json"
  jq -e -s 'add | length > 0 and all(.correct)' "${records[@]/%/.records.json}" > /dev/null
  exit
fi

jq -n --arg runner "$EVAL_RUNNER" '
  {runner: $runner, agent: "Claude Code", models: (reduce inputs as $records ({}; . + {(input_filename | rtrimstr(".records.json")): $records}))}
' "${records[@]/%/.records.json}" > "$evals/results.json"

jq -r '.models | to_entries[] | .key as $model | .value[] | [$model, .case, (if .correct then "correct" else "NOT CORRECT" end), "\(.toolCalls) tool calls", "\(.tokens) tokens"] | @tsv' "$evals/results.json"

jq -e '[.models[][] | .correct] | all' "$evals/results.json" > /dev/null
