#!/usr/bin/env bash
# Passes when the answer holds each line of the expected text. No model as judge.
# AGENT_OUTPUT: the answer. EXPECTED: one fixed text in each line.
# Not case sensitive. A match starts and ends at a word boundary: `LIMIT: 10` does not match `LIMIT: 100`.
# In the answer and in each expected line, `*` and backticks are removed;
# `,`, `;`, `(`, `)` and a run of whitespace are one space.
set -euo pipefail

normal() {
  tr -d '*`' | tr ',;()' '    ' | tr -s '[:space:]' ' '
}

answer="$(printf '%s' "${AGENT_OUTPUT:?}" | normal)"
missing=0

while IFS= read -r line; do
  expected="$(printf '%s' "$line" | normal)"
  expected="${expected# }"
  expected="${expected% }"
  [ -n "$expected" ] || continue

  if ! grep -qiwF -- "$expected" <<< "$answer"; then
    echo "The answer does not hold: $line"
    missing=1
  fi
done <<< "${EXPECTED:?}"

exit "$missing"
