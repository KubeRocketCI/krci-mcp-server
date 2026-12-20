# Input: the mcpchecker output file of one model. Output: one record for each case.
# $unmatched: the answer of POST /stub/unmatched after the run, in an array.
# $scenarios: an array with one object: the file name of each case, with no .yaml, to its scenario.
# stubGaps: the requests of the scenario of the case that had no fixed file. Two cases of one scenario share them.
#
# tokenSource: "actual", the usage that the agent reports; "estimated", the estimate of mcpchecker.
# null: the agent did not run to its end; its estimate holds the catalog only.
# tokens is input plus output: the total of the agent can be 0.
# catalogTokens and toolOutputTokens are always estimates of mcpchecker, also with tokenSource "actual".
#
# mcpchecker does not write its turns. This repeats its rule on the steps: a thinking or message step after a
# tool call starts a turn. mcpchecker counts only a tool call with output; the steps do not show it.
def turns:
  reduce .[] as $step ({n: 0, open: false, results: false};
    if $step.type == "thinking" or $step.type == "message" then
      (if .results then .n += 1 | .results = false else . end) | .open = true
    elif $step.type == "tool_call" then
      .open = true | .results = true
    else
      .
    end)
  | .n + (if .open then 1 else 0 end);

.results
| map(
    (.taskPath | split("/") | last | rtrimstr(".yaml")) as $file
    | $scenarios[0][$file] as $scenario
    | .tokenEstimate as $estimate
    | ($estimate.source // null) as $source
    | (if $source == null then null else ($estimate.actual.inputTokens // $estimate.inputTokens) end) as $input
    | (if $source == null then null else ($estimate.actual.outputTokens // $estimate.outputTokens) end) as $output
    | {
        case: .taskName,
        correct: (.taskPassed and .allAssertionsPassed),
        toolCalls: (.callHistory.ToolCalls // [] | length),
        tools: (.callHistory.ToolCalls // [] | map(.name)),
        turns: (if $source == null then null else (.agentOutput.Steps // [] | turns) end),
        catalogTokens: ($estimate.mcpSchemaTokens // null),
        toolOutputTokens: ($estimate.toolOutputTokens // null),
        inputTokens: $input,
        outputTokens: $output,
        tokens: (if $input == null or $output == null then null else $input + $output end),
        tokenSource: $source,
        stubGaps: ($unmatched[0] | map(select(.scenario == $scenario) | .request))
      }
  )
| sort_by(.case)
