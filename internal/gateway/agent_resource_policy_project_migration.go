package gateway

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"
)

const projectResourceMigrationPreviewTTL = 15 * time.Minute

var errProjectResourceMigrationRuntime = &apiError{http.StatusConflict, "resource_policy_runtime_unavailable",
	"The deployment or an eligible node cannot honor the Project resource policy"}

type projectResourceMigrationProblem struct {
	AgentResourceProblem
	ResourceRevision int64 `json:"resource_revision,omitempty"`
}

type projectResourceMigrationChange struct {
	ResourceID     string                           `json:"resource_id"`
	Kind           string                           `json:"kind"`
	LegacyRevs     []int64                          `json:"legacy_revisions"`
	TargetRevision int64                            `json:"target_resource_revision,omitempty"`
	PolicyRevision int64                            `json:"policy_revision,omitempty"`
	Problem        *projectResourceMigrationProblem `json:"problem,omitempty"`
}

type projectResourceMigrationPreview struct {
	PreviewID         string                            `json:"preview_id"`
	PreviewDigest     string                            `json:"preview_digest"`
	ProjectID         string                            `json:"project_id"`
	MigrationVersion  int64                             `json:"migration_version"`
	Author            Actor                             `json:"author"`
	AuthorScope       Scope                             `json:"author_scope"`
	CreatedAt         time.Time                         `json:"created_at"`
	ExpiresAt         time.Time                         `json:"expires_at"`
	EligibleNodeCount int                               `json:"eligible_node_count"`
	Changes           []projectResourceMigrationChange  `json:"changes"`
	Blockers          []projectResourceMigrationProblem `json:"blockers"`
	NextCursor        string                            `json:"next_cursor,omitempty"`
}

type projectResourceMigrationActivation struct {
	ProjectID string `json:"project_id"`
	projectResourcePolicyMode
	PreviewID      string    `json:"preview_id"`
	PreviewDigest  string    `json:"preview_digest"`
	Author         Actor     `json:"author"`
	AuthorScope    Scope     `json:"author_scope"`
	ActivatedBy    Actor     `json:"activated_by"`
	ActivatedScope Scope     `json:"activated_scope"`
	ActivatedAt    time.Time `json:"activated_at"`
	Reason         string    `json:"reason"`
}

func previewProjectResourceMigration(op *operation) (reply, error) {
	p, grant, err := op.projectResourcePolicyAccess()
	if err != nil {
		return reply{}, err
	}
	if !op.namedReleaseActor() {
		return reply{}, errForbidden
	}
	input, err := decodeProjectResourcePolicyInput[struct {
		Version int64 `json:"expected_migration_version"`
	}](op.request, "expected_migration_version")
	if err != nil {
		return reply{}, err
	}
	if input.Version < 0 {
		return reply{}, invalidAgentResourceField("/expected_migration_version", "Expected a non-negative migration version")
	}
	mode, err := op.projectResourcePolicyMode(p.ID)
	if err != nil {
		return reply{}, err
	}
	if mode.Version != input.Version {
		return reply{}, errVersion
	}
	if mode.Mode == projectResourcePolicyEnforced {
		return reply{}, errState
	}
	out, err := op.computeProjectResourceMigration(p, mode)
	if err != nil {
		return reply{}, err
	}
	out.PreviewID, err = randomID("policy-preview-")
	if err != nil {
		return reply{}, err
	}
	out.Author, out.AuthorScope = op.actor.Actor, grant.Scope
	out.Author.Role = grant.Role
	out.CreatedAt, out.ExpiresAt = op.now, op.now.Add(projectResourceMigrationPreviewTTL)
	authority, err := op.captureAgentResourcePolicyAuthority()
	if err != nil {
		return reply{}, err
	}
	previewJSON, err := json.Marshal(out)
	if err != nil {
		return reply{}, err
	}
	authorityJSON, err := json.Marshal(authority)
	if err != nil {
		return reply{}, err
	}
	// Leave expired IDs as tombstones for invalid_state. The activation receipt
	// remains independently replayable after the preview expires.
	if _, err := op.exec(`UPDATE gateway_agent_resource_policy_migration_previews
		SET preview='{}'::jsonb,author_authority='{}'::jsonb
		WHERE project_id=$1 AND expires_at<=$2 AND preview<>'{}'::jsonb`, p.ID, op.now); err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`INSERT INTO gateway_agent_resource_policy_migration_previews
		(id,project_id,expires_at,preview,author_authority) VALUES ($1,$2,$3,$4,$5)`,
		out.PreviewID, p.ID, out.ExpiresAt, previewJSON, authorityJSON); err != nil {
		return reply{}, err
	}
	op.event.DraftID, op.event.Revision = out.PreviewID, out.MigrationVersion
	op.event.ReasonCode = "previewed"
	op.event.RequestID = projectResourceGrantScopeID(grant.Scope)
	return op.pageProjectResourceMigration(out, grant, 50, "")
}

