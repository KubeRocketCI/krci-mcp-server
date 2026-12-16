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
			"`krci_get_sonar_quality_gate` gives the conditions of the SAST quality gate. " +
			sonarAddressLines + " " +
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
