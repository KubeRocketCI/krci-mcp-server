#!/usr/bin/env bash
# Runs the evaluation set one time on each model, each shard of each model in parallel, and writes evals/results.json.
# Run with `make eval` from the repository root: the target builds the binaries and sets the variables.
#
# MCPCHECKER        mcpchecker binary
# ACP_BIN_DIR       directory of claude-agent-acp
# SERVER_BIN_DIR    directory of krci-mcp-server
# STUB              krci-api-stub binary
# EVAL_MODELS       model IDs, separated by spaces
# EVAL_SHARDS       shards of the cases of each model, 1 to 9999; 1: one run of each model, with EVAL_ARGS as given
# EVAL_STUB_ADDR    host:port, loopback; stub of shard j of model i of EVAL_MODELS, from 0, on host:port+i*EVAL_SHARDS+j
# EVAL_AGENT_DIR   parent of the session directories of the agent, <EVAL_AGENT_DIR>/<model>; shards: <EVAL_AGENT_DIR>/<model>/shard-<j>
# EVAL_RUNNER       runner name and version for the result file
# EVAL_ARGS         optional mcpchecker flags, for example: --run 05 --verbose
#
# Output of each shard: evals/out/<model>/shard-<j>/ (evals/out/<model>/ with EVAL_SHARDS=1); of each model: evals/out/<model>/records.json.
# Terminal: each line of mcpchecker as "<model> shard <j> | <line>" ("<model> | <line>" with EVAL_SHARDS=1).
# Bash 3.2: no wait -n, no associative arrays.
set -euo pipefail

: "${MCPCHECKER:?}" "${ACP_BIN_DIR:?}" "${SERVER_BIN_DIR:?}" "${STUB:?}" "${EVAL_MODELS:?}" "${EVAL_SHARDS:?}" "${EVAL_STUB_ADDR:?}" "${EVAL_AGENT_DIR:?}" "${EVAL_RUNNER:?}"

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

case "$EVAL_SHARDS" in
  '' | *[!0-9]* | 0* | ?????*)
    echo "EVAL_SHARDS: $EVAL_SHARDS is not a number from 1 to 9999." >&2
    exit 1
    ;;
esac

shards="$EVAL_SHARDS"
stub_count=$((${#models[@]} * shards))

host="${EVAL_STUB_ADDR%:*}"
port="${EVAL_STUB_ADDR##*:}"

case "$port" in
  '' | *[!0-9]*) port="" ;;
  *) port=$((10#$port)) ;;
esac

if [ "$host" = "$EVAL_STUB_ADDR" ] || [ -z "$port" ] || [ $((port + stub_count - 1)) -gt 65535 ]; then
  echo "EVAL_STUB_ADDR: $EVAL_STUB_ADDR is not host:port with a free port for each of the $stub_count stubs (models times shards)." >&2
  exit 1
fi

# jq orders a string above a number: a text budget is never over.
if [ -f "$evals/budgets.json" ] \
  && ! jq -e 'type == "object" and all(.[]; type == "object" and all(.[]; type == "number"))' "$evals/budgets.json" > /dev/null 2>&1; then
  echo "evals/budgets.json must be an object: case, then model, to a number of tokens." >&2
  exit 1
fi

mkdir -p "$out" "$EVAL_AGENT_DIR"
# Absolute: each shard run changes its working directory.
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

read -r -a words <<< "${EVAL_ARGS:-}"
args=()
filters=()

if [ "$shards" -eq 1 ]; then
  count=1
  # shellcheck disable=SC2206
  args=(${words[@]+"${words[@]}"})
else
  durations='{}'
  if [ -f "$evals/durations.json" ]; then
    durations="$(< "$evals/durations.json")"
  fi

  # --run of EVAL_ARGS selects the cases to split; each shard gets its own.
  run=""
  n=0
  while [ "$n" -lt "${#words[@]}" ]; do
    case "${words[$n]}" in
      --run | -r)
        n=$((n + 1))
        run="${words[$n]}"
        ;;
      --run=*) run="${words[$n]#--run=}" ;;
      -r?*)
        run="${words[$n]#-r}"
        run="${run#=}"
        ;;
      *) args+=("${words[$n]}") ;;
    esac

    n=$((n + 1))
  done

  plan="$(jq -nc --argjson scenarios "$(< "$out/scenarios.json")" --argjson durations "$durations" --arg run "$run" --argjson shards "$shards" \
    -f "$evals/shards.jq")"
  count="$(jq length <<< "$plan")"

  if [ "$count" -eq 0 ]; then
    echo "EVAL_ARGS: --run $run selects no case." >&2
    exit 1
  fi

  for ((j = 0; j < count; j++)); do
    filters+=("$(jq -r --argjson j "$j" '.[$j] | "^(" + join("|") + ")$"' <<< "$plan")")
  done
fi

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

# $1: index of the model, $2: index of the shard, both from 0.
address() {
  echo "$host:$((port + $1 * shards + $2))"
}

