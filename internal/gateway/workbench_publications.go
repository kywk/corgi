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
	DirectAgentIDs []string                     `json:"direct_agent_ids"`
	Groups         map[string]workbenchGroup    `json:"groups"`
	Agents         map[string]workbenchAgentPin `json:"agents"`
}

type workbenchGroup struct {
	WorkbenchGroupRoute
	Disabled  bool                    `json:"disabled,omitempty"`
	Resources workbenchResourceMounts `json:"resources,omitempty"`
}

type workbenchAgentPin struct {
	CompanyRevision    int64                   `json:"company_revision"`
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
		if pin.CompanyRevision < 1 || pin.AssignmentRevision < 1 {
			return nil, invalid("Company and assignment revisions must be positive")
		}
		if err := pin.Resources.validate(); err != nil {
			return nil, err
		}
	}
	return &settings, nil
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
	publish := workbenchWorkspaceRoute(workbenchPublish, RoleProjectAdmin)
	read := workbenchWorkspaceRoute(workbenchSettingsRead, RoleProjectAdmin, workbenchPublish)
	g.route("GET /v1/admin/workbench/workspaces/{workbench_workspace_id}/projects/{workbench_project_id}/publication", RoleProjectAdmin, "", getWorkbenchPublication, read)
	g.route("GET /v1/admin/workbench/workspaces/{workbench_workspace_id}/projects/{workbench_project_id}/publication/drafts", RoleProjectAdmin, "", listReleaseDrafts, publish)
	g.route("POST /v1/admin/workbench/workspaces/{workbench_workspace_id}/projects/{workbench_project_id}/publication/drafts", RoleProjectAdmin, "workbench.publication.draft.create", createReleaseDraft, publish)
	g.route("GET /v1/admin/workbench/workspaces/{workbench_workspace_id}/projects/{workbench_project_id}/publication/drafts/{draft_id}", RoleProjectAdmin, "", getReleaseDraft, publish)
	g.route("PATCH /v1/admin/workbench/workspaces/{workbench_workspace_id}/projects/{workbench_project_id}/publication/drafts/{draft_id}", RoleProjectAdmin, "workbench.publication.draft.update", updateReleaseDraft, publish)
	g.route("POST /v1/admin/workbench/workspaces/{workbench_workspace_id}/projects/{workbench_project_id}/publication/drafts/{draft_id}/preflight", RoleProjectAdmin, "", preflightReleaseDraft, publish)
	g.route("POST /v1/admin/workbench/workspaces/{workbench_workspace_id}/projects/{workbench_project_id}/publication/drafts/{draft_id}/approve", RoleProjectAdmin, "workbench.publication.approve", approveReleaseDraft, publish)
	g.route("POST /v1/admin/workbench/workspaces/{workbench_workspace_id}/projects/{workbench_project_id}/publication/drafts/{draft_id}/reject", RoleProjectAdmin, "workbench.publication.reject", rejectReleaseDraft, publish)
	g.route("POST /v1/admin/workbench/workspaces/{workbench_workspace_id}/projects/{workbench_project_id}/publication/drafts/{draft_id}/publish", RoleProjectAdmin, "workbench.publication.publish", publishReleaseDraft, publish)
	g.route("GET /v1/admin/workbench/workspaces/{workbench_workspace_id}/projects/{workbench_project_id}/publication/revisions", RoleProjectAdmin, "", listReleaseRevisions, read)
	g.route("GET /v1/admin/workbench/workspaces/{workbench_workspace_id}/projects/{workbench_project_id}/publication/revisions/{revision}", RoleProjectAdmin, "", getReleaseRevision, read)
	g.route("POST /v1/admin/workbench/workspaces/{workbench_workspace_id}/projects/{workbench_project_id}/publication/revisions/{revision}/restore", RoleProjectAdmin, "workbench.publication.draft.restore", restoreReleaseDraft, publish)
	g.route("POST /v1/admin/workbench/workspaces/{workbench_workspace_id}/projects/{workbench_project_id}/publication/effective-resources", RoleProjectAdmin, "", getWorkbenchEffectiveResources, publish)
}

func (op *operation) workbenchPathScope() Scope {
	return Scope{ProjectID: op.request.PathValue("workbench_project_id"), WorkspaceID: op.request.PathValue("workbench_workspace_id")}
}

func (op *operation) workbenchLegacyScope(scope Scope) (Scope, error) {
	var legacy Scope
	err := op.row(`SELECT legacy_project_id,legacy_workspace_id FROM gateway_workbench_scope_mappings
		WHERE project_id=$1 AND workspace_id=$2`, scope.ProjectID, scope.WorkspaceID).Scan(&legacy.ProjectID, &legacy.WorkspaceID)
	return legacy, missing(err)
}

