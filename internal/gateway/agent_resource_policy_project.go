package gateway

import (
	"cmp"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/lib/pq"
	"github.com/whippet/corgi/internal/agentresources"
)

const (
	effectiveProjectResourcesPath = "/v1/admin/projects/{project_id}/effective-agent-resources"
	projectResourceMigrationPath  = "/v1/admin/projects/{project_id}/agent-resource-policy-migration"

	projectResourcePolicyLegacy   = "legacy"
	projectResourcePolicyEnforced = "enforced"
)

type projectResourcePolicyMode struct {
	Mode    string `json:"mode"`
	Version int64  `json:"migration_version"`
}

func (op *operation) projectResourcePolicyMode(projectID string) (projectResourcePolicyMode, error) {
	var mode projectResourcePolicyMode
	err := op.row(`SELECT mode,version FROM gateway_agent_resource_policy_project_modes WHERE project_id=$1`, projectID).
		Scan(&mode.Mode, &mode.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return projectResourcePolicyMode{Mode: projectResourcePolicyLegacy}, nil
	}
	return mode, err
}

func (op *operation) initializeProjectResourcePolicy(projectID string) error {
	if !op.gateway.agentResourcePolicyEnforcementEnabled {
		return nil
	}
	actor, err := json.Marshal(op.actor.Actor)
	if err != nil {
		return err
	}
	_, err = op.exec(`INSERT INTO gateway_agent_resource_policy_project_modes
		(project_id,mode,version,actor,reason,updated_at) VALUES ($1,'enforced',1,$2,'inherit_baseline',$3)`,
		projectID, actor, op.now)
	return err
}

func (g *Gateway) projectResourcePolicyRoutes() {
	g.route("GET /v1/admin/projects/{project_id}/effective-agent-resources", workbenchAgentWrite, "", listEffectiveProjectResources)
	g.route("PUT /v1/admin/projects/{project_id}/effective-agent-resources/{resource_id}/selection", workbenchAgentWrite, "agent_resource_policy.selection.put", putProjectResourceSelection)
	g.route("POST /v1/admin/projects/{project_id}/agent-resource-policy-migration/preview", gateSession, "agent_resource_policy.migration.preview", previewProjectResourceMigration)
	g.route("GET /v1/admin/projects/{project_id}/agent-resource-policy-migration/preview/{preview_id}", gateSession, "", getProjectResourceMigration)
	g.route("POST /v1/admin/projects/{project_id}/agent-resource-policy-migration/activate", gateSession, "agent_resource_policy.migration.activate", activateProjectResourceMigration)
}

func (op *operation) projectResourcePolicyAccess() (Project, RoleAssignment, error) {
	scope := Scope{ProjectID: op.request.PathValue("project_id")}
	if !scope.valid() {
		return Project{}, RoleAssignment{}, errNotFound
	}
	if err := op.authorize(gateSession, scope); err != nil {
		return Project{}, RoleAssignment{}, err
	}
	p, err := op.managedProject()
	if err != nil {
		return p, RoleAssignment{}, err
	}
	for _, grant := range op.assignmentsWithRole(workbenchSuperadmin, workbenchWorkspaceAdmin) {
		if !grant.Scope.covers(scope) {
			continue
		}
		if op.namedReleaseActor() {
			revoked, err := op.projectResourcePolicyGrantRevoked(op.actor.Actor.ID, grant)
			if err != nil {
				return p, RoleAssignment{}, err
			}
			if revoked {
				continue
			}
		}
		if op.event.Actor != nil {
			op.event.Actor.Role = grant.Role
		}
		return p, grant, nil
	}
	return p, RoleAssignment{}, errForbidden
}

func (op *operation) projectResourcePolicyGrantRevoked(actorID string, grant RoleAssignment) (bool, error) {
	var revoked bool
	err := op.row(`SELECT EXISTS (SELECT 1 FROM gateway_admin_grant_revocations WHERE actor_id=$1
		AND role=$2 AND project_id=$3 AND workspace_id=$4 AND permission='')`,
		actorID, grant.Role, grant.Scope.ProjectID, grant.Scope.WorkspaceID).Scan(&revoked)
	return revoked, err
}

type projectResourceScopedActor struct {
	Actor
	Scope *Scope `json:"scope,omitempty"`
}

