#!/usr/bin/env bash
# Runs the evaluation set one time on each model, all models in parallel, and writes evals/results.json.
# Run with `make eval` from the repository root: the target builds the binaries and sets the variables.
#
# MCPCHECKER        mcpchecker binary
# ACP_BIN_DIR       directory of claude-agent-acp
# SERVER_BIN_DIR    directory of krci-mcp-server
# STUB              krci-api-stub binary
# EVAL_MODELS       model IDs, separated by spaces
# EVAL_STUB_ADDR    host:port, loopback; stub of model i of EVAL_MODELS, from 0, on host:port+i
# EVAL_AGENT_DIR    parent of the session directories of the agent, <EVAL_AGENT_DIR>/<model>
# EVAL_RUNNER       runner name and version for the result file
# EVAL_ARGS         optional mcpchecker flags, for example: --run 05 --verbose
#
# Output of each model: evals/out/<model>/. Terminal: each line of mcpchecker as "<model> | <line>".
# Bash 3.2: no wait -n, no associative arrays.
set -euo pipefail

: "${MCPCHECKER:?}" "${ACP_BIN_DIR:?}" "${SERVER_BIN_DIR:?}" "${STUB:?}" "${EVAL_MODELS:?}" "${EVAL_STUB_ADDR:?}" "${EVAL_AGENT_DIR:?}" "${EVAL_RUNNER:?}"

evals="$(cd "$(dirname "$0")" && pwd)"
out="$evals/out"

# No pathname expansion: a model ID such as claude-opus-4-6[1m] stays as is.
read -r -a models <<< "$EVAL_MODELS"

if [ "${#models[@]}" -eq 0 ]; then
  echo "EVAL_MODELS names no model." >&2
  exit 1
fi

