package mcpserver

import (
	"context"
	"errors"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/KubeRocketCI/krci-mcp-server/internal/krciapi"
	"github.com/KubeRocketCI/krci-mcp-server/internal/krciapi/restapi"
)

const (
	projectKeyField  = "projectKey"
	pullRequestField = "pullRequest"
)

// The contract has no pattern for projectKey. "" would read the project list route, "." and ".." are dot segments
// that the client resolves to another route.
var sonarProjectKey = propertyRule{notEnum: []any{"", ".", ".."}}

var sonarQueryValue = propertyRule{minLength: 1}

const sonarAddressLines = "The KubeRocketCI pipelines use the Project name as the SonarQube project key, " +
	"the Git branch name as `branch` of a Build run, and the change number as `pullRequest` of a Review run. " +
	"With neither `branch` nor `pullRequest`, the call reads the main branch of the SonarQube project. " +
	"`branch` and `pullRequest` together are refused."

const sonarUnavailableLine = "The error `SERVICE_UNAVAILABLE` means that " +
	"the SonarQube integration is not configured, or that SonarQube is unreachable."

const sonarNotFoundLine = "The error `NOT_FOUND` means that SonarQube has no project with that key, " +
	"or no analysis of that `branch` or `pullRequest`."

// sonarScope converts to the generated parameters of the calls
// SonarqubeGetProject and SonarqubeGetQualityGateDetails: a field change in the contract copy fails the build.
type sonarScope struct {
	PullRequest *string `json:"pullRequest,omitempty" jsonschema:"The change number of a Review run, as digits. Not with branch."`
	Branch      *string `json:"branch,omitempty" jsonschema:"The Git branch name of a Build run, as the Git server names it. Not with pullRequest."`
}

func (s sonarScope) check() error {
	if s.Branch != nil && s.PullRequest != nil {
		return errors.New("`branch` and `pullRequest` cannot be set together: " +
			"set `branch` for a Build run or `pullRequest` for a Review run, not both")
	}

	return nil
}

type getSonarProjectInput struct {
	ProjectKey string `json:"projectKey" jsonschema:"The SonarQube project key. The KubeRocketCI pipelines use the Project name."`
	sonarScope
}

var getSonarProject = tool[getSonarProjectInput]{
	definition: mcp.Tool{
		Name:  "krci_get_sonar_project",
		Title: "Get a SAST project",
		Description: "Reads the SAST result of one SonarQube project of KubeRocketCI: " +
			"`measures` of its analysis, the time of the last analysis and `qualityGateStatus`, " +
			"the status of its SAST quality gate (`OK`, `WARN`, `ERROR` or `NONE`). " +
			"`qualityGateStatus` is absent when the measures hold no status of the SAST quality gate. " +
			"`krci_get_sonar_quality_gate` gives the conditions of the SAST quality gate. " +
			sonarAddressLines + " " +
			sonarNotFoundLine + " " +
			sonarUnavailableLine + " " +
			dataLine,
		Annotations: readAnnotations,
	},
	rules: map[string]propertyRule{
		projectKeyField: sonarProjectKey, branchField: sonarQueryValue, pullRequestField: sonarQueryValue,
	},
	check: func(in getSonarProjectInput) error { return in.check() },
	request: func(in getSonarProjectInput) krciapi.Request {
		params := restapi.SonarqubeGetProjectParams(in.sonarScope)

		return func(ctx context.Context, api restapi.ClientInterface) (*http.Response, error) {
			return api.SonarqubeGetProject(ctx, in.ProjectKey, &params)
		}
	},
}

type getSonarQualityGateInput struct {
	ProjectKey string `json:"projectKey" jsonschema:"The SonarQube project key. The KubeRocketCI pipelines use the Project name."`
	sonarScope
}

var getSonarQualityGate = tool[getSonarQualityGateInput]{
	definition: mcp.Tool{
		Name:  "krci_get_sonar_quality_gate",
		Title: "Get a SAST quality gate",
		Description: "Reads the SAST quality gate of one SonarQube project of KubeRocketCI: " +
			"`projectStatus.status` is `OK`, `WARN`, `ERROR` or `NONE`, " +
			"with its `conditions`, each with the metric, the threshold and the actual value. " +
			"The SAST quality gate can be one part of the Quality gate of the team: " +
			"the Quality gate can have other parts, for example SCA findings, autotests or an Approval. " +
			sonarAddressLines + " " +
			sonarNotFoundLine + " " +
			sonarUnavailableLine + " " +
			dataLine,
		Annotations: readAnnotations,
	},
	rules: map[string]propertyRule{
		projectKeyField: sonarProjectKey, branchField: sonarQueryValue, pullRequestField: sonarQueryValue,
	},
	check: func(in getSonarQualityGateInput) error { return in.check() },
	request: func(in getSonarQualityGateInput) krciapi.Request {
		params := restapi.SonarqubeGetQualityGateDetailsParams(in.sonarScope)

		return func(ctx context.Context, api restapi.ClientInterface) (*http.Response, error) {
			return api.SonarqubeGetQualityGateDetails(ctx, in.ProjectKey, &params)
		}
	},
}