label() {
  if [ "$shards" -eq 1 ]; then
    echo "$1"
  else
    echo "$1 shard $2"
  fi
}

subdir() {
  if [ "$shards" -eq 1 ]; then
    echo "$1"
  else
    echo "$1/shard-$2"
  fi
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

  for ((j = 0; j < count; j++)); do
    name="$(label "$model" "$j")"
    addr="$(address "$i" "$j")"
    sub="$(subdir "$model" "$j")"

    mkdir -p "$out/$sub" "$agent_dir/$sub"

    background "$STUB" -addr "$addr" < /dev/null > "$out/$sub/stub.log" 2>&1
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
      echo "The stub API of $name did not start on $addr." >&2
      cat "$out/$sub/stub.log" >&2
      exit 1
    fi
  done
done

prefix() {
  local line
  while IFS= read -r line || [ -n "$line" ]; do
    printf '%s | %s\n' "$1" "$line"
  done
}

# Background job only: its cd and export stay in the job.
# $1 name, $2 output directory, $3 session parent of the agent, $4 model, $5 stub address, $6 --run of the shard or empty.
run_shard() {
  # shellcheck disable=SC2206
  local flags=(${args[@]+"${args[@]}"})
  if [ -n "$6" ]; then
    flags+=(--run "$6")
  fi

  cd "$2" || exit 1
  export KRCI_API_URL="http://$5"

  # A failed case gives an exit code that is not zero; the result file has the record.
  # mcpchecker writes the result file into the working directory, the session directory of the agent into TMPDIR.
  { TMPDIR="$3" ANTHROPIC_MODEL="$4" "$MCPCHECKER" check "$evals/eval.yaml" ${flags[@]+"${flags[@]}"} < /dev/null 2>&1 || true; } \
    | tee mcpchecker.log | prefix "$1"
}

# Only the reader, in the process group of make, writes to the terminal: with stty tostop, SIGTTOU stops a background process group that does.
rm -f "$fifo"
mkfifo "$fifo"
cat "$fifo" &
reader=$!
exec 3> "$fifo"

for i in "${!models[@]}"; do
  model="${models[$i]}"
  rm -f "$out/$model/records.json"

  for ((j = 0; j < count; j++)); do
    name="$(label "$model" "$j")"
    addr="$(address "$i" "$j")"
    sub="$(subdir "$model" "$j")"
    filter=""

    if [ "$shards" -gt 1 ]; then
      filter="${filters[$j]}"
    fi

    rm -f "$out/$sub/mcpchecker-krci-mcp-server-out.json" "$out/$sub/mcpchecker.log" \
      "$out/$sub/unmatched.json" "$out/$sub/records.json"
    echo "==> $name: stub $addr, output evals/out/$sub"
    background run_shard "$name" "$out/$sub" "$agent_dir/$sub" "$model" "$addr" "$filter" < /dev/null >&3 2>&3
    runs="$runs $started"
  done
done

for pid in $runs; do
  wait "$pid" || true
done

# A process left by a shard run holds the FIFO open: the reader does not end.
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
  shard_records=()
  model_failed=""

  for ((j = 0; j < count; j++)); do
    name="$(label "$model" "$j")"
    addr="$(address "$i" "$j")"
    dir="$out/$(subdir "$model" "$j")"

    if [ ! -s "$dir/mcpchecker-krci-mcp-server-out.json" ]; then
      echo "mcpchecker wrote no result file for $name. Its output: $dir/mcpchecker.log" >&2
      model_failed=1
      continue
    fi

    if ! curl -fsS --max-time 10 -X POST "http://$addr/stub/unmatched" > "$dir/unmatched.json"; then
      echo "The stub API of $name on $addr gave no list of unmatched requests. Its log: $dir/stub.log" >&2
      model_failed=1
      continue
    fi

    # A request with no fixed file is a gap of the stub, not a result of the tools.
    jq -r --arg model "$model" '.[] | "STUB GAP \($model) \(.scenario): \(.request)"' "$dir/unmatched.json"

    if ! jq --slurpfile unmatched "$dir/unmatched.json" --slurpfile scenarios "$out/scenarios.json" -f "$evals/results.jq" \
      "$dir/mcpchecker-krci-mcp-server-out.json" > "$dir/records.json"; then
      rm -f "$dir/records.json"
      echo "The result file of mcpchecker for $name gives no records: $dir/mcpchecker-krci-mcp-server-out.json" >&2
      model_failed=1
      continue
    fi

    shard_records+=("$dir/records.json")
  done

  if [ -n "$model_failed" ]; then
    failed=1
    continue
  fi

  # Sorted by case, as results.jq sorts.
  if ! jq -s 'add | sort_by(.case)' "${shard_records[@]}" > "$out/$model/records.json.merged"; then
    rm -f "$out/$model/records.json.merged"
    echo "The records of the shards of $model do not merge: ${shard_records[*]}" >&2
    failed=1
    continue
  fi

  mv "$out/$model/records.json.merged" "$out/$model/records.json"
  records+=("$out/$model/records.json")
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