listed=" "
for model in "${models[@]}"; do
  case "$model" in
    */* | . | ..)
      echo "EVAL_MODELS: $model is not a directory name." >&2
      exit 1
      ;;
  esac

  case "$listed" in
    *" $model "*)
      echo "EVAL_MODELS names $model two times." >&2
      exit 1
      ;;
  esac

  listed="$listed$model "
done

host="${EVAL_STUB_ADDR%:*}"
port="${EVAL_STUB_ADDR##*:}"

case "$port" in
  '' | *[!0-9]*) port="" ;;
  *) port=$((10#$port)) ;;
esac

if [ "$host" = "$EVAL_STUB_ADDR" ] || [ -z "$port" ] || [ $((port + ${#models[@]} - 1)) -gt 65535 ]; then
  echo "EVAL_STUB_ADDR: $EVAL_STUB_ADDR is not host:port with a free port for each of the ${#models[@]} models." >&2
  exit 1
fi

# jq orders a string above a number: a text budget is never over.
if [ -f "$evals/budgets.json" ] \
  && ! jq -e 'type == "object" and all(.[]; type == "object" and all(.[]; type == "number"))' "$evals/budgets.json" > /dev/null 2>&1; then
  echo "evals/budgets.json must be an object: case, then model, to a number of tokens." >&2
  exit 1
fi

mkdir -p "$out" "$EVAL_AGENT_DIR"
# Absolute: each model run changes its working directory.
agent_dir="$(cd "$EVAL_AGENT_DIR" && pwd)"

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
# The stub checks no token.
export KRCI_TOKEN="evaluation-set-token"

# One token source: the variable of this run.
unset KRCI_TOKEN_FILE

stubs=""
runs=""
reader=""
fifo="$out/output.fifo"

stop() {
  local pid
  for pid in $runs; do
    kill -TERM -- "-$pid" 2> /dev/null || true
  done
  for pid in $stubs $reader; do
    kill -TERM "$pid" 2> /dev/null || true
  done
  rm -f "$fifo"
}

trap stop EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
trap 'exit 129' HUP

address() {
  echo "$host:$((port + $1))"
}

# Starts "$@" in its own process group; started: its process ID, also the process group ID.
# Job control only for the start: a command in the foreground keeps the process group and the terminal of make.
background() {
  set -m
  "$@" &
  started=$!
  set +m
}

for i in "${!models[@]}"; do
  model="${models[$i]}"
  addr="$(address "$i")"

  mkdir -p "$out/$model" "$agent_dir/$model"

  background "$STUB" -addr "$addr" < /dev/null > "$out/$model/stub.log" 2>&1
  stub_pid=$started
  stubs="$stubs $stub_pid"

  # Ready: /stub/ready gives the process ID of this stub. Another process ID: the address is in use.
  ready=""
  for _ in $(seq 1 50); do
    if [ "$(curl -sS --max-time 1 "http://$addr/stub/ready" 2> /dev/null | jq -r '.pid' 2> /dev/null)" = "$stub_pid" ]; then
      ready=1
      break
    fi
    kill -0 "$stub_pid" 2> /dev/null || break
    sleep 0.1
  done

  if [ -z "$ready" ]; then
    echo "The stub API of $model did not start on $addr." >&2
    cat "$out/$model/stub.log" >&2
    exit 1
  fi
done

prefix() {
  local line
  while IFS= read -r line || [ -n "$line" ]; do
    printf '%s | %s\n' "$1" "$line"
  done
}

# Background job only: its cd and export stay in the job.
run_model() {
  local model="$1"
  cd "$out/$model" || exit 1
  export KRCI_API_URL="http://$2"

  # A failed case gives an exit code that is not zero; the result file has the record.
  # mcpchecker writes the result file into the working directory, the session directory of the agent into TMPDIR.
  # shellcheck disable=SC2086
  { TMPDIR="$agent_dir/$model" ANTHROPIC_MODEL="$model" "$MCPCHECKER" check "$evals/eval.yaml" ${EVAL_ARGS:-} < /dev/null 2>&1 || true; } \
    | tee mcpchecker.log | prefix "$model"
}

# Only the reader, in the process group of make, writes to the terminal: with stty tostop, SIGTTOU stops a background process group that does.
rm -f "$fifo"
mkfifo "$fifo"
cat "$fifo" &
reader=$!
exec 3> "$fifo"

for i in "${!models[@]}"; do
  model="${models[$i]}"
  addr="$(address "$i")"
  rm -f "$out/$model/mcpchecker-krci-mcp-server-out.json" "$out/$model/mcpchecker.log" \
    "$out/$model/unmatched.json" "$out/$model/records.json"
  echo "==> $model: stub $addr, output evals/out/$model"
  background run_model "$model" "$addr" < /dev/null >&3 2>&3
  runs="$runs $started"
done

for pid in $runs; do
  wait "$pid" || true
done

# A process left by a model run holds the FIFO open: the reader does not end.
for pid in $runs; do
  kill -TERM -- "-$pid" 2> /dev/null || true
done
runs=""

exec 3>&-
wait "$reader" || true
reader=""
rm -f "$fifo"

failed=""
records=()
for i in "${!models[@]}"; do
  model="${models[$i]}"
  dir="$out/$model"

  if [ ! -s "$dir/mcpchecker-krci-mcp-server-out.json" ]; then
    echo "mcpchecker wrote no result file for $model. Its output: $dir/mcpchecker.log" >&2
    failed=1
    continue
  fi

  if ! curl -fsS --max-time 10 -X POST "http://$(address "$i")/stub/unmatched" > "$dir/unmatched.json"; then
    echo "The stub API of $model on $(address "$i") gave no list of unmatched requests. Its log: $dir/stub.log" >&2
    failed=1
    continue
  fi

  # A request with no fixed file is a gap of the stub, not a result of the tools.
  jq -r --arg model "$model" '.[] | "STUB GAP \($model) \(.scenario): \(.request)"' "$dir/unmatched.json"

  if ! jq --slurpfile unmatched "$dir/unmatched.json" --slurpfile scenarios "$out/scenarios.json" -f "$evals/results.jq" \
    "$dir/mcpchecker-krci-mcp-server-out.json" > "$dir/records.json"; then
    rm -f "$dir/records.json"
    echo "The result file of mcpchecker for $model gives no records: $dir/mcpchecker-krci-mcp-server-out.json" >&2
    failed=1
    continue
  fi

  records+=("$dir/records.json")
done

if [ -n "$failed" ]; then
  exit 1
fi

# Key: the model, the directory name of the records file. Order: EVAL_MODELS.
results="$(jq -n --arg runner "$EVAL_RUNNER" '
  {runner: $runner, agent: "Claude Code", models: (reduce inputs as $records ({}; . + {(input_filename | split("/") | .[-2]): $records}))}
' "${records[@]}")"

if [ -n "${EVAL_ARGS:-}" ]; then
  echo "EVAL_ARGS is set: evals/results.json is not written. Records: $out/<model>/records.json"
else
  printf '%s\n' "$results" > "$evals/results.json"
fi

budgets='{}'
if [ -f "$evals/budgets.json" ]; then
  budgets="$(< "$evals/budgets.json")"
fi

jq -r --argjson budgets "$budgets" '
  .models | to_entries[] | .key as $model | .value[]
  | [$model, .case, (if .correct then "correct" else "NOT CORRECT" end), "\(.turns) turns", "\(.toolCalls) tool calls", "\(.tokens) tokens", "budget \($budgets[.case][$model])"]
  | @tsv' <<< "$results"

status=0

jq -e '[.models[][] | .correct] | length > 0 and all' <<< "$results" > /dev/null || status=1

if [ ! -f "$evals/budgets.json" ]; then
  echo "evals/budgets.json does not exist. Set it from a full run: make eval-budgets." >&2
  status=1
else
  problems="$(jq -r --argjson budgets "$budgets" -f "$evals/budgets.jq" <<< "$results")"

  if [ -n "$problems" ]; then
    printf '%s\n' "$problems" >&2
    status=1
  fi
fi

exit "$status"