// ProjectID identifies the audit target. Record separately whether the grant
// authorizing that action covered the platform or just the target Project.
func projectResourceGrantScopeID(scope Scope) string {
	if scope.ProjectID == "" {
		return "grant:global"
	}
	return "grant:project"
}

type projectResourceSelection struct {
	Value          string                     `json:"selection"`
	Version        int64                      `json:"selection_version"`
	PolicyRevision int64                      `json:"policy_revision"`
	Actor          projectResourceScopedActor `json:"actor"`
	Reason         string                     `json:"reason"`
}

type projectResourcePolicyRule struct {
	ID          string                            `json:"resource_id"`
	Kind        string                            `json:"kind"`
	Revision    int64                             `json:"policy_revision"`
	Source      string                            `json:"policy_source"`
	Rule        agentresources.PlatformPolicyRule `json:"rule"`
	Legacy      bool                              `json:"legacy_resource"`
	Selection   projectResourceSelection          `json:"selection"`
	Emergencies []projectResourcePolicyEmergency  `json:"emergencies"`
}

type projectResourcePolicyEmergency struct {
	ID   string                            `json:"id"`
	Rule agentresources.PlatformPolicyRule `json:"rule"`
}

// Read only the requested Project's rule. In particular, the query cannot
// return an override or a selection for another Project.
func (op *operation) projectResourcePolicyRules(projectID, kind, resourceID string) ([]projectResourcePolicyRule, error) {
	rows, err := op.rows(`SELECT r.id,r.kind,COALESCE(c.revision,0),
		CASE WHEN o.rule IS NULL THEN 'baseline' ELSE 'project_override' END,
		COALESCE(o.rule,v.baseline,'{"state":"blocked"}'::jsonb),c.legacy_resource,
		COALESCE(s.selection,'inherit'),COALESCE(s.selection_version,0),COALESCE(s.policy_revision,0),s.actor,COALESCE(s.reason,''),
		COALESCE((SELECT jsonb_agg(jsonb_build_object('id',b.operation_id,
			'rule',COALESCE(eo.rule,ev.baseline,'{"state":"blocked"}'::jsonb)) ORDER BY b.operation_id COLLATE "C")
			FROM gateway_agent_resource_policy_emergency_blocks b
			JOIN gateway_agent_resource_policy_emergencies e ON e.id=b.operation_id AND e.resource_id=b.resource_id
			LEFT JOIN gateway_agent_resource_policy_versions ev ON ev.resource_id=b.resource_id AND ev.revision=e.policy_revision
			LEFT JOIN gateway_agent_resource_policy_project_overrides eo ON eo.resource_id=b.resource_id
				AND eo.policy_revision=e.policy_revision AND eo.project_id=$1
			WHERE b.resource_id=r.id AND (b.project_id IS NULL OR b.project_id=$1) AND b.restored_by_revision IS NULL),'[]'::jsonb)
		FROM gateway_agent_resource_policy_current c
		JOIN gateway_agent_resources r ON r.id=c.resource_id
		LEFT JOIN gateway_agent_resource_policy_versions v ON v.resource_id=c.resource_id AND v.revision=c.revision
		LEFT JOIN gateway_agent_resource_policy_project_overrides o ON o.resource_id=c.resource_id
			AND o.policy_revision=c.revision AND o.project_id=$1
		LEFT JOIN gateway_agent_resource_policy_selections s ON s.resource_id=c.resource_id AND s.project_id=$1
		WHERE r.project_id IS NULL AND ($2='' OR r.kind=$2) AND ($3='' OR r.id=$3)
		ORDER BY r.kind COLLATE "C",r.id COLLATE "C"`, projectID, kind, resourceID)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (projectResourcePolicyRule, error) {
		var rule projectResourcePolicyRule
		var ruleJSON, actorJSON, emergenciesJSON []byte
		s := &rule.Selection
		if err := row.Scan(&rule.ID, &rule.Kind, &rule.Revision, &rule.Source, &ruleJSON, &rule.Legacy,
			&s.Value, &s.Version, &s.PolicyRevision, &actorJSON, &s.Reason, &emergenciesJSON); err != nil {
			return rule, err
		}
		if len(actorJSON) != 0 {
			if err := json.Unmarshal(actorJSON, &s.Actor); err != nil {
				return rule, err
			}
		}
		if err := json.Unmarshal(ruleJSON, &rule.Rule); err != nil {
			return rule, err
		}
		return rule, json.Unmarshal(emergenciesJSON, &rule.Emergencies)
	})
}