func getProjectResourceMigration(op *operation) (reply, error) {
	p, grant, err := op.projectResourcePolicyAccess()
	if err != nil {
		return reply{}, err
	}
	id := op.request.PathValue("preview_id")
	out, _, err := op.loadProjectResourceMigration(p.ID, id)
	if err != nil {
		return reply{}, err
	}
	if !op.namedReleaseActor() {
		return reply{}, errForbidden
	}
	if !op.now.Before(out.ExpiresAt) {
		return reply{}, errState
	}
	query, err := eventQueryValues(op.request.URL.RawQuery, "limit", "cursor")
	if err != nil {
		return reply{}, err
	}
	limit, err := eventPageLimit(query)
	if err != nil {
		return reply{}, err
	}
	return op.pageProjectResourceMigration(out, grant, limit, query.Get("cursor"))
}

func (op *operation) loadProjectResourceMigration(projectID, id string) (projectResourceMigrationPreview, agentResourcePolicyAuthority, error) {
	var out projectResourceMigrationPreview
	var authority agentResourcePolicyAuthority
	if !validID(id) {
		return out, authority, errNotFound
	}
	var previewJSON, authorityJSON []byte
	var expiresAt time.Time
	if err := op.row(`SELECT preview,author_authority,expires_at FROM gateway_agent_resource_policy_migration_previews
		WHERE project_id=$1 AND id=$2`, projectID, id).Scan(&previewJSON, &authorityJSON, &expiresAt); err != nil {
		return out, authority, missing(err)
	}
	if err := json.Unmarshal(previewJSON, &out); err != nil {
		return out, authority, err
	}
	out.PreviewID, out.ProjectID, out.ExpiresAt = id, projectID, expiresAt.UTC()
	err := json.Unmarshal(authorityJSON, &authority)
	return out, authority, err
}

func (op *operation) pageProjectResourceMigration(out projectResourceMigrationPreview, grant RoleAssignment, limit int, raw string) (reply, error) {
	binding := []any{projectResourceMigrationPath, out.ProjectID, out.PreviewID, op.actor.Actor.ID, grant.Role, grant.Scope}
	after, err := op.readProjectResourceCursor(raw, binding)
	if err != nil {
		return reply{}, err
	}
	changes := out.Changes
	for len(changes) > 0 {
		key := projectResourcePosition{changes[0].ResourceID, changes[0].Kind}
		if key.after(after) {
			break
		}
		changes = changes[1:]
	}
	out.Changes = changes
	if len(changes) > limit {
		out.Changes = changes[:limit]
		last := changes[limit-1]
		out.NextCursor, err = op.projectResourceCursor(projectResourcePosition{last.ResourceID, last.Kind}, binding)
		if err != nil {
			return reply{}, err
		}
	}
	return respond(http.StatusOK, out), nil
}

type projectResourceMigrationActivateInput struct {
	PreviewID     string `json:"preview_id"`
	PreviewDigest string `json:"preview_digest"`
	Version       int64  `json:"expected_migration_version"`
	Reason        string `json:"reason"`
	Key           string `json:"idempotency_key"`
}