func (op *operation) workbenchReleaseTarget(roles ...Role) (ReleaseTarget, error) {
	scope := op.workbenchPathScope()
	if !validWorkbenchScope(scope) {
		return ReleaseTarget{}, invalid("Invalid Workbench scope")
	}
	legacy, err := op.workbenchLegacyScope(scope)
	if err != nil {
		return ReleaseTarget{}, err
	}
	if err := op.authorize(legacy, roles...); err != nil {
		if errors.Is(err, errForbidden) && op.hasWorkbenchRouteAction() {
			return ReleaseTarget{}, errNotFound
		}
		return ReleaseTarget{}, err
	}
	op.event.ProjectID, op.event.WorkspaceID, op.event.ResourceID = legacy.ProjectID, legacy.WorkspaceID, scope.ProjectID
	return ReleaseTarget{Scope: legacy, AgentID: workbenchPublicationSubject}, nil
}

func (op *operation) projectWorkbenchReleaseTarget(target ReleaseTarget) ReleaseTarget {
	if target.AgentID == workbenchPublicationSubject {
		return ReleaseTarget{Scope: op.workbenchPathScope()}
	}
	return target
}

func (op *operation) projectWorkbenchPublicationRead(v *ReleaseRevision) error {
	if v.Target.AgentID != workbenchPublicationSubject {
		return nil
	}
	scope := op.workbenchPathScope()
	// The read route's translated grants can include settings.read. Determine
	// publishing access from the original grants in this target's scope.
	legacy := v.Target.Scope
	canPublish := slices.ContainsFunc(op.actor.Grants, func(grant Grant) bool {
		return (grant.Role == RolePlatformAdmin || grant.Role == RoleProjectAdmin) && grant.Scope.covers(legacy)
	}) || slices.ContainsFunc(op.actor.workbenchAssignments, func(a workbenchAssignment) bool {
		return a.allows(workbenchPublish) && a.covers(workbenchScope{WorkspaceID: scope.WorkspaceID, ProjectID: scope.ProjectID})
	})
	v.Target = op.projectWorkbenchReleaseTarget(v.Target)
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
	target, err := op.workbenchReleaseTarget(RolePlatformAdmin, RoleProjectAdmin)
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
	return respond(http.StatusOK, v), nil
}

func (op *operation) workbenchPublishedSettings(scope Scope, revision int64) (int64, *workbenchPublicationSettings, error) {
	var actual int64
	var raw []byte
	err := op.row(`SELECT revision,settings FROM gateway_workbench_publications
		WHERE project_id=$1 AND workspace_id=$2 AND ($3::bigint=0 OR revision=$3) ORDER BY revision DESC LIMIT 1`,
		scope.ProjectID, scope.WorkspaceID, revision).Scan(&actual, &raw)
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
	out := WorkbenchPublishedCatalog{Revision: rev, DirectAgentIDs: settings.DirectAgentIDs, Groups: make(map[string]WorkbenchGroupRoute, len(settings.Groups))}
	for id, group := range settings.Groups {
		if !group.Disabled {
			out.Groups[id] = group.WorkbenchGroupRoute
		}
	}
	return out, nil
}

// WorkbenchPublishedCatalog checks the current replacement credential scope
// before returning that Project's published targets.
func (g *Gateway) WorkbenchPublishedCatalog(ctx context.Context, identity WorkbenchConsumerIdentity) (WorkbenchPublishedCatalog, error) {
	tx, now, err := g.transaction(ctx)
	if err != nil {
		return WorkbenchPublishedCatalog{}, err
	}
	defer tx.Rollback()
	op := operation{ctx: ctx, tx: tx, now: now, gateway: g}
	if _, _, err := op.workbenchConsumerScope(identity); err != nil {
		return WorkbenchPublishedCatalog{}, err
	}
	return op.workbenchPublishedCatalog(identity.Scope)
}

// WorkbenchAttemptConfiguration combines the publication pin and a runtime
// snapshot. Persist this result in the same transaction as attempt admission.
type WorkbenchAttemptConfiguration struct {
	PublicationRevision int64                `json:"publication_revision"`
	Target              WorkbenchTarget      `json:"target"`
	Snapshot            CompanyAgentSnapshot `json:"agent_snapshot"`
	legacyScope         Scope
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
	legacy, err := op.workbenchLegacyScope(scope)
	if err != nil {
		return WorkbenchAttemptConfiguration{}, err
	}
	p, _, err := op.workbenchReleaseProject(legacy)
	if err != nil {
		return WorkbenchAttemptConfiguration{}, err
	}
	return op.workbenchConfiguration(p, legacy, settings, current, target, agentID, admittedAt)
}

