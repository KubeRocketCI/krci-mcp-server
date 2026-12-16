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

const scaSeverityLine = "`severity` is a comma list of the exact severities " +
	"`CRITICAL`, `HIGH`, `MEDIUM`, `LOW`, `INFO`, `UNASSIGNED`, " +
	"not a level and above: `CRITICAL,HIGH` gives those two severities."

// scaFindingsQuery converts to the generated parameters of the findings call:
// a field change in the contract copy fails the build.
type scaFindingsQuery struct {
	Suppressed *bool   `json:"suppressed,omitempty" jsonschema:"true: include the suppressed SCA findings. Default: left out."`
	Source     *string `json:"source,omitempty" jsonschema:"Only SCA findings of this vulnerability source, for example NVD."`
	Severity   *string `json:"severity,omitempty" jsonschema:"Comma list of severities, exact match: CRITICAL, HIGH, MEDIUM, LOW, INFO, UNASSIGNED. For example CRITICAL,HIGH. Applies before the limit of 1000 items."`
}

type listSCAFindingsInput struct {
	Project string `json:"project" jsonschema:"The Project name: lowercase letters, digits, dashes and dots, at most 253 characters. The name of the Dependency-Track project."`
	Branch  string `json:"branch" jsonschema:"The Git branch name, as the Git server names it, with each slash as it is. At most 253 characters. The version of the Dependency-Track project."`
	scaFindingsQuery
}

var listSCAFindings = tool[listSCAFindingsInput]{
	definition: mcp.Tool{
		Name:  "krci_list_sca_findings",
		Title: "List the SCA findings of a Branch",
		Description: "Lists the SCA findings of one Branch of a Project in KubeRocketCI from Dependency-Track, " +
			"most severe first: the status `OK` or `NONE`, `items` and `truncated`. " +
			"An item has the SCA component (`name`, `version`, `latestVersion`), " +
			"the vulnerability (`vulnId`, `source`, `severity`, scores, CWEs, aliases) " +
			"and the analysis (`state`, `isSuppressed`). " +
			"`project` and `branch` are the name and the version of the Dependency-Track project: " +
			"the Project name and the Git branch name. " +
			"The default Branch of the Project is `defaultBranch` of `krci_get_project`. " +
			"`NONE` means that Dependency-Track has no project for that Project and Branch; it is a result, not an error, " +
			"and the call does not check that the Project or the Branch exists. " +
			"The list is not paged: at most 1000 items, and `truncated` is true when more exist. " +
			"`severity` filters before the limit. " + scaSeverityLine + " " +
			"Suppressed SCA findings are left out unless `suppressed` is true. " +
			"The error `SERVICE_UNAVAILABLE` means that the Dependency-Track integration is not configured, " +
			"or that Dependency-Track is unreachable. " +
			dataLine,
		Annotations: readAnnotations,
	},
	rules: map[string]propertyRule{projectField: subdomainName, branchField: gitBranchName},
	request: func(in listSCAFindingsInput) krciapi.Request {
		params := restapi.ScaFindingsParams(in.scaFindingsQuery)

		return func(ctx context.Context, api restapi.ClientInterface) (*http.Response, error) {
			return api.ScaFindings(ctx, in.Project, in.Branch, &params)
		}
	},
}

// scaComponentsQuery converts to the generated parameters of the components call:
// a field change in the contract copy fails the build.
type scaComponentsQuery struct {
	PageNumber   *int    `json:"pageNumber,omitempty" jsonschema:"The page, counted from 1. Default 1."`
	PageSize     *int    `json:"pageSize,omitempty" jsonschema:"The items of a page, 1 to 100. Default 25. A value above 100 is lowered to 100."`
	OnlyOutdated *bool   `json:"onlyOutdated,omitempty" jsonschema:"true: only SCA components with a newer version available."`
	OnlyDirect   *bool   `json:"onlyDirect,omitempty" jsonschema:"true: only direct dependencies."`
	Severity     *string `json:"severity,omitempty" jsonschema:"Comma list of severities, exact match: CRITICAL, HIGH, MEDIUM, LOW, INFO, UNASSIGNED. For example CRITICAL,HIGH. Filters all components before paging; the route reads at most 5000 components for it."`
}

type listSCAComponentsInput struct {
	Project string `json:"project" jsonschema:"The Project name: lowercase letters, digits, dashes and dots, at most 253 characters. The name of the Dependency-Track project."`
	Branch  string `json:"branch" jsonschema:"The Git branch name, as the Git server names it, with each slash as it is. At most 253 characters. The version of the Dependency-Track project."`
	scaComponentsQuery
}

var listSCAComponents = tool[listSCAComponentsInput]{
	definition: mcp.Tool{
		Name:  "krci_list_sca_components",
		Title: "List the SCA components of a Branch",
		Description: "Lists the SCA components of one Branch of a Project in KubeRocketCI from Dependency-Track: " +
			"the status `OK` or `NONE`, `items`, `totalCount` and `truncated`. " +
			"An item has the name, the version, the license, `metrics` (the counts of SCA findings by severity) " +
			"and `repositoryMeta.latestVersion`: the version to upgrade to. " +
			"`project` and `branch` are the name and the version of the Dependency-Track project: " +
			"the Project name and the Git branch name. " +
			"The default Branch of the Project is `defaultBranch` of `krci_get_project`. " +
			"`NONE` means that Dependency-Track has no project for that Project and Branch; it is a result, not an error, " +
			"and the call does not check that the Project or the Branch exists. " +
			"The list is paged by `pageNumber` and `pageSize`; `totalCount` is the number of components that match. " +
			"With `severity`, the route reads at most 5000 components of the project and sets `truncated` when more exist. " +
			scaSeverityLine + " " +
			"The error `SERVICE_UNAVAILABLE` means that the Dependency-Track integration is not configured, " +
			"or that Dependency-Track is unreachable. " +
			dataLine,
		Annotations: readAnnotations,
	},
	rules: map[string]propertyRule{projectField: subdomainName, branchField: gitBranchName},
	request: func(in listSCAComponentsInput) krciapi.Request {
		params := restapi.ScaComponentsParams(in.scaComponentsQuery)

		return func(ctx context.Context, api restapi.ClientInterface) (*http.Response, error) {
			return api.ScaComponents(ctx, in.Project, in.Branch, &params)
		}
	},
}
