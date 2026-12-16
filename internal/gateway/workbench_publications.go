package gateway

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/whippet/corgi/internal/agentchat"
	"github.com/whippet/corgi/internal/agentresources"
)

const workbenchPublicationSubject = "@workbench-publication"

// WorkbenchTarget identifies the published entry requested by the consumer.
type WorkbenchTarget struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

func (t WorkbenchTarget) valid() bool {
	return (t.Type == "agent" || t.Type == "group") && validID(t.ID)
}

type WorkbenchGroupRoute struct {
	Strategy string   `json:"strategy"`
	AgentIDs []string `json:"agent_ids"`
}

// WorkbenchPublishedCatalog is the discovery projection. Configuration bodies
// and member resource pins are only available to the authorized dispatcher.
type WorkbenchPublishedCatalog struct {
	Revision       int64                          `json:"revision"`
	DirectAgentIDs []string                       `json:"direct_agent_ids"`
	Groups         map[string]WorkbenchGroupRoute `json:"groups"`
}

type workbenchPublicationSettings struct {
	Aliases        []publicationBinding         `json:"aliases,omitempty"`
	DirectAgentIDs []string                     `json:"direct_agent_ids"`
	Groups         map[string]workbenchGroup    `json:"groups"`
	Agents         map[string]workbenchAgentPin `json:"agents"`
}

type workbenchGroup struct {
	AllowFailover bool `json:"allow_failover,omitempty"`
	WorkbenchGroupRoute
	Disabled  bool                    `json:"disabled,omitempty"`
	Resources workbenchResourceMounts `json:"resources,omitempty"`
}

type workbenchAgentPin struct {
	RemoteRevision     int64                   `json:"remote_revision,omitempty"`
	Contract           *PublicationContract    `json:"contract,omitempty"`
	CompanyRevision    int64                   `json:"company_revision,omitempty"`
	AssignmentRevision int64                   `json:"assignment_revision"`
	Resources          workbenchResourceMounts `json:"resources,omitempty"`
}

func decodeWorkbenchPublication(raw json.RawMessage) (*workbenchPublicationSettings, error) {
	if !agentchat.JSONObject(raw) {
		return nil, invalid("Publication settings must be an object")
	}
	var settings workbenchPublicationSettings
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&settings); err != nil || settings.DirectAgentIDs == nil || settings.Groups == nil || settings.Agents == nil {
		return nil, invalid("Publication requires direct_agent_ids, groups, and agents")
	}
	if len(settings.Groups)+len(settings.DirectAgentIDs) > 64 || len(settings.Agents) > 64 {
		return nil, invalid("A publication supports up to 64 targets and 64 Agents")
	}
	used := make(map[string]bool, len(settings.Agents))
	add := func(ids []string) error {
		seen := make(map[string]bool, len(ids))
		for _, id := range ids {
			if !validID(id) || seen[id] {
				return invalid("Invalid or duplicate publication Agent ID")
			}
			if _, ok := settings.Agents[id]; !ok {
				return invalid("Each published Agent or Group member requires a pin in agents")
			}
			seen[id], used[id] = true, true
		}
		return nil
	}
	if err := add(settings.DirectAgentIDs); err != nil {
		return nil, err
	}
	paths := len(settings.DirectAgentIDs)
	for id, group := range settings.Groups {
		if !validID(id) || (group.Strategy != "ordered" && group.Strategy != "round_robin") || len(group.AgentIDs) == 0 {
			return nil, invalid("A published Group requires a valid ID, strategy and Agent members")
		}
		paths += len(group.AgentIDs)
		if paths > 128 {
			return nil, invalid("A publication supports up to 128 Agent paths")
		}
		if err := add(group.AgentIDs); err != nil {
			return nil, err
		}
		if err := group.Resources.validate(); err != nil {
			return nil, err
		}
	}
	if len(used) != len(settings.Agents) {
		return nil, invalid("Each Agent pin must appear in the publication")
	}
	for _, pin := range settings.Agents {
		if pin.AssignmentRevision < 1 || pin.CompanyRevision < 0 || pin.RemoteRevision < 0 || (pin.CompanyRevision == 0) == (pin.RemoteRevision == 0) {
			return nil, invalid("Pin an assignment and exactly one company or remote revision")
		}
		if err := pin.Resources.validate(); err != nil {
			return nil, err
		}
	}
	return &settings, settings.validateAliases()
}