func activateProjectResourceMigration(op *operation) (reply, error) {
	p, grant, err := op.projectResourcePolicyAccess()
	if err != nil {
		return reply{}, err
	}
	input, err := decodeProjectResourcePolicyInput[projectResourceMigrationActivateInput](op.request,
		"preview_id", "preview_digest", "expected_migration_version", "reason", "idempotency_key")
	if err != nil {
		return reply{}, err
	}
	if !validID(input.PreviewID) || !agentResourceDigestPattern.MatchString(input.PreviewDigest) ||
		input.Version < 0 || !validID(input.Reason) || !validID(input.Key) {
		return reply{}, invalid("Invalid migration preview, version, reason or idempotency key")
	}
	actor := op.actor.Actor
	actor.Role = grant.Role
	if grant.Role != workbenchSuperadmin || !op.namedReleaseActor() {
		if _, _, err := op.loadProjectResourceMigration(p.ID, input.PreviewID); err != nil {
			return reply{}, err
		}
		return reply{}, errForbidden
	}
	// The Project and activate route are part of every receipt key, in addition
	// to the current named platform administrator and the caller's operation key.
	hash := jsonHash(input)
	var storedHash, storedActivation []byte
	err = op.row(`SELECT activation_request_hash,activation FROM gateway_agent_resource_policy_migration_previews
		WHERE project_id=$1 AND activation_actor_id=$2 AND activation_key=$3`,
		p.ID, actor.ID, input.Key).Scan(&storedHash, &storedActivation)
	if err == nil {
		if !bytes.Equal(hash, storedHash) {
			return reply{}, errConflict
		}
		var out projectResourceMigrationActivation
		if err := json.Unmarshal(storedActivation, &out); err != nil {
			return reply{}, err
		}
		op.event.Action = ""
		return respond(http.StatusOK, out), nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return reply{}, err
	}

	preview, authority, err := op.loadProjectResourceMigration(p.ID, input.PreviewID)
	if err != nil {
		return reply{}, err
	}
	op.event.DraftID, op.event.TargetActorID = preview.PreviewID, preview.Author.ID
	op.event.Reason, op.event.RequestID = input.Reason, projectResourceGrantScopeID(grant.Scope)
	if preview.Author.ID == actor.ID {
		return reply{}, errForbidden
	}
	if !op.now.Before(preview.ExpiresAt) {
		return reply{}, errState
	}
	valid, err := op.projectResourceMigrationAuthorActive(p.ID, preview, authority)
	if err != nil {
		return reply{}, err
	}
	if !valid {
		return reply{}, errForbidden
	}
	mode, err := op.projectResourcePolicyMode(p.ID)
	if err != nil {
		return reply{}, err
	}
	if mode.Version != input.Version || preview.MigrationVersion != input.Version || preview.PreviewDigest != input.PreviewDigest {
		return reply{}, errVersion
	}
	if mode.Mode == projectResourcePolicyEnforced {
		return reply{}, errState
	}
	if !op.gateway.agentResourcePolicyEnforcementEnabled {
		return reply{}, errProjectResourceMigrationRuntime
	}
	live, err := op.computeProjectResourceMigration(p, mode)
	if err != nil {
		return reply{}, err
	}
	if live.PreviewDigest != preview.PreviewDigest {
		return reply{}, errVersion
	}
	for _, problem := range live.Blockers {
		if problem.Code == errProjectResourceMigrationRuntime.Code {
			return reply{}, referenceProblem(errProjectResourceMigrationRuntime, problem.Field)
		}
	}
	if len(live.Blockers) != 0 {
		return reply{}, errState
	}

	out := projectResourceMigrationActivation{
		ProjectID: p.ID, projectResourcePolicyMode: projectResourcePolicyMode{Mode: projectResourcePolicyEnforced, Version: mode.Version + 1},
		PreviewID: preview.PreviewID, PreviewDigest: preview.PreviewDigest,
		Author: preview.Author, AuthorScope: preview.AuthorScope, ActivatedBy: actor, ActivatedScope: grant.Scope,
		ActivatedAt: op.now, Reason: input.Reason,
	}
	actorJSON, err := json.Marshal(projectResourceScopedActor{Actor: actor, Scope: &grant.Scope})
	if err != nil {
		return reply{}, err
	}
	result, err := op.exec(`INSERT INTO gateway_agent_resource_policy_project_modes
		(project_id,mode,version,actor,reason,updated_at) VALUES ($1,'enforced',$2,$3,$4,$5)
		ON CONFLICT (project_id) DO UPDATE SET mode=EXCLUDED.mode,version=EXCLUDED.version,
			actor=EXCLUDED.actor,reason=EXCLUDED.reason,updated_at=EXCLUDED.updated_at
		WHERE gateway_agent_resource_policy_project_modes.mode IN ('legacy','shadow')
			AND gateway_agent_resource_policy_project_modes.version=$6`,
		p.ID, out.Version, actorJSON, input.Reason, op.now, mode.Version)
	if err != nil {
		return reply{}, err
	}
	if n, err := result.RowsAffected(); err != nil {
		return reply{}, err
	} else if n != 1 {
		return reply{}, errVersion
	}
	payload, err := json.Marshal(out)
	if err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`UPDATE gateway_agent_resource_policy_migration_previews
		SET activation_actor_id=$3,activation_key=$4,activation_request_hash=$5,activation=$6
		WHERE project_id=$1 AND id=$2`, p.ID, preview.PreviewID, actor.ID, input.Key, hash, payload); err != nil {
		return reply{}, err
	}
	op.event.ReasonCode, op.event.PreviousRevision, op.event.Revision = "enforced", mode.Version, out.Version
	return respond(http.StatusOK, out), nil
}

func (op *operation) projectResourceMigrationAuthorActive(projectID string, p projectResourceMigrationPreview, a agentResourcePolicyAuthority) (bool, error) {
	grant := RoleAssignment{Role: p.Author.Role, Scope: p.AuthorScope}
	if p.Author.Kind != "human" || !validID(p.Author.ID) || !grant.Scope.covers(Scope{ProjectID: projectID}) ||
		!validGrant(grant) || (grant.Role != workbenchSuperadmin && grant.Role != workbenchWorkspaceAdmin) {
		return false, nil
	}
	if grant.Scope == (Scope{}) {
		return op.agentResourcePolicyAuthorityActive(p.Author, a)
	}
	revoked, err := op.projectResourcePolicyGrantRevoked(p.Author.ID, grant)
	if err != nil || revoked || a.CredentialID != "" {
		return false, err
	}
	if a.OIDCClientID == "" {
		return true, nil
	}
	oidc := op.gateway.oidc
	if oidc == nil || oidc.oauth.ClientID != a.OIDCClientID {
		return false, nil
	}
	var issuer string
	err = op.row(`SELECT issuer FROM gateway_admin_actors WHERE id=$1`, p.Author.ID).Scan(&issuer)
	if errors.Is(err, sql.ErrNoRows) || err == nil && issuer != oidc.issuer {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	grants, err := op.oidcGrants(p.Author.ID, a.OIDCGroups)
	return slices.ContainsFunc(grants, func(g RoleAssignment) bool {
		return g.Role == grant.Role && g.Scope == grant.Scope
	}), err
}
