# Input: results.json. $budgets: evals/budgets.json. Output, with jq -r: one line for each problem.
# A case with no tokens is never over: its record is not correct.
[
  .models
  | to_entries[]
  | .key as $model
  | .value[]
  | {case, model: $model, tokens, budget: ($budgets[.case][$model] // null)}
] as $rows
| ($rows[] | select(.budget == null) | "NO BUDGET \(.case) \(.model)"),
  ($rows
   | group_by(.case)[]
   | select(all(.[]; .budget != null and .tokens != null and .tokens > .budget))
   | "OVER BUDGET \(.[0].case): " + (map("\(.model) \(.tokens) > \(.budget)") | join("; ")))
