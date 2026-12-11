# Input: the mcpchecker output file of one model. Output: one record for each case.
# tokens: the usage that the agent reports; else the estimate of mcpchecker.
# $unmatched: the answer of POST /stub/unmatched after the run, in an array.
# stubGaps: the requests of the case that had no fixed file. A case name is NN-<scenario>.
.results
| map({
    case: .taskName,
    correct: (.taskPassed and .allAssertionsPassed),
    toolCalls: (.callHistory.ToolCalls // [] | length),
    tools: (.callHistory.ToolCalls // [] | map(.name)),
    tokens: (.tokenEstimate.actual.totalTokens // .tokenEstimate.totalTokens),
    tokenSource: (.tokenEstimate.source // null),
    stubGaps: (.taskName as $case | $unmatched[0] | map(select(.scenario == ($case | sub("^[0-9]+-"; ""))) | .request))
  })
| sort_by(.case)