// In the order of the contract: the contract test compares the values as a list.
var (
	resolvedValues = []any{
		restapi.SonarqubeGetProjectIssuesParamsResolvedTrue, restapi.SonarqubeGetProjectIssuesParamsResolvedFalse,
	}

	ascValues = []any{
		restapi.SonarqubeGetProjectIssuesParamsAscTrue, restapi.SonarqubeGetProjectIssuesParamsAscFalse,
	}
)

// sonarIssuesQuery converts to the generated parameters of the call SonarqubeGetProjectIssues:
// a field change in the contract copy fails the build.
type sonarIssuesQuery struct {
	Resolved    *restapi.SonarqubeGetProjectIssuesParamsResolved `json:"resolved,omitempty" jsonschema:"The text true or false, not a JSON boolean. true: only resolved SAST issues. Default false: only unresolved SAST issues."`
	Types       *string                                          `json:"types,omitempty" jsonschema:"Comma list of SAST issue types: BUG, VULNERABILITY, CODE_SMELL. For example BUG,VULNERABILITY."`
	Severities  *string                                          `json:"severities,omitempty" jsonschema:"Comma list of severities: BLOCKER, CRITICAL, MAJOR, MINOR, INFO. For example BLOCKER,CRITICAL."`
	Statuses    *string                                          `json:"statuses,omitempty" jsonschema:"Comma list of SAST issue statuses: OPEN, CONFIRMED, REOPENED, RESOLVED, CLOSED. For example OPEN,REOPENED."`
	P           *int                                             `json:"p,omitempty" jsonschema:"The page, counted from 1. Default 1."`
	Ps          *int                                             `json:"ps,omitempty" jsonschema:"The SAST issues of a page, 1 to 500. Default 25."`
	S           *string                                          `json:"s,omitempty" jsonschema:"The sort field of SonarQube, for example SEVERITY, FILE_LINE or CREATION_DATE."`
	Asc         *restapi.SonarqubeGetProjectIssuesParamsAsc      `json:"asc,omitempty" jsonschema:"The text true or false, not a JSON boolean. true: ascending order. false: descending order."`
	PullRequest *string                                          `json:"pullRequest,omitempty" jsonschema:"The change number of a Review run, as digits. Not with branch."`
	Branch      *string                                          `json:"branch,omitempty" jsonschema:"The Git branch name of a Build run, as the Git server names it. Not with pullRequest."`
}

type listSonarIssuesInput struct {
	ProjectKey string `json:"projectKey" jsonschema:"The SonarQube project key. The KubeRocketCI pipelines use the Project name."`
	sonarIssuesQuery
}

var listSonarIssues = tool[listSonarIssuesInput]{
	definition: mcp.Tool{
		Name:  "krci_list_sonar_issues",
		Title: "List SAST issues",
		Description: "Lists the SAST issues of one SonarQube project of KubeRocketCI, one page at a time: " +
			"`total`, `paging`, `issues` and `components`. " +
			"A SAST issue has the `rule`, the `message`, the `severity`, the `type`, the `status`, " +
			"the `component` (the file, with its path in `components`) and the `line`. " +
			"`krci_get_sonar_quality_gate` gives the failed conditions of the SAST quality gate; " +
			"this tool gives the SAST issues to fix. " +
			"`types` takes a comma list of `BUG`, `VULNERABILITY`, `CODE_SMELL`. " +
			"`severities` takes a comma list of `BLOCKER`, `CRITICAL`, `MAJOR`, `MINOR`, `INFO`. " +
			"`statuses` takes a comma list of `OPEN`, `CONFIRMED`, `REOPENED`, `RESOLVED`, `CLOSED`. " +
			"`resolved` and `asc` take the text `true` or `false`, not a JSON boolean. " +
			"`resolved` is `false` by default: resolved SAST issues are left out. " +
			"`ps` is 1 to 500, default 25; `p` is the page, from 1. " +
			sonarAddressLines + " " +
			"An empty `issues` list does not prove that the analysis exists: " +
			"a wrong key or `pullRequest` also gives an empty list. " +
			"`krci_get_sonar_project` gives the error `NOT_FOUND` for them. " +
			sonarUnavailableLine + " " +
			dataLine,
		Annotations: readAnnotations,
	},
	rules: map[string]propertyRule{
		projectKeyField: sonarProjectKey, branchField: sonarQueryValue, pullRequestField: sonarQueryValue,
		"resolved": {enum: resolvedValues}, "asc": {enum: ascValues},
	},
	check: func(in listSonarIssuesInput) error {
		return sonarScope{PullRequest: in.PullRequest, Branch: in.Branch}.check()
	},
	request: func(in listSonarIssuesInput) krciapi.Request {
		params := restapi.SonarqubeGetProjectIssuesParams(in.sonarIssuesQuery)

		return func(ctx context.Context, api restapi.ClientInterface) (*http.Response, error) {
			return api.SonarqubeGetProjectIssues(ctx, in.ProjectKey, &params)
		}
	},
}
