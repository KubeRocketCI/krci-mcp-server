package mcpserver

import (
	"context"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/KubeRocketCI/krci-mcp-server/internal/krciapi"
	"github.com/KubeRocketCI/krci-mcp-server/internal/krciapi/restapi"
)

type getSCAInput struct {
	Project string `json:"project" jsonschema:"The Project name: lowercase letters, digits, dashes and dots, at most 253 characters. The name of the Dependency-Track project."`
	Branch  string `json:"branch" jsonschema:"The Git branch name, as the Git server names it, with each slash as it is. At most 253 characters. The version of the Dependency-Track project."`
}

var getSCA = tool[getSCAInput]{
	definition: mcp.Tool{
		Name:  "krci_get_sca",
		Title: "Get the SCA overview of a Branch",
		Description: "Reads the SCA overview of one Branch of a Project in KubeRocketCI from Dependency-Track: " +
			"the status `OK` or `NONE`, the Dependency-Track project, " +
			"and the counts of SCA findings by severity (`critical`, `high`, `medium`, `low`, `unassigned`) " +
			"with `vulnerabilities` and `components`. " +
			"`project` and `branch` are the name and the version of the Dependency-Track project: " +
			"the Project name and the Git branch name. " +
			"The default Branch of the Project is `defaultBranch` of `krci_get_project`. " +
			"`NONE` means that Dependency-Track has no project for that Project and Branch; it is a result, not an error. " +
			"The call does not check that the Project or the Branch exists: a wrong name gives `NONE`. " +
			"The error `SERVICE_UNAVAILABLE` means that the Dependency-Track integration is not configured, " +
			"or that Dependency-Track is unreachable. " +
			dataLine,
		Annotations: readAnnotations,
	},
	rules: map[string]propertyRule{projectField: subdomainName, branchField: gitBranchName},
	request: func(in getSCAInput) krciapi.Request {
		return func(ctx context.Context, api restapi.ClientInterface) (*http.Response, error) {
			return api.ScaGet(ctx, in.Project, in.Branch)
		}
	},
}