func (op *operation) projectResourcePolicyAssignments(p Project) ([]WorkspaceAgentAssignment, error) {
	rows, err := op.rows(`SELECT id FROM gateway_workspaces
		WHERE project_id=$1 AND enabled AND id=ANY($2::text[]) ORDER BY id COLLATE "C"`, p.ID, pq.Array(p.Policy.WorkspaceIDs))
	if err != nil {
		return nil, err
	}
	workspaces, err := collect(rows, func(row scanner) (string, error) {
		var id string
		err := row.Scan(&id)
		return id, err
	})
	if err != nil {
		return nil, err
	}
	assignments := []WorkspaceAgentAssignment{}
	for _, workspace := range workspaces {
		current, err := op.workspaceAgents(p.ID, workspace)
		if err != nil {
			return nil, err
		}
		for _, a := range current {
			if a.Agent.Enabled && a.Agent.allowedBy(p.Policy) {
				assignments = append(assignments, a)
			}
		}
	}
	return assignments, nil
}

type projectResourceIdentity struct {
	ResourceID string `json:"resource_id"`
	Kind       string `json:"kind"`
	Name       string `json:"name"`
	Purpose    string `json:"purpose"`
}

type effectiveProjectResource struct {
	projectResourceIdentity
	Mode             string                             `json:"mode"`
	State            agentresources.PlatformPolicyState `json:"state"`
	ResourceRevision int64                              `json:"resource_revision"`
	PolicyRevision   int64                              `json:"policy_revision"`
	PolicySource     string                             `json:"policy_source"`
	Selection        string                             `json:"selection"`
	SelectionVersion int64                              `json:"selection_version"`
	ETag             string                             `json:"etag"`
	AgentIDs         []string                           `json:"agent_ids"`
	Capabilities     []string                           `json:"capabilities"`
	Conditional      bool                               `json:"conditional"`
	EffectiveState   string                             `json:"effective_state"`
	ReasonCode       string                             `json:"reason_code"`
	AllowedActions   []string                           `json:"allowed_actions"`
}

type legacyProjectResource struct {
	projectResourceIdentity
	Mode              string   `json:"mode"`
	EligibleRevisions []int64  `json:"eligible_revisions"`
	ReasonCode        string   `json:"reason_code"`
	AllowedActions    []string `json:"allowed_actions"`
}

type projectResourcePage[T any] struct {
	ProjectID string `json:"project_id"`
	projectResourcePolicyMode
	Resources  []T    `json:"resources"`
	NextCursor string `json:"next_cursor,omitempty"`
}

func projectResourceMetadata(v AgentResourceVersionLookup) projectResourceIdentity {
	return projectResourceIdentity{ResourceID: v.ResourceID, Kind: v.Kind, Name: v.Name, Purpose: v.Description}
}

func (r projectResourcePolicyRule) projectSelectors(assignments []WorkspaceAgentAssignment) (agentIDs, capabilities []string, visible bool) {
	agentIDs, capabilities = []string{}, []string{}
	if len(r.Rule.AgentIDs)+len(r.Rule.Capabilities) == 0 {
		return agentIDs, capabilities, true
	}
	for _, a := range assignments {
		if !r.Rule.Matches(a.AgentID, a.Agent.Capability) {
			continue
		}
		visible = true
		if len(r.Rule.AgentIDs) != 0 {
			agentIDs = append(agentIDs, a.AgentID)
		}
		if len(r.Rule.Capabilities) != 0 {
			capabilities = append(capabilities, a.Agent.Capability)
		}
	}
	slices.Sort(agentIDs)
	slices.Sort(capabilities)
	return slices.Compact(agentIDs), slices.Compact(capabilities), visible
}

