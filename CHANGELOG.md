<a name="unreleased"></a>
## [Unreleased]


<a name="v0.5.0"></a>
## [v0.5.0] - 2026-12-21
### Features

- Add krci_find_branches
- Add krci_start_deploy and show autoDeploy and versions
- Wait for the end of a PipelineRun in krci_get_pipeline_run
- Add the view input to krci_get_pipeline_run
- Add krci_rerun_pipeline_run
- Cut the tool catalog with server instructions
- Add krci_list_environment_projects
- Pass rerunOf on the PipelineRun read and list
- Record token parts and a budget per case in the evaluation set

### Testing

- Shard the evaluation cases of each model
- Add the evaluation cases for deploy and verify

### Documentation

- State compatibility by API contract version
- Move the tool details out of the README
- Add the terms Rerun and Source run to the glossary
- Add the deploy terms to the glossary
- Add the term Feature and the draft ADR 0002


<a name="v0.4.0"></a>
## [v0.4.0] - 2026-12-17
### Features

- Tell the assistant to read the Branch after krci_create_branch
- Add krci_create_branch with stub scenarios and tests
- Add krci_list_sonar_issues, the SAST issues of an analysis
- Add krci_get_sonar_project and krci_get_sonar_quality_gate
- Add krci_list_sca_findings and krci_list_sca_components
- Add krci_get_sca, the SCA overview of a Branch
- Print the server and contract versions with --version

### Code Refactoring

- Share the SCA address text and use glossary terms

### Testing

- Tell the eval case 16 not to read the Branch before the create
- Add the eval case 16-branch-create and name the tool in the docs
- Read the created Branch in the branch-create scenario
- Replace the SCA findings and components fixtures with captures
- Replace the SCA overview fixtures with testbed captures
- Add the eval case 14-sast-of-a-change
- Add the eval case 15-sca-of-a-branch
- Map the SCA routes and query fields in the fixed files test

### Routine

- Add CHANGELOG.md for v0.4.0
- pin portal contract at ada5281c
- Run the evaluation set on krci_create_branch
- Move the Portal contract to 3.1.0
- Run the evaluation set on the SCA and SAST tools

### Documentation

- Add case 16 to the stub route rules of the eval README
- Add the create right on Branches to the RBAC table
- Add SCA and SAST results to the scope of the glossary
- State the access of the sca and sonar toolsets
- Describe the version of a go build in a Git checkout
- Say that resolved and asc take the text true or false
- Warn that an empty SAST issue list is no proof of an analysis
- Name the outcomes of the SAST project and gate tools
- Tell the model to read the SCA counts before a list
- Add the glossary section Quality
- Add --version, compatibility and Cursor, Claude Desktop


<a name="v0.3.0"></a>
## [v0.3.0] - 2026-12-16
### Features

- Start, build and stop PipelineRuns over the noun routes

### Bug Fixes

- Follow no redirect that changes the method of a call

### Testing

- Refuse a Portal of contract 2.6.0 on each tool call

### Routine

- Add CHANGELOG.md for v0.3.0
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


[Unreleased]: https://github.com/KubeRocketCI/krci-mcp-server/compare/v0.5.0...HEAD
[v0.5.0]: https://github.com/KubeRocketCI/krci-mcp-server/compare/v0.4.0...v0.5.0
[v0.4.0]: https://github.com/KubeRocketCI/krci-mcp-server/compare/v0.3.0...v0.4.0
[v0.3.0]: https://github.com/KubeRocketCI/krci-mcp-server/compare/v0.2.0...v0.3.0
[v0.2.0]: https://github.com/KubeRocketCI/krci-mcp-server/compare/v0.1.0...v0.2.0