func (p *workbenchPublicationSettings) members(target WorkbenchTarget) []string {
	switch target.Type {
	case "agent":
		if slices.Contains(p.DirectAgentIDs, target.ID) {
			return []string{target.ID}
		}
	case "group":
		return p.Groups[target.ID].AgentIDs
	}
	return nil
}

func (g *Gateway) workbenchPublicationRoutes() {
	const target = "/v1/admin/workspaces/{workspace_id}/projects/{project_id}/publications/{alias}/availability"
	g.route("GET "+target, availabilityRead, "", projectAvailability)
	g.route("PUT "+target, workbenchPublish, "publication.availability.update", projectAvailability)
	const readGate Gate = availabilityRead
	g.route("GET /v1/admin/workspaces/{workspace_id}/projects/{project_id}/publication", readGate, "", getWorkbenchPublication)
	g.route("GET /v1/admin/workspaces/{workspace_id}/projects/{project_id}/publication/drafts", workbenchPublish, "", listReleaseDrafts)
	g.route("POST /v1/admin/workspaces/{workspace_id}/projects/{project_id}/publication/drafts", workbenchPublish, "workbench.publication.draft.create", createReleaseDraft)
	g.route("GET /v1/admin/workspaces/{workspace_id}/projects/{project_id}/publication/drafts/{draft_id}", workbenchPublish, "", getReleaseDraft)
	g.route("PATCH /v1/admin/workspaces/{workspace_id}/projects/{project_id}/publication/drafts/{draft_id}", workbenchPublish, "workbench.publication.draft.update", updateReleaseDraft)
	g.route("POST /v1/admin/workspaces/{workspace_id}/projects/{project_id}/publication/drafts/{draft_id}/preflight", workbenchPublish, "", preflightReleaseDraft)
	g.route("POST /v1/admin/workspaces/{workspace_id}/projects/{project_id}/publication/drafts/{draft_id}/approve", workbenchPublish, "workbench.publication.approve", approveReleaseDraft)
	g.route("POST /v1/admin/workspaces/{workspace_id}/projects/{project_id}/publication/drafts/{draft_id}/reject", workbenchPublish, "workbench.publication.reject", rejectReleaseDraft)
	g.route("POST /v1/admin/workspaces/{workspace_id}/projects/{project_id}/publication/drafts/{draft_id}/publish", workbenchPublish, "workbench.publication.publish", publishReleaseDraft)
	g.route("GET /v1/admin/workspaces/{workspace_id}/projects/{project_id}/publication/revisions", readGate, "", listReleaseRevisions)
	g.route("GET /v1/admin/workspaces/{workspace_id}/projects/{project_id}/publication/revisions/{revision}", readGate, "", getReleaseRevision)
	g.route("POST /v1/admin/workspaces/{workspace_id}/projects/{project_id}/publication/revisions/{revision}/restore", workbenchPublish, "workbench.publication.draft.restore", restoreReleaseDraft)
	g.route("POST /v1/admin/workspaces/{workspace_id}/projects/{project_id}/publication/effective-resources", workbenchPublish, "", getWorkbenchEffectiveResources)
}

func (op *operation) workbenchReleaseTarget() (ReleaseTarget, error) {
	p, err := op.pathProject(string(op.gate))
	if err != nil {
		return ReleaseTarget{}, err
	}
	op.event.ResourceID = p.ID
	return ReleaseTarget{
		Scope: Scope{WorkspaceID: p.WorkspaceID, ProjectID: p.ID}, AgentID: workbenchPublicationSubject,
	}, op.checkProjectManagement(p)
}