func getWorkbenchEffectiveResources(op *operation) (reply, error) {
	if _, err := op.workbenchReleaseTarget(RolePlatformAdmin, RoleProjectAdmin); err != nil {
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
	config, err := op.resolveWorkbenchAttempt(op.workbenchPathScope(), body.Target, body.AgentID, 0, time.Time{})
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
	}{op.workbenchPathScope(), config.PublicationRevision, config.Target, s.AgentID, s.AgentRevision, s.AssignmentRevision, manifest, s.ResourcePolicy}), nil
}

func (op *operation) workbenchReleaseProject(legacy Scope) (Project, int64, error) {
	p, err := op.project(legacy.ProjectID)
	if err != nil {
		return p, 0, err
	}
	var enabled bool
	var version int64
	err = op.row(`SELECT enabled,release_version FROM gateway_workspaces WHERE project_id=$1 AND id=$2`,
		legacy.ProjectID, legacy.WorkspaceID).Scan(&enabled, &version)
	if err != nil {
		return p, 0, missing(err)
	}
	if !enabled || !slices.Contains(p.Policy.WorkspaceIDs, legacy.WorkspaceID) {
		return p, version, errPolicy
	}
	return p, version, nil
}

func (op *operation) workbenchPinnedAssignment(legacy Scope, agentID string, pin workbenchAgentPin) (WorkspaceAgentAssignment, error) {
	current, err := op.workspaceAgent(legacy.ProjectID, legacy.WorkspaceID, agentID)
	if err != nil {
		return current, err
	}
	if !current.Agent.Enabled {
		return current, errNotFound
	}
	var companyRaw, assignmentRaw []byte
	err = op.row(`SELECT company.settings, assignment.settings
		FROM gateway_release_revisions assignment
		JOIN gateway_release_catalog_scopes link ON link.project_id=assignment.project_id
			AND link.workspace_id=assignment.workspace_id AND link.agent_id=assignment.agent_id AND link.revision=$4
		JOIN gateway_release_revisions company ON company.project_id='' AND company.workspace_id=''
			AND company.agent_id=assignment.agent_id AND company.revision=link.revision
		WHERE assignment.project_id=$1 AND assignment.workspace_id=$2 AND assignment.agent_id=$3
			AND assignment.revision=$5 AND assignment.settings IS NOT NULL AND company.settings IS NOT NULL
			AND NOT EXISTS (SELECT 1 FROM gateway_release_revisions removed WHERE removed.project_id=assignment.project_id
				AND removed.workspace_id=assignment.workspace_id AND removed.agent_id=assignment.agent_id
				AND removed.revision>assignment.revision AND removed.settings IS NULL)`,
		legacy.ProjectID, legacy.WorkspaceID, agentID, pin.CompanyRevision, pin.AssignmentRevision).Scan(&companyRaw, &assignmentRaw)
	if err != nil {
		return current, missing(err)
	}
	company, err := decodeReleaseSettings(ReleaseTarget{AgentID: agentID}, companyRaw)
	if err != nil {
		return current, err
	}
	assignment, err := decodeReleaseSettings(ReleaseTarget{Scope: legacy, AgentID: agentID}, assignmentRaw)
	if err != nil {
		return current, err
	}
	if !company.agent.Enabled {
		return current, errNotFound
	}
	s := *assignment.assignment
	s.Agent, s.Agent.Revision, s.Revision = *company.agent, pin.CompanyRevision, pin.AssignmentRevision
	if s.AllowProjectCustomization && !current.AllowProjectCustomization && (s.Customization.DomainInstructions != "" ||
		s.Customization.Skills != nil || s.Customization.Resources != nil) {
		return current, errPolicy
	}
	if s.Customization.Resources != nil {
		permitted := s
		permitted.ResourceDelegation = current.ResourceDelegation
		if err := validateAssignmentResourceDelegation(&permitted); err != nil {
			return current, err
		}
	}
	return s, nil
}

// The legacy submission keeps its v1 snapshot. A currently published direct
// alias can still impose an active Workbench resource fence on that entry.
func (op *operation) workbenchLegacyResourceFence(p Project, workspaceID, agentID string, replay bool) error {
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
	if err := op.checkWorkbenchResourcePins(p.ID, pin.Resources.references(), time.Time{}, replay); err != nil {
		return err
	}
	assignment, err := op.workbenchPinnedAssignment(Scope{p.ID, workspaceID}, agentID, pin)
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
