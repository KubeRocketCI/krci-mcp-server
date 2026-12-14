# Input: the mcpchecker output file of one model. Output: one record for each case.
# tokens: the usage that the agent reports; else the estimate of mcpchecker.
# $unmatched: the answer of POST /stub/unmatched after the run, in an array.
# $scenarios: an array with one object: the file name of each case, with no .yaml, to its scenario.
# stubGaps: the requests of the scenario of the case that had no fixed file. Two cases of one scenario share them.
.results
| map(
    (.taskPath | split("/") | last | rtrimstr(".yaml")) as $file
    | $scenarios[0][$file] as $scenario
    | {
        case: .taskName,
        correct: (.taskPassed and .allAssertionsPassed),
        toolCalls: (.callHistory.ToolCalls // [] | length),
        tools: (.callHistory.ToolCalls // [] | map(.name)),
        tokens: (.tokenEstimate.actual.totalTokens // .tokenEstimate.totalTokens),
        tokenSource: (.tokenEstimate.source // null),
        stubGaps: ($unmatched[0] | map(select(.scenario == $scenario) | .request))
      }
  )
| sort_by(.case)