func publicReleaseTarget(target ReleaseTarget) ReleaseTarget {
	if target.AgentID == workbenchPublicationSubject {
		return ReleaseTarget{Scope: target.Scope}
	}
	return target
}

func (op *operation) projectWorkbenchPublicationRead(v *ReleaseRevision) error {
	if v.Target.AgentID != workbenchPublicationSubject {
		return nil
	}
	canPublish := len(op.assignmentsFor([]string{workbenchPublish}, v.Target.Scope)) != 0
	v.Target = publicReleaseTarget(v.Target)
	if canPublish {
		return nil
	}
	v.Preflight, v.Review, v.DraftID, v.DraftVersion = nil, nil, "", 0
	if v.Settings == nil {
		return nil
	}
	settings, err := decodeWorkbenchPublication(v.Settings)
	if err != nil {
		return err
	}
	for id, group := range settings.Groups {
		group.Resources = workbenchResourceMounts{}
		settings.Groups[id] = group
	}
	for id, agent := range settings.Agents {
		agent.Resources = workbenchResourceMounts{}
		settings.Agents[id] = agent
	}
	v.Settings = releaseSettings{publication: settings}.json()
	return nil
}

func getWorkbenchPublication(op *operation) (reply, error) {
	target, err := op.workbenchReleaseTarget()
	if err != nil {
		return reply{}, err
	}
	v, err := op.latestReleaseRevision(target)
	if err != nil {
		return reply{}, err
	}
	if v.Revision == 0 {
		return reply{}, errNotFound
	}
	if err := op.projectWorkbenchPublicationRead(&v); err != nil {
		return reply{}, err
	}
	entries, err := op.effectivePublications(target.Scope, "")
	if err != nil {
		return reply{}, err
	}
	if len(entries) == 0 {
		return respond(http.StatusOK, v), nil
	}
	return respond(http.StatusOK, struct {
		ReleaseRevision
		Publications []EffectivePublication `json:"publications"`
	}{v, entries}), nil
}

func (op *operation) workbenchPublishedSettings(scope Scope, revision int64) (int64, *workbenchPublicationSettings, error) {
	var actual int64
	var raw []byte
	err := op.row(`SELECT revision,settings FROM gateway_release_revisions
		WHERE workspace_id=$1 AND project_id=$2 AND agent_id=$3 AND ($4::bigint=0 OR revision=$4)
		ORDER BY revision DESC LIMIT 1`,
		scope.WorkspaceID, scope.ProjectID, workbenchPublicationSubject, revision).Scan(&actual, &raw)
	if err != nil {
		return 0, nil, missing(err)
	}
	settings, err := decodeWorkbenchPublication(raw)
	return actual, settings, err
}

func (op *operation) workbenchPublishedCatalog(scope Scope) (WorkbenchPublishedCatalog, error) {
	rev, settings, err := op.workbenchPublishedSettings(scope, 0)
	if err != nil {
		return WorkbenchPublishedCatalog{}, err
	}
	// The generic dispatcher only has a managed model executor.
	managed := func(ids []string) []string {
		return slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return settings.Agents[id].RemoteRevision != 0 })
	}
	out := WorkbenchPublishedCatalog{Revision: rev, DirectAgentIDs: managed(settings.DirectAgentIDs), Groups: make(map[string]WorkbenchGroupRoute, len(settings.Groups))}
	for id, group := range settings.Groups {
		group.AgentIDs = managed(group.AgentIDs)
		if !group.Disabled && len(group.AgentIDs) > 0 {
			out.Groups[id] = group.WorkbenchGroupRoute
		}
	}
	return out, nil
}

