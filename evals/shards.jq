# Input: none. Output: the shards of one model, an array of arrays of case names, each in the order of the names.
# $scenarios: case name to scenario. $durations: case name to seconds.
# $run: regular expression of the cases, unanchored; "" selects each. $shards: 1 or more.
#
# The cases of one scenario stay in one shard: the stub gaps of a scenario go to each case of it.
# From two shards: the unit of the longest duration is shard 0 alone; the other units, longest first, each go to
# the shard with the lowest sum, on equal sums the first. A case with no duration weighs the mean of the others.
# A shard with no case is not in the output.
def mean: if length == 0 then 1 else add / length end;

($durations | [.[]] | mean) as $mean
| [$scenarios | to_entries[] | select(.key | test($run))]
| group_by(.value)
| map({cases: (map(.key) | sort), weight: (map($durations[.key] // $mean) | add)})
| sort_by([-.weight, .cases[0]]) as $units
| if ($units | length) == 0 then
    []
  elif $shards == 1 then
    [[$units[].cases[]] | sort]
  else
    $units[1:] as $rest
    | reduce $rest[] as $unit (
        [range(0; [$shards - 1, ($rest | length)] | min) | {weight: 0, cases: []}];
        (map(.weight) | index(min)) as $i
        | .[$i].weight += $unit.weight
        | .[$i].cases += $unit.cases)
    | [$units[0].cases] + map(.cases | sort)
  end
