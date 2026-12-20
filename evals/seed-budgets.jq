# Input: results.json. $budgets: evals/budgets.json. $cases: the cases to set; [] is each case of the results.
.models as $models
| [$models[][] | .case] | unique as $known
| (if ($cases | length) == 0 then $known else $cases end) as $selected
| ($selected - $known) as $unknown
| if ($unknown | length) > 0 then error("results.json holds no case " + ($unknown | join(", ")) + ".") else . end
| reduce ($models | to_entries[] | .key as $model | .value[] | select(.case | IN($selected[])) | . + {model: $model}) as $record ($budgets;
    if $record.correct != true or $record.tokens == null or ($record.turns // 0) < 1 then
      error("The case \($record.case) is not correct or has no tokens or turns on \($record.model): no budget from this run.")
    else
      # Tokens plus 20% plus one turn at the mean cost of the run, tokens / turns; rounded up, in integers:
      # ceil(tokens * (12 * turns + 10) / (10 * turns)).
      ($record.tokens * (12 * $record.turns + 10)) as $numerator
      | (10 * $record.turns) as $denominator
      | .[$record.case][$record.model] = (($numerator + $denominator - 1) / $denominator | floor)
    end)