// WorkbenchPublishedCatalog checks the consumer credential scope before
// returning the Project's published targets.
func (g *Gateway) WorkbenchPublishedCatalog(ctx context.Context, identity WorkbenchConsumerIdentity) (WorkbenchPublishedCatalog, error) {
	tx, now, err := g.transaction(ctx)
	if err != nil {
		return WorkbenchPublishedCatalog{}, err
	}
	defer tx.Rollback()
	op := operation{ctx: ctx, tx: tx, now: now, gateway: g}
	p, err := op.consumerKeyProject(identity)
	if err != nil {
		return WorkbenchPublishedCatalog{}, err
	}
	return op.workbenchPublishedCatalog(Scope{WorkspaceID: p.WorkspaceID, ProjectID: p.ID})
}

// WorkbenchAttemptConfiguration combines the publication pin and a runtime
// snapshot. Persist this result in the same transaction as attempt admission.
type WorkbenchAttemptConfiguration struct {
	PublicationRevision int64                `json:"publication_revision"`
	Target              WorkbenchTarget      `json:"target"`
	Snapshot            CompanyAgentSnapshot `json:"agent_snapshot"`
	scope               Scope
}

// resolveWorkbenchAttempt runs under the Gateway transaction after PW06 has
// authorized the consumer and selected a candidate. An existing task supplies
// its original publication revision and admission time. The current Group
// state and membership still gate retries before resolving the pinned version.
func (op *operation) resolveWorkbenchAttempt(scope Scope, target WorkbenchTarget, agentID string, revision int64, admittedAt time.Time) (WorkbenchAttemptConfiguration, error) {
	if !validWorkbenchScope(scope) || !target.valid() || !validID(agentID) || revision < 0 {
		return WorkbenchAttemptConfiguration{}, invalid("Invalid Workbench attempt selector")
	}
	if (revision == 0) != admittedAt.IsZero() || admittedAt.After(op.now) {
		return WorkbenchAttemptConfiguration{}, invalid("An existing task requires its publication revision and admission time")
	}
	current, settings, err := op.workbenchPublishedSettings(scope, 0)
	if err != nil {
		return WorkbenchAttemptConfiguration{}, err
	}
	if target.Type == "group" && settings.Groups[target.ID].Disabled {
		return WorkbenchAttemptConfiguration{}, errNotFound
	}
	if !slices.Contains(settings.members(target), agentID) {
		return WorkbenchAttemptConfiguration{}, errNotFound
	}
	if revision > 0 && revision != current {
		current, settings, err = op.workbenchPublishedSettings(scope, revision)
		if err != nil {
			return WorkbenchAttemptConfiguration{}, err
		}
	}
	p, _, err := op.workbenchProjectForExecution(scope, !admittedAt.IsZero())
	if err != nil {
		return WorkbenchAttemptConfiguration{}, err
	}
	return op.workbenchConfiguration(p, scope, settings, current, target, agentID, admittedAt)
}

