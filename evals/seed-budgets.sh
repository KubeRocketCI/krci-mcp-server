#!/usr/bin/env bash
# Sets the budgets of evals/budgets.json from evals/results.json: tokens plus 20% plus one turn at the mean cost
# of the run (seed-budgets.jq). Arguments: the cases to set; none: each case.
set -euo pipefail

evals="$(cd "$(dirname "$0")" && pwd)"

budgets='{}'
if [ -f "$evals/budgets.json" ]; then
  budgets="$(< "$evals/budgets.json")"
fi

cases="$(jq -nc '$ARGS.positional' --args "$@")"

# -S: the keys in order, a stable diff.
if ! jq -S --argjson budgets "$budgets" --argjson cases "$cases" -f "$evals/seed-budgets.jq" "$evals/results.json" > "$evals/budgets.json.new"; then
  rm -f "$evals/budgets.json.new"
  exit 1
fi

mv "$evals/budgets.json.new" "$evals/budgets.json"