func (op *operation) effectiveProjectResource(projectID string, mode projectResourcePolicyMode, r projectResourcePolicyRule,
	assignments []WorkspaceAgentAssignment) (effectiveProjectResource, error) {
	if r.Rule.State == agentresources.PlatformPolicyBlocked {
		return effectiveProjectResource{}, errNotFound
	}
	agentIDs, capabilities, visible := r.projectSelectors(assignments)
	if !visible {
		return effectiveProjectResource{}, errNotFound
	}
	v, err := op.lookupAgentResourceVersion("", AgentResourceReference{r.ID, r.Rule.ResourceRevision}, false, false)
	if err != nil {
		return effectiveProjectResource{}, err
	}
	if v.Archive != nil || v.Revocation != nil || v.BodyPurgedAt != nil {
		return effectiveProjectResource{}, errNotFound
	}
	out := effectiveProjectResource{
		projectResourceIdentity: projectResourceMetadata(v),
		Mode:                    projectResourcePolicyEnforced,
		State:                   r.Rule.State, ResourceRevision: v.Revision, PolicyRevision: r.Revision, PolicySource: r.Source,
		Selection: r.Selection.Value, SelectionVersion: r.Selection.Version,
		AgentIDs: agentIDs, Capabilities: capabilities, Conditional: len(r.Rule.AgentIDs)+len(r.Rule.Capabilities) != 0,
		AllowedActions: []string{},
	}
	if r.Rule.State == agentresources.PlatformPolicyRequired {
		out.Selection = "inherit"
	}
	if mode.Mode == projectResourcePolicyEnforced && r.Rule.State != agentresources.PlatformPolicyRequired && len(r.Emergencies) == 0 {
		out.AllowedActions = []string{"inherit", "on", "off"}
	}
	out.EffectiveState, out.ReasonCode = projectResourceEffectiveState(out, len(r.Emergencies) != 0)
	out.ETag = agentResourcePolicyETag([]any{projectID, mode, out})
	return out, nil
}

func projectResourceEffectiveState(r effectiveProjectResource, emergency bool) (string, string) {
	switch {
	case emergency:
		return "blocked", "resource_policy_emergency_disabled"
	case r.Selection == "off":
		return "disabled", "project_off"
	}
	state := "enabled"
	if r.Conditional || r.State == agentresources.PlatformPolicyOptional && r.Selection == "inherit" {
		state = "conditional"
	}
	switch {
	case r.State == agentresources.PlatformPolicyRequired:
		return state, "required"
	case r.Selection == "on":
		return state, "project_on"
	case r.State == agentresources.PlatformPolicyDefaultOn:
		return state, "default_on"
	default:
		return state, "delegated_optional"
	}
}

type projectResourcePosition struct {
	first  string
	second string
}

func (a projectResourcePosition) after(b projectResourcePosition) bool {
	return cmp.Or(strings.Compare(a.first, b.first), strings.Compare(a.second, b.second)) > 0
}

func (op *operation) readProjectResourceCursor(raw string, binding any) (projectResourcePosition, error) {
	if raw == "" {
		return projectResourcePosition{}, nil
	}
	if len(raw) > 256 {
		return projectResourcePosition{}, invalid("Invalid resource cursor")
	}
	data, err := base64.RawURLEncoding.DecodeString(raw)
	size := op.gateway.cipher.NonceSize()
	if err != nil || len(data) <= size {
		return projectResourcePosition{}, invalid("Invalid resource cursor")
	}
	data, err = op.gateway.cipher.Open(nil, data[:size], data[size:], jsonHash(binding))
	var key [2]string
	if err != nil || json.Unmarshal(data, &key) != nil || !validID(key[0]) || !validID(key[1]) {
		return projectResourcePosition{}, invalid("Invalid resource cursor")
	}
	return projectResourcePosition{key[0], key[1]}, nil
}

