# Input: results.json. $budgets: evals/budgets.json. $cases: the cases to set; [] is each case of the results.
.models as $models
| [$models[][] | .case] | unique as $known
| (if ($cases | length) == 0 then $known else $cases end) as $selected
| ($selected - $known) as $unknown
| if ($unknown | length) > 0 then error("results.json holds no case " + ($unknown | join(", ")) + ".") else . end
| reduce ($models | to_entries[] | .key as $model | .value[] | select(.case | IN($selected[])) | . + {model: $model}) as $record ($budgets;
    if $record.correct != true or $record.tokens == null then
      error("The case \($record.case) is not correct or has no tokens on \($record.model): no budget from this run.")
    else
      # Tokens plus 20%, rounded up, in integers.
      .[$record.case][$record.model] = (($record.tokens * 12 + 9) / 10 | floor)
    end)
