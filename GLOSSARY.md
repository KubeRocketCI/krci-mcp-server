# KubeRocketCI MCP Server

The MCP surface of KubeRocketCI: an AI assistant finds Projects, Branches, Deployments and Environments, reads SCA results and SAST results, creates Branches, and finds, starts, follows and diagnoses pipeline runs through the KubeRocketCI API.

## Language

Terms match the KubeRocketCI API contract and the krci CLI.

### Interface

**KubeRocketCI API**:
The REST API that the tools call. The Portal hosts it today.
_Avoid_: Portal API, Portal (for the API), backend

### Source

**Project**:
A unit of source code that KubeRocketCI builds and deploys. A library and a service are both Projects.
_Avoid_: Codebase (the Kubernetes resource name only), repository, application, component

**Branch**:
A Git branch of a Project, named as in the Git server.
_Avoid_: CodebaseBranch (the Kubernetes resource name only), ref

**Change number**:
The number that the Git server gives to a proposed change of a Project: a pull request number or a merge request number.
_Avoid_: PR number, MR number, pull request ID, merge request IID

**Revision**:
One state of a change, identified by a commit SHA. A new push to the change makes a new revision.
_Avoid_: patchset, head SHA, commit (alone)

**Feature**:
The Branches with one Git branch name across several Projects, usually named by a ticket key, with their PipelineRuns, Versions and Deployed state. The same Git branch name in each Project is a requirement of the Feature: a Branch with another name is not part of it.
_Avoid_: epic, change set, story

**Version**:
An image tag of a Project that a Build run of a Branch recorded. The only kind of artifact that a Deploy run deploys.
_Avoid_: artifact, build, image (alone)

### Delivery

**Deployment**:
A set of Projects that are deployed together through a sequence of Environments.
_Avoid_: CDPipeline (the Kubernetes resource name only), CD pipeline, release

**Environment**:
One target of a Deployment, with a namespace of its own that is set when the Environment is created.
_Avoid_: Stage (the Kubernetes resource name only), target, namespace (for the Environment)

**Version source**:
Where an Environment takes the Versions of one Project: the Branch that the Deployment names for the Project, or, for a Project that the Deployment promotes, the Versions that the previous Environment promoted.
_Avoid_: input stream, image stream, verified stream

**Latest version**:
The newest Version of the Version source of a Project for one Environment.
_Avoid_: last tag, head version

**Stable version**:
The newest Version of a Project that a Deploy run of one Environment promoted.
_Avoid_: verified version, last good version

**Deployed version**:
The Version that Argo CD is told to run for one Project in one Environment. Desired state: it does not prove that the workload runs it.
_Avoid_: running version, current version

**Deployed state**:
For each Project of an Environment: its Deployed version, its health and its sync.
_Avoid_: Application (the Argo CD resource name only), status (alone)

### Access

**Caller**:
The user or the ServiceAccount whose token a tool call carries.
_Avoid_: client, user (alone), agent

### Runs

**Pipeline**:
The definition of the Tasks that a PipelineRun executes. A Branch names one Pipeline for its Build runs and one for its Review runs.
_Avoid_: pipeline (for one execution), workflow, job definition

**PipelineRun**:
One execution of a Pipeline. Its type is the type of the Pipeline, for example Review, Build or Deploy. A PipelineRun that a Caller starts from a Pipeline by its name has no Project and no Branch.
_Avoid_: run (in names), pipeline (for one execution), job, workflow run

**PipelineRun reference**:
The namespace and the name that identify one PipelineRun.
_Avoid_: run ID, run reference, result ID

**Live PipelineRun**:
A PipelineRun that the cluster holds: in progress, or ended a short time ago.
_Avoid_: active run, current run, Kubernetes run

**Archived PipelineRun**:
An ended PipelineRun that only the run history holds. It can be read, but not stopped or deleted.
_Avoid_: historical run, history record, Tekton Results run

**Review run**:
A PipelineRun that checks one Revision of a change before merge. Its Branch is the target Branch of the change.
_Avoid_: PR run, MR pipeline, check, code review pipeline

**Build run**:
A PipelineRun that builds a Branch and records a Git tag for the result.
_Avoid_: build (alone, for the run), CI run, release

**Deploy run**:
A PipelineRun that deploys one Version of every Project of a Deployment to one Environment.
_Avoid_: deployment (for the run), release, rollout

**AutoDeploy run**:
A Deploy run that the platform starts after a Build run, with no Caller.
_Avoid_: auto run, automatic deployment

**Approval**:
A pause in a Deploy run that a person approves or rejects.
_Avoid_: ApprovalTask (the Kubernetes resource name only), gate, approval step

**Rerun**:
A PipelineRun that a Caller creates from an earlier PipelineRun, its Source run, with the same Pipeline, params, labels and workspaces. The Caller can change params.
_Avoid_: retry, re-trigger, Run again (the Portal button label only)

**Source run**:
The PipelineRun that a Rerun copies.
_Avoid_: original run, parent run

**Task**:
One unit of work in a PipelineRun, with its own status.
_Avoid_: TaskRun (the Kubernetes resource name only), job, stage

**Step**:
One command sequence in a Task, with its own status and log.
_Avoid_: container, command, action

**View**:
The fields that a read of a PipelineRun returns: `basic` for its status and its follow-up, `full` for its Tasks, Steps and results too. The Failure cause is in both when the run failed. The MCP tool defaults to `basic`; the KubeRocketCI API defaults to `full`.
_Avoid_: detail level, verbosity, projection, mode

**Failure cause**:
The failed Task, the failed Step and a log excerpt that explain why a PipelineRun failed.
_Avoid_: reason (alone), error, diagnostics

### Quality

**SCA**:
Software composition analysis: the check of the third-party components of a Branch of a Project for known vulnerabilities and licenses. Dependency-Track holds the results. The KubeRocketCI API and the krci CLI name it `sca`.
_Avoid_: Dependency-Track (the product name only), dependency scan, DT

**SAST**:
Static application security testing: the analysis of the source code of a Branch or a change of a Project for bugs, vulnerabilities and code smells, with its SAST quality gate. SonarQube holds the results. The KubeRocketCI API and the krci CLI name it `sonar`.
_Avoid_: SonarQube (the product name only), Sonar scan, code scan

**Quality gate**:
A pass or fail check that the delivery process of a team sets on a change, a Branch or a promotion to an Environment. The team chooses its parts: a SAST quality gate, SCA findings, autotests, an Approval.
_Avoid_: gate (alone), Sonar gate

**SAST quality gate**:
The conditions on SAST metrics, each with a threshold, that SonarQube evaluates for a Branch or a change. It can be one part of a Quality gate.
_Avoid_: Sonar gate, quality gate (alone, for the SonarQube verdict)

**SCA component**:
A third-party package at one version that a Branch of a Project uses, as SCA lists it.
_Avoid_: component (alone), dependency (alone), library (a Project type)

**SCA finding**:
One known vulnerability of one SCA component, with its analysis state.
_Avoid_: vulnerability (alone), CVE, issue

**SAST issue**:
One problem that SAST found in the source code: a bug, a vulnerability or a code smell, with its rule, severity and place.
_Avoid_: issue (alone), finding, violation
