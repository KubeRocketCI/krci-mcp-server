<a name="unreleased"></a>
## [Unreleased]


<a name="v0.3.0"></a>
## [v0.3.0] - 2026-12-16
### Features

- Start, build and stop PipelineRuns over the noun routes

### Bug Fixes

- Follow no redirect that changes the method of a call

### Testing

- Refuse a Portal of contract 2.6.0 on each tool call

### Routine

- Run the evaluation set on the noun routes

### Documentation

- Note the encoded slash of the build Branch path
- Name the result and input rule changes of the moved tools
- Drop the plain error note of the sonar and sca routes
- Name the minimum Portal version and the route moves

### BREAKING CHANGE:


A Portal of contract 3.0.0 or higher is required.
- branch of krci_start_build is required.
- The result of krci_stop_pipeline_run is one outcome object.
- The results of krci_start_pipeline_run and krci_start_build have no row.


<a name="v0.2.0"></a>
## [v0.2.0] - 2026-12-15
### Features

- Refuse a Portal of an older minor contract version
- Add krci_list_branches and krci_get_branch
- Add krci_list_deployments, krci_list_environments
- Pin contract 2.6.0; add krci_list_projects, krci_get_project
- Add the name rule to deployment and environment
- Refuse a Portal of another contract major version
- Add krci_start_pipeline_run and krci_stop_pipeline_run
- Add the input params to krci_start_build
- Add the stub API, the fixed files and the evaluation set

### Bug Fixes

- Check PipelineRun and build names; add build guidance
- Match whole expected lines; guard real names in cursors

### Testing

- Capture stub answers for other valid eval paths
- Add the evaluation cases for discovery
- Add the result of the evaluation set

### Routine

- Add CHANGELOG.md for v0.2.0
- Run the evaluation set on the models in parallel

### Documentation

- Name the two transitions that start work on a ticket


<a name="v0.1.0"></a>
## v0.1.0 - 2026-12-11
### Features

- Add the four PipelineRun tools and the stored tool schemas
- Add server start, configuration, token source and API client

### Routine

- Add CHANGELOG.md for v0.1.0
- Add GoReleaser release process
- Onboard repository for agent skills and commit checks

### Documentation

- Describe the server, its configuration, tools and checks
- Record the MCP server shape in ADR 0001
- Add Live and Archived PipelineRun to the glossary


[Unreleased]: https://github.com/KubeRocketCI/krci-mcp-server/compare/v0.3.0...HEAD
[v0.3.0]: https://github.com/KubeRocketCI/krci-mcp-server/compare/v0.2.0...v0.3.0
[v0.2.0]: https://github.com/KubeRocketCI/krci-mcp-server/compare/v0.1.0...v0.2.0
