#!/usr/bin/env bash
# Passes when each line of the expected text is a whole line of the answer. No model as judge.
# AGENT_OUTPUT: the answer. EXPECTED: one fixed line in each line.
# Case sensitive. `BRANCH: main` does not match `BRANCH: main-hotfix` or `The BRANCH: main is built`.
# In the answer and in each expected line, `*`, backticks and carriage returns are removed;
# `,`, `;`, `(`, `)`, a tab and a run of spaces are one space; space at the ends and one `.` at the end are removed;
# one list or quote marker at the start, `-`, `+`, `>` or `<number>.` with a space after it, is removed.
set -euo pipefail

marker='^([-+>]|[0-9]+\.) (.*)$'

normal() {
  local line
  tr -d '*`\r' | tr ',;()\t' '     ' | tr -s ' ' | while IFS= read -r line || [ -n "$line" ]; do
    line="${line# }"
    if [[ "$line" =~ $marker ]]; then
      line="${BASH_REMATCH[2]}"
    fi
    line="${line% }"
    line="${line%.}"
    printf '%s\n' "${line% }"
  done
}

answer="$(printf '%s' "${AGENT_OUTPUT:?}" | normal)"
missing=0

while IFS= read -r line; do
  expected="$(printf '%s' "$line" | normal)"
  [ -n "$expected" ] || continue

  if ! grep -qxF -- "$expected" <<< "$answer"; then
    echo "The answer does not hold: $line"
    missing=1
  fi
done <<< "${EXPECTED:?}"

exit "$missing"