func (op *operation) projectResourceCursor(p projectResourcePosition, binding any) (string, error) {
	nonce := make([]byte, op.gateway.cipher.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	data, err := json.Marshal([2]string{p.first, p.second})
	if err != nil {
		return "", err
	}
	token := op.gateway.cipher.Seal(nonce, nonce, data, jsonHash(binding))
	return base64.RawURLEncoding.EncodeToString(token), nil
}

func projectResourcePageReply[T any](op *operation, projectID string, mode projectResourcePolicyMode, rows []T,
	limit int, last projectResourcePosition, binding any) (reply, error) {
	page := projectResourcePage[T]{ProjectID: projectID, projectResourcePolicyMode: mode, Resources: rows}
	if len(rows) > limit {
		page.Resources = rows[:limit]
		cursor, err := op.projectResourceCursor(last, binding)
		if err != nil {
			return reply{}, err
		}
		page.NextCursor = cursor
	}
	return respond(http.StatusOK, page), nil
}

func listEffectiveProjectResources(op *operation) (reply, error) {
	p, grant, err := op.projectResourcePolicyAccess()
	if err != nil {
		return reply{}, err
	}
	query, err := eventQueryValues(op.request.URL.RawQuery, "kind", "q", "limit", "cursor")
	if err != nil {
		return reply{}, err
	}
	limit, err := eventPageLimit(query)
	if err != nil {
		return reply{}, err
	}
	kind, keyword := query.Get("kind"), strings.TrimSpace(query.Get("q"))
	if query.Has("kind") && !validAgentResourceKind(kind) {
		return reply{}, invalid("Invalid resource kind")
	}
	if query.Has("q") && (keyword == "" || len(keyword) > 128 || !utf8.ValidString(keyword) || strings.ContainsRune(keyword, 0)) {
		return reply{}, invalid("Invalid resource search")
	}
	mode, err := op.projectResourcePolicyMode(p.ID)
	if err != nil {
		return reply{}, err
	}
	keyword = strings.ToLower(keyword)
	binding := []any{effectiveProjectResourcesPath, p.ID, mode, op.actor.Actor.Kind, op.actor.Actor.ID, grant.Role, grant.Scope, kind, keyword}
	if query.Has("cursor") && query.Get("cursor") == "" {
		return reply{}, invalid("Invalid resource cursor")
	}
	after, err := op.readProjectResourceCursor(query.Get("cursor"), binding)
	if err != nil {
		return reply{}, err
	}
	rules, err := op.projectResourcePolicyRules(p.ID, kind, "")
	if err != nil {
		return reply{}, err
	}
	assignments, err := op.projectResourcePolicyAssignments(p)
	if err != nil {
		return reply{}, err
	}
	var last projectResourcePosition
	if mode.Mode != projectResourcePolicyEnforced {
		refs := projectLegacyResourceVersions(assignments)
		items := []legacyProjectResource{}
		for _, r := range rules {
			key := projectResourcePosition{r.Kind, r.ID}
			if !key.after(after) {
				continue
			}
			row, err := op.legacyProjectResource(r, refs[r.ID])
			if errors.Is(err, errNotFound) {
				continue
			}
			if err != nil {
				return reply{}, err
			}
			if !strings.Contains(strings.ToLower(row.Name), keyword) {
				continue
			}
			items = append(items, row)
			if len(items) > limit {
				break
			}
			last = key
		}
		return projectResourcePageReply(op, p.ID, projectResourcePolicyMode{Mode: projectResourcePolicyLegacy}, items, limit, last, binding)
	}
	items := []effectiveProjectResource{}
	for _, r := range rules {
		key := projectResourcePosition{r.Kind, r.ID}
		if !key.after(after) {
			continue
		}
		row, err := op.effectiveProjectResource(p.ID, mode, r, assignments)
		if errors.Is(err, errNotFound) {
			continue
		}
		if err != nil {
			return reply{}, err
		}
		if !strings.Contains(strings.ToLower(row.Name), keyword) {
			continue
		}
		items = append(items, row)
		if len(items) > limit {
			break
		}
		last = key
	}
	return projectResourcePageReply(op, p.ID, mode, items, limit, last, binding)
}

var errProjectResourceSelectionLocked = &apiError{http.StatusConflict, "resource_policy_selection_locked", "The policy locks Project selection"}

type projectResourceSelectionInput struct {
	Selection                string `json:"selection"`
	ExpectedPolicyVersion    int64  `json:"expected_policy_revision"`
	ExpectedSelectionVersion int64  `json:"expected_selection_version"`
	Reason                   string `json:"reason"`
}

func decodeProjectResourcePolicyInput[T any](r *http.Request, fields ...string) (T, error) {
	var input T
	var object map[string]json.RawMessage
	if err := decodeAgentResourcePolicy(r, &object); err != nil {
		return input, err
	}
	if len(object) != len(fields) {
		return input, invalid("Invalid JSON object or fields")
	}
	for _, name := range fields {
		if _, ok := object[name]; !ok {
			return input, invalidAgentResourceField("/"+name, "Required field is missing")
		}
	}
	data, err := json.Marshal(object)
	if err != nil {
		return input, err
	}
	if err := json.Unmarshal(data, &input); err != nil {
		return input, invalid("Invalid JSON object or fields")
	}
	return input, nil
}

func putProjectResourceSelection(op *operation) (reply, error) {
	p, grant, err := op.projectResourcePolicyAccess()
	if err != nil {
		return reply{}, err
	}
	id := op.request.PathValue("resource_id")
	if !validID(id) {
		return reply{}, errNotFound
	}
	mode, err := op.projectResourcePolicyMode(p.ID)
	if err != nil {
		return reply{}, err
	}
	rules, err := op.projectResourcePolicyRules(p.ID, "", id)
	if err != nil {
		return reply{}, err
	}
	if len(rules) == 0 {
		return reply{}, errNotFound
	}
	rule := rules[0]
	assignments, err := op.projectResourcePolicyAssignments(p)
	if err != nil {
		return reply{}, err
	}
	if mode.Mode != projectResourcePolicyEnforced {
		if _, err := op.legacyProjectResource(rule, projectLegacyResourceVersions(assignments)[id]); err != nil {
			return reply{}, err
		}
		op.event.ResourceID = id
		return reply{}, errProjectResourceSelectionLocked
	}
	current, err := op.effectiveProjectResource(p.ID, mode, rule, assignments)
	if err != nil {
		return reply{}, err
	}
	op.event.ResourceID, op.event.Revision = id, rule.Revision
	input, err := decodeProjectResourcePolicyInput[projectResourceSelectionInput](op.request,
		"selection", "expected_policy_revision", "expected_selection_version", "reason")
	if err != nil {
		return reply{}, err
	}
	if !slices.Contains([]string{"inherit", "on", "off"}, input.Selection) || !validID(input.Reason) ||
		input.ExpectedPolicyVersion < 1 || input.ExpectedSelectionVersion < 0 {
		return reply{}, invalid("Invalid selection, expected version or reason")
	}
	if current.PolicyRevision != input.ExpectedPolicyVersion {
		return reply{}, errVersion
	}
	if len(current.AllowedActions) == 0 {
		return reply{}, errProjectResourceSelectionLocked
	}
	actor := op.actor.Actor
	actor.Role = grant.Role
	previous := rule.Selection
	if current.SelectionVersion != input.ExpectedSelectionVersion {
		// The last committed CAS is the retry receipt. A later write or policy
		// publication must still force clients to reload.
		if current.SelectionVersion-1 == input.ExpectedSelectionVersion && previous.PolicyRevision == current.PolicyRevision &&
			previous.Actor.Scope != nil && previous.Actor.Kind == actor.Kind && previous.Actor.ID == actor.ID &&
			previous.Value == input.Selection && previous.Reason == input.Reason {
			op.event.Action = ""
			return projectResourceSelectionReply(current), nil
		}
		return reply{}, errVersion
	}
	data, err := json.Marshal(projectResourceScopedActor{Actor: actor, Scope: &grant.Scope})
	if err != nil {
		return reply{}, err
	}
	version := current.SelectionVersion + 1
	if _, err := op.exec(`INSERT INTO gateway_agent_resource_policy_selections
		(project_id,resource_id,policy_revision,selection_version,selection,actor,reason,updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT (project_id,resource_id) DO UPDATE SET
		policy_revision=EXCLUDED.policy_revision,selection_version=EXCLUDED.selection_version,selection=EXCLUDED.selection,
		actor=EXCLUDED.actor,reason=EXCLUDED.reason,updated_at=EXCLUDED.updated_at`,
		p.ID, id, current.PolicyRevision, version, input.Selection, data, input.Reason, op.now); err != nil {
		return reply{}, err
	}
	op.event.Reason, op.event.ReasonCode, op.event.PreviousRevision = input.Reason, input.Selection, previous.Version
	op.event.ChangeReasonCode = previous.Value + "_to_" + input.Selection
	op.event.DraftVersion = version
	op.event.RequestID = projectResourceGrantScopeID(grant.Scope)
	current.Selection, current.SelectionVersion = input.Selection, version
	current.EffectiveState, current.ReasonCode = projectResourceEffectiveState(current, false)
	current.ETag = ""
	current.ETag = agentResourcePolicyETag([]any{p.ID, mode, current})
	return projectResourceSelectionReply(current), nil
}

func projectResourceSelectionReply(row effectiveProjectResource) reply {
	out := respond(http.StatusOK, row)
	out.headers = map[string]string{"ETag": row.ETag}
	return out
}