func getWorkbenchEffectiveResources(op *operation) (reply, error) {
	target, err := op.workbenchReleaseTarget()
	if err != nil {
		return reply{}, err
	}
	var body struct {
		Target  WorkbenchTarget `json:"target"`
		AgentID string          `json:"agent_id,omitempty"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if body.Target.Type == "agent" && body.AgentID == "" {
		body.AgentID = body.Target.ID
	}
	config, err := op.resolveWorkbenchAttempt(target.Scope, body.Target, body.AgentID, 0, time.Time{})
	if err != nil {
		return reply{}, err
	}
	s := config.Snapshot
	var manifest *agentresources.Manifest
	if s.Resources != nil {
		metadata := s.Resources.Metadata()
		manifest = &metadata
	}
	return respond(http.StatusOK, struct {
		Scope               Scope                          `json:"scope"`
		PublicationRevision int64                          `json:"publication_revision"`
		Target              WorkbenchTarget                `json:"target"`
		AgentID             string                         `json:"agent_id"`
		CompanyRevision     int64                          `json:"company_revision"`
		AssignmentRevision  int64                          `json:"assignment_revision"`
		ResourceManifest    *agentresources.Manifest       `json:"agent_resources"`
		ResourcePolicy      *agentresources.PolicySnapshot `json:"agent_resource_policy,omitempty"`
	}{target.Scope, config.PublicationRevision, config.Target, s.AgentID, s.AgentRevision, s.AssignmentRevision, manifest, s.ResourcePolicy}), nil
}

// A transferred child has exactly one approved Agent. Rebuild that
// candidate from its pinned release without consulting the next epoch's
// catalog. Live workspace, grant, provider and resource checks still apply.
func (op *operation) acceptedCandidate(t taskState, d workbenchDispatchState, closed bool) (workbenchCandidate, error) {
	if !closed {
		return op.resolveWorkbenchCandidate(d.Scope, d.Target, t.AgentID, d.Revision, t.CreatedAt)
	}
	if d.Target.Type != "agent" || d.Target.ID != t.AgentID || d.Revision <= 0 || t.CreatedAt.IsZero() || op.gateway.workbenchDispatch == nil {
		return workbenchCandidate{}, errPolicy
	}
	p, err := op.project(t.WorkspaceID, t.ProjectID)
	if err != nil {
		return workbenchCandidate{}, err
	}
	if !p.subproject {
		return workbenchCandidate{}, errPolicy
	}
	p.PolicyVersion = t.PolicyVersion
	rev, settings, err := op.workbenchPublishedSettings(d.Scope, d.Revision)
	if err != nil {
		return workbenchCandidate{}, err
	}
	config, err := op.workbenchConfiguration(p, d.Scope, settings, rev, d.Target, t.AgentID, t.CreatedAt)
	if err != nil {
		return workbenchCandidate{}, err
	}
	model, err := op.gateway.workbenchDispatch.binding(op, d.Scope, config.Snapshot)
	return workbenchCandidate{WorkbenchAttemptConfiguration: config, Model: model}, err
}

func (op *operation) workbenchReleaseProject(scope Scope) (Project, int64, error) {
	return op.workbenchProjectForExecution(scope, false)
}

func (op *operation) workbenchProjectForExecution(scope Scope, admitted bool) (Project, int64, error) {
	p, err := op.project(scope.WorkspaceID, scope.ProjectID)
	if err != nil {
		return p, 0, err
	}
	w, err := op.workspaceRecord(scope.WorkspaceID)
	if err != nil {
		return p, 0, err
	}
	var version int64
	if err := op.row(`SELECT release_version FROM gateway_projects WHERE workspace_id=$1 AND id=$2`,
		scope.WorkspaceID, scope.ProjectID).Scan(&version); err != nil {
		return p, 0, missing(err)
	}
	// A child must be able to prepare its first publication before the
	// independent binding approval activates it. Execution checks stay closed.
	preparing := p.Status == projectSuspended && p.subproject && op.gate == workbenchPublish && op.subprojectResourceWrite(scope.WorkspaceID)
	// Only a previously admitted task carries a nonzero admission time
	// and pinned revision. Publication and new dispatch still require a live project.
	settling := admitted && p.subproject && p.Status == projectArchived
	if (p.Status != projectActive && !preparing && !settling) || w.Status != workspaceActive {
		return p, version, errPolicy
	}
	return p, version, nil
}

func (op *operation) workbenchPinnedAssignment(scope Scope, agentID string, pin workbenchAgentPin) (WorkspaceAgentAssignment, error) {
	if pin.RemoteRevision != 0 {
		return WorkspaceAgentAssignment{}, errNotFound
	}
	current, err := op.workspaceAgent(scope.ProjectID, scope.WorkspaceID, agentID)
	if err != nil {
		return current, err
	}
	if !current.grantEnabled || !current.Agent.Enabled {
		return current, errNotFound
	}
	var companyRaw, assignmentRaw []byte
	err = op.row(`SELECT company.settings, assignment.settings
		FROM gateway_release_revisions assignment
		JOIN gateway_release_catalog_scopes link ON link.project_id=assignment.project_id
			AND link.workspace_id=assignment.workspace_id AND link.agent_id=assignment.agent_id AND link.revision=$4
		JOIN gateway_release_revisions company ON company.workspace_id IS NULL AND company.project_id IS NULL
			AND company.agent_id=assignment.agent_id AND company.revision=link.revision
		WHERE assignment.project_id=$1 AND assignment.workspace_id=$2 AND assignment.agent_id=$3
			AND assignment.revision=$5 AND assignment.settings IS NOT NULL AND company.settings IS NOT NULL
			AND NOT EXISTS (SELECT 1 FROM gateway_release_revisions removed WHERE removed.project_id=assignment.project_id
				AND removed.workspace_id=assignment.workspace_id AND removed.agent_id=assignment.agent_id
				AND removed.revision>assignment.revision AND removed.settings IS NULL)`,
		scope.ProjectID, scope.WorkspaceID, agentID, pin.CompanyRevision, pin.AssignmentRevision).Scan(&companyRaw, &assignmentRaw)
	if err != nil {
		return current, missing(err)
	}
	company, err := decodeReleaseSettings(ReleaseTarget{AgentID: agentID}, companyRaw)
	if err != nil {
		return current, err
	}
	assignment, err := decodeReleaseSettings(ReleaseTarget{Scope: scope, AgentID: agentID}, assignmentRaw)
	if err != nil {
		return current, err
	}
	if !company.agent.Enabled {
		return current, errNotFound
	}
	s := *assignment.assignment
	if s.ProviderModelRef != company.agent.providerModel() {
		return current, errNotFound
	}
	s.Agent, s.Agent.Revision, s.Revision = *company.agent, pin.CompanyRevision, pin.AssignmentRevision
	if s.AllowProjectCustomization && !current.AllowProjectCustomization && (s.Customization.DomainInstructions != "" ||
		s.Customization.Skills != nil || s.Customization.Resources != nil) {
		return current, errPolicy
	}
	if s.Customization.Resources != nil || s.Customization.DomainInstructions != "" {
		permitted := s
		permitted.ResourceDelegation = current.ResourceDelegation
		if err := validateAssignmentResourceDelegation(&permitted); err != nil {
			return current, err
		}
	}
	return s, nil
}

// A published direct target also gates direct task submissions for its Agent.
func (op *operation) directAgentResourceFence(p Project, workspaceID, agentID string, replay bool) error {
	var raw []byte
	err := op.row(`SELECT settings FROM gateway_release_revisions
		WHERE project_id=$1 AND workspace_id=$2 AND agent_id=$3 ORDER BY revision DESC LIMIT 1`,
		p.ID, workspaceID, workbenchPublicationSubject).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	settings, err := decodeWorkbenchPublication(raw)
	if err != nil || !slices.Contains(settings.DirectAgentIDs, agentID) {
		return err
	}
	pin := settings.Agents[agentID]
	scope := Scope{WorkspaceID: workspaceID, ProjectID: p.ID}
	if err := op.checkWorkbenchResourcePins(scope, pin.Resources.references(), time.Time{}, replay); err != nil {
		return err
	}
	assignment, err := op.workbenchPinnedAssignment(scope, agentID, pin)
	var fault *apiError
	if errors.As(err, &fault) && (fault.Code == errNotFound.Code || fault.Code == errPolicy.Code) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = op.resolveAgentResources(p, assignment)
	if errors.As(err, &fault) && fault.status < 500 {
		if fault.Code == errResourcePolicyResolutionEmergency.Code || fault.Code == errResourceRevoked.Code && !replay {
			return err
		}
		return nil
	}
	return err
}
