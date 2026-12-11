package gateway

import (
	"bytes"
	"encoding/json"
	"net/http"
	"slices"
	"time"

	"github.com/lib/pq"
)

type ReleaseDraft struct {
	Target               ReleaseTarget     `json:"target"`
	DraftID              string            `json:"draft_id"`
	DraftVersion         int64             `json:"draft_version"`
	BaseRevision         int64             `json:"base_revision"`
	ChangeReasonCode     string            `json:"change_reason_code"`
	AuthorID             string            `json:"author_id,omitempty"`
	UpdatedAt            time.Time         `json:"updated_at"`
	State                string            `json:"state"`
	Settings             json.RawMessage   `json:"settings"`
	RestoredFromRevision int64             `json:"restored_from_revision,omitempty"`
	PublishedRevision    int64             `json:"published_revision,omitempty"`
	Preflight            *ReleasePreflight `json:"preflight,omitempty"`
	Review               *ReleaseReview    `json:"review,omitempty"`
}

type storedReleaseDraft struct {
	ReleaseDraft
	platformOnly       bool
	editorIDs          []string
	dependencyHash     []byte
	reviewCredentialID string
	reviewOIDCClientID string
	reviewOIDCGroups   []string
}

var (
	errReleaseDraftVersion = &apiError{409, "version_conflict", "Draft version differs"}
	errReleaseBase         = &apiError{409, "version_conflict", "Published revision differs from draft base"}
	errReleaseDependencies = &apiError{409, "version_conflict", "Preflight dependencies differ"}
	errReleasePreflight    = &apiError{409, "invalid_state", "Current draft version requires preflight"}
	errReleaseApproval     = &apiError{409, "invalid_state", "Current draft version requires approval"}
	errReleaseRejected     = &apiError{409, "invalid_state", "Draft version was rejected"}
	errReleaseBlocked      = &apiError{409, "invalid_state", "Resolve blocking preflight checks before publishing"}
)

const releaseDraftFields = `COALESCE(d.project_id,''),COALESCE(d.workspace_id,''),d.agent_id,d.id,d.version,d.base_revision,
	d.change_reason_code,d.author_id,d.updated_at,d.settings,d.restored_from_revision,d.published_revision,
	d.platform_only,d.editor_ids,d.preflight,d.dependency_hash,r.review,COALESCE(r.credential_id,''),
	COALESCE(r.oidc_client_id,''),r.oidc_groups`

const releaseDraftData = ` FROM gateway_release_drafts d
	LEFT JOIN LATERAL (
		SELECT review,credential_id,oidc_client_id,oidc_groups FROM gateway_release_reviews
		WHERE draft_id=d.id AND draft_version=d.version AND preflight_id=d.preflight->>'preflight_id'
		ORDER BY rejected DESC LIMIT 1
	) r ON true
	WHERE d.project_id IS NOT DISTINCT FROM NULLIF($1,'') AND d.workspace_id IS NOT DISTINCT FROM NULLIF($2,'') AND d.agent_id=$3`

func scanReleaseDraft(row scanner) (storedReleaseDraft, error) {
	var d storedReleaseDraft
	var settings, preflight, review []byte
	err := row.Scan(&d.Target.ProjectID, &d.Target.WorkspaceID, &d.Target.AgentID, &d.DraftID, &d.DraftVersion,
		&d.BaseRevision, &d.ChangeReasonCode, &d.AuthorID, &d.UpdatedAt, &settings, &d.RestoredFromRevision,
		&d.PublishedRevision, &d.platformOnly, pq.Array(&d.editorIDs), &preflight, &d.dependencyHash, &review,
		&d.reviewCredentialID, &d.reviewOIDCClientID, pq.Array(&d.reviewOIDCGroups))
	if err != nil {
		return d, missing(err)
	}
	d.Settings = settings
	asUTC(&d.UpdatedAt)
	if preflight != nil {
		if err := json.Unmarshal(preflight, &d.Preflight); err != nil {
			return d, err
		}
	}
	if review != nil {
		if err := json.Unmarshal(review, &d.Review); err != nil {
			return d, err
		}
	}
	d.State = "draft"
	if d.Review != nil {
		d.State = d.Review.ReasonCode
	}
	if d.PublishedRevision != 0 {
		d.State = "published"
	}
	return d, nil
}

func (op *operation) releaseDraftGrant(target ReleaseTarget, platformOnly bool) (RoleAssignment, error) {
	if op.authorize(workbenchPlatformPolicyWrite, target.Scope) != nil {
		if target.ProjectID == "" || platformOnly {
			return RoleAssignment{}, errForbidden
		}
		if target.AgentID != workbenchPublicationSubject {
			if err := op.authorize(workbenchAgentWrite, target.Scope); err != nil {
				return RoleAssignment{}, err
			}
			assignment, err := op.workspaceAgent(target.ProjectID, target.WorkspaceID, target.AgentID)
			if err != nil {
				return RoleAssignment{}, err
			}
			if !assignment.AllowProjectCustomization {
				return RoleAssignment{}, errForbidden
			}
		}
	}
	var grant RoleAssignment
	for _, candidate := range op.assignmentsFor([]string{workbenchPublish}, target.Scope) {
		if grant.Role == "" || grant.Scope.covers(candidate.Scope) {
			grant = candidate
		}
	}
	return grant, nil
}

func (op *operation) auditReleaseDraft(d ReleaseDraft) {
	op.event.DraftID = d.DraftID
	op.event.DraftVersion = d.DraftVersion
	op.event.ChangeReasonCode = d.ChangeReasonCode
	op.event.RestoredFromRevision = d.RestoredFromRevision
}

func (op *operation) projectReleaseDraft(d ReleaseDraft, lifecycleRead bool) ReleaseDraft {
	if d.Target.ProjectID == "" {
		d.Settings, _ = projectLifecycleSettings(d.Settings, lifecycleRead)
		d.Preflight = projectLifecyclePreflight(d.Preflight, lifecycleRead)
	}
	d.Target = publicReleaseTarget(d.Target)
	return d
}

func (op *operation) authorizedReleaseDraft() (storedReleaseDraft, RoleAssignment, error) {
	target, err := op.releaseTarget()
	if err != nil {
		return storedReleaseDraft{}, RoleAssignment{}, err
	}
	id := op.request.PathValue("draft_id")
	if !validID(id) {
		return storedReleaseDraft{}, RoleAssignment{}, invalid("Invalid draft_id")
	}
	d, err := scanReleaseDraft(op.row("SELECT "+releaseDraftFields+releaseDraftData+" AND d.id=$4",
		target.ProjectID, target.WorkspaceID, target.AgentID, id))
	if err != nil {
		return d, RoleAssignment{}, err
	}
	grant, err := op.releaseDraftGrant(d.Target, d.platformOnly)
	if err != nil {
		return d, grant, err
	}
	op.auditReleaseDraft(d.ReleaseDraft)
	if op.event.Actor != nil {
		op.event.Actor.Role = grant.Role
	}
	return d, grant, nil
}

func listReleaseDrafts(op *operation) (reply, error) {
	target, err := op.releaseTarget()
	if err != nil {
		return reply{}, err
	}
	grant, err := op.releaseDraftGrant(target, false)
	if err != nil {
		return reply{}, err
	}
	limit, err := releasePageLimit(op)
	if err != nil {
		return reply{}, err
	}
	args := []any{target.ProjectID, target.WorkspaceID, target.AgentID, grant.Role == workbenchSuperadmin}
	id := op.request.URL.Query().Get("before_draft_id")
	var before *time.Time
	if id != "" {
		if !validID(id) {
			return reply{}, invalid("Invalid before_draft_id")
		}
		err := op.row(`SELECT updated_at FROM gateway_release_drafts
			WHERE project_id IS NOT DISTINCT FROM NULLIF($1,'') AND workspace_id IS NOT DISTINCT FROM NULLIF($2,'') AND agent_id=$3 AND ($4 OR NOT platform_only) AND id=$5`,
			append(args, id)...).Scan(&before)
		if err != nil {
			return reply{}, missing(err)
		}
	}
	args = append(args, before, id, limit+1)
	allowed := op.scopeFilter(op.gate, &args, "d.workspace_id", "d.project_id")
	rows, err := op.rows("SELECT "+releaseDraftFields+releaseDraftData+
		` AND ($4 OR NOT d.platform_only) AND ($5::timestamptz IS NULL OR (d.updated_at,d.id)<($5,$6))
		AND (d.workspace_id IS NULL OR `+allowed+") ORDER BY d.updated_at DESC,d.id DESC LIMIT $7", args...)
	if err != nil {
		return reply{}, err
	}
	lifecycleRead := target.ProjectID == "" && op.canReadAgentLifecycle()
	drafts, err := collect(rows, func(row scanner) (ReleaseDraft, error) {
		d, err := scanReleaseDraft(row)
		return op.projectReleaseDraft(d.ReleaseDraft, lifecycleRead), err
	})
	if err != nil {
		return reply{}, err
	}
	var next string
	if len(drafts) > limit {
		drafts = drafts[:limit]
		next = drafts[limit-1].DraftID
	}
	return respond(http.StatusOK, struct {
		Drafts []ReleaseDraft `json:"drafts"`
		Next   string         `json:"next_before_draft_id,omitempty"`
	}{drafts, next}), nil
}

func getReleaseDraft(op *operation) (reply, error) {
	d, _, err := op.authorizedReleaseDraft()
	return respond(http.StatusOK, op.projectReleaseDraft(d.ReleaseDraft, op.canReadAgentLifecycle())), err
}

type createReleaseRequest struct {
	BaseRevision     *int64 `json:"base_revision"`
	ChangeReasonCode string `json:"change_reason_code"`
}

func (r createReleaseRequest) validate() error {
	if r.BaseRevision == nil || *r.BaseRevision < 0 || !validID(r.ChangeReasonCode) {
		return invalid("A non-negative base_revision and valid change_reason_code are required")
	}
	return nil
}

func createReleaseDraft(op *operation) (reply, error) {
	if !op.namedReleaseActor() {
		return reply{}, errForbidden
	}
	target, err := op.releaseTarget()
	if err != nil {
		return reply{}, err
	}
	var body struct {
		createReleaseRequest
		Settings json.RawMessage `json:"settings"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if err := body.validate(); err != nil {
		return reply{}, err
	}
	if body.Settings == nil {
		return reply{}, invalid("settings is required")
	}
	return op.insertReleaseDraft(target, body.createReleaseRequest, body.Settings, 0)
}

func restoreReleaseDraft(op *operation) (reply, error) {
	if !op.namedReleaseActor() {
		return reply{}, errForbidden
	}
	target, err := op.releaseTarget()
	if err != nil {
		return reply{}, err
	}
	n, err := releaseRevisionNumber(op.request.PathValue("revision"))
	if err != nil {
		return reply{}, err
	}
	if _, err := op.releaseDraftGrant(target, false); err != nil {
		return reply{}, err
	}
	var body createReleaseRequest
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if err := body.validate(); err != nil {
		return reply{}, err
	}
	v, err := scanReleaseRevision(op.row("SELECT "+releaseRevisionFields+` FROM gateway_release_revisions r
		WHERE r.project_id IS NOT DISTINCT FROM NULLIF($1,'') AND r.workspace_id IS NOT DISTINCT FROM NULLIF($2,'') AND r.agent_id=$3 AND r.revision=$4`,
		target.ProjectID, target.WorkspaceID, target.AgentID, n))
	if err != nil {
		return reply{}, missing(err)
	}
	return op.insertReleaseDraft(target, body, v.Settings, v.Revision)
}

func nullableReleaseJSON(value json.RawMessage) any {
	if value == nil {
		return nil
	}
	return []byte(value)
}

func (op *operation) releaseCandidateGrant(target ReleaseTarget, active, candidate releaseSettings) (RoleAssignment, bool, error) {
	if target.AgentID == workbenchPublicationSubject {
		grant, err := op.releaseDraftGrant(target, false)
		return grant, false, err
	}
	platformOnly := target.ProjectID == "" || !active.delegated() || !candidate.delegated()
	if !platformOnly {
		before, next := active.assignment.ResourceDelegation, candidate.assignment.ResourceDelegation
		platformOnly = (before == nil) != (next == nil) || resourceDelegationValue(before) != resourceDelegationValue(next)
	}
	grant, err := op.releaseDraftGrant(target, platformOnly)
	if err != nil {
		return grant, platformOnly, err
	}
	if candidate.deleted() && active.deleted() {
		return grant, platformOnly, errState
	}
	if candidate.assignment != nil {
		if grant.Role != workbenchSuperadmin {
			if err := checkDraftResourceDelegation(candidate.assignment); err != nil {
				return grant, platformOnly, err
			}
		}
		agent, err := op.companyAgent(target.AgentID)
		if err != nil {
			return grant, platformOnly, err
		}
		ref := agent.providerModel()
		if proposed := candidate.assignment.ProviderModelRef; proposed != (ProviderModelRef{}) && proposed != ref {
			return grant, platformOnly, errPolicy
		}
		candidate.assignment.ProviderModelRef = ref
		if !subset(candidate.assignment.Customization.Skills, agent.Skills) {
			return grant, platformOnly, errPolicy
		}
	}
	return grant, platformOnly, nil
}

func checkDraftResourceDelegation(assignment *WorkspaceAgentAssignment) error {
	if assignment.Customization.DomainInstructions != "" && !assignment.allowsDomainInstructions() {
		return referenceProblem(errPolicy, "/settings/customization/domain_instructions")
	}
	c := assignment.Customization.Resources
	if c == nil {
		return nil
	}
	d := resourceDelegationValue(assignment.ResourceDelegation)
	var field string
	switch {
	case !d.HarnessSupplement && len(c.HarnessRefs) != 0:
		field = "harness_refs"
	case !d.HarnessSupplement && c.ManualHarness != "":
		field = "manual_harness"
	case !d.SelectApprovedSkills && c.PlatformSkillRefs != nil:
		field = "platform_skill_refs"
	case !d.UseProjectSkills && len(c.ProjectSkillRefs) != 0:
		field = "project_skill_refs"
	case !d.WriteManualSkills && len(c.ManualSkills) != 0:
		field = "manual_skills"
	default:
		return nil
	}
	return &agentResourceError{
		AgentResourceProblem: AgentResourceProblem{Code: "policy_denied", Field: "/settings/customization/agent_resources/" + field},
		Message:              "Workspace resource customization requires delegation", status: http.StatusForbidden,
	}
}

func (op *operation) insertReleaseDraft(target ReleaseTarget, body createReleaseRequest, raw json.RawMessage, restored int64) (reply, error) {
	active, err := op.latestReleaseRevision(target)
	if err != nil {
		return reply{}, err
	}
	before, err := decodeReleaseSettings(target, active.Settings)
	if err != nil {
		return reply{}, err
	}
	inherited := before
	if restored != 0 {
		// Restore uses the historical settings, including absent extensions.
		inherited = releaseSettings{}
	}
	candidate, err := decodeReleaseCandidate(target, raw, inherited)
	if err != nil {
		return reply{}, err
	}
	if restored != 0 && candidate.assignment != nil {
		candidate.assignment.ProviderModelRef = ProviderModelRef{}
	}
	grant, platformOnly, err := op.releaseCandidateGrant(target, before, candidate)
	if err != nil {
		return reply{}, err
	}
	if active.Revision != *body.BaseRevision {
		return reply{}, errReleaseBase
	}
	changes := lifecycleChanges(before.lifecycle, candidate.lifecycle)
	if len(changes) != 0 || restored == 0 && candidate.lifecycleProvided {
		if err := op.requireAgentLifecycleEdit(target); err != nil {
			return reply{}, err
		}
		if restored == 0 && !equalLifecycleField(before.lifecycle.OwnerActorID, candidate.lifecycle.OwnerActorID) {
			if err := op.validateAgentLifecycleOwner(candidate.lifecycle.OwnerActorID); err != nil {
				return reply{}, err
			}
		}
	}
	id, err := randomID("draft-")
	if err != nil {
		return reply{}, err
	}
	d := ReleaseDraft{
		Target: target, DraftID: id, DraftVersion: 1, BaseRevision: *body.BaseRevision, UpdatedAt: op.now,
		ChangeReasonCode: body.ChangeReasonCode, AuthorID: op.actor.Actor.ID, State: "draft",
		Settings: candidate.json(), RestoredFromRevision: restored,
	}
	_, err = op.exec(`INSERT INTO gateway_release_drafts
		(id,project_id,workspace_id,agent_id,base_revision,settings,platform_only,change_reason_code,author_id,updated_at,restored_from_revision)
		VALUES ($1,NULLIF($2,''),NULLIF($3,''),$4,$5,$6,$7,$8,$9,$10,$11)`, d.DraftID, target.ProjectID, target.WorkspaceID,
		target.AgentID, d.BaseRevision, nullableReleaseJSON(d.Settings), platformOnly, d.ChangeReasonCode,
		d.AuthorID, d.UpdatedAt, restored)
	op.auditReleaseDraft(d)
	if err == nil {
		op.auditAgentLifecycle(grant, d.BaseRevision, changes)
	}
	if op.event.Actor != nil {
		op.event.Actor.Role = grant.Role
	}
	return respond(http.StatusCreated, op.projectReleaseDraft(d, op.canReadAgentLifecycle())), err
}

func (d ReleaseDraft) checkExpectedVersion(expected int64) error {
	switch {
	case expected < 1:
		return invalid("A positive expected_draft_version is required")
	case d.DraftVersion != expected:
		return errReleaseDraftVersion
	case d.PublishedRevision != 0:
		return errState
	default:
		return nil
	}
}

func updateReleaseDraft(op *operation) (reply, error) {
	if !op.namedReleaseActor() {
		return reply{}, errForbidden
	}
	d, _, err := op.authorizedReleaseDraft()
	if err != nil {
		return reply{}, err
	}
	var body struct {
		ExpectedDraftVersion int64           `json:"expected_draft_version"`
		BaseRevision         *int64          `json:"base_revision"`
		ChangeReasonCode     *string         `json:"change_reason_code"`
		Settings             json.RawMessage `json:"settings"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if err := d.checkExpectedVersion(body.ExpectedDraftVersion); err != nil {
		return reply{}, err
	}
	if body.Settings == nil && body.BaseRevision == nil && body.ChangeReasonCode == nil {
		return reply{}, invalid("Provide settings, base_revision or change_reason_code")
	}
	if body.ChangeReasonCode != nil {
		if !validID(*body.ChangeReasonCode) {
			return reply{}, invalid("Invalid change_reason_code")
		}
		d.ChangeReasonCode = *body.ChangeReasonCode
	}
	active, err := op.latestReleaseRevision(d.Target)
	if err != nil {
		return reply{}, err
	}
	rebased := body.BaseRevision != nil && *body.BaseRevision != d.BaseRevision
	if body.BaseRevision != nil {
		if *body.BaseRevision < 0 {
			return reply{}, invalid("Invalid base_revision")
		}
		if *body.BaseRevision != active.Revision {
			return reply{}, errReleaseBase
		}
		d.BaseRevision = *body.BaseRevision
	}
	before, err := decodeReleaseSettings(d.Target, active.Settings)
	if err != nil {
		return reply{}, err
	}
	candidate, err := decodeReleaseSettings(d.Target, d.Settings)
	if err != nil {
		return reply{}, err
	}
	originalLifecycle := candidate.lifecycle
	lifecycleProvided := false
	if rebased && body.Settings == nil && candidate.assignment != nil {
		candidate.assignment.ProviderModelRef = ProviderModelRef{}
	}
	if rebased && d.RestoredFromRevision == 0 {
		candidate.inheritMissingResources(before)
	}
	if body.Settings != nil {
		replacement, err := decodeReleaseCandidate(d.Target, body.Settings, candidate)
		if err != nil {
			return reply{}, err
		}
		lifecycleProvided = replacement.lifecycleProvided
		if !bytes.Equal(replacement.json(), candidate.json()) {
			d.RestoredFromRevision = 0
		}
		candidate = replacement
	}
	grant, platformOnly, err := op.releaseCandidateGrant(d.Target, before, candidate)
	if err != nil {
		return reply{}, err
	}
	changes := lifecycleChanges(originalLifecycle, candidate.lifecycle)
	if rebased && len(changes) == 0 {
		// Rebasing can make an unchanged draft overwrite newly published values.
		changes = lifecycleChanges(before.lifecycle, candidate.lifecycle)
	}
	if len(changes) != 0 || lifecycleProvided {
		if err := op.requireAgentLifecycleEdit(d.Target); err != nil {
			return reply{}, err
		}
		if !equalLifecycleField(originalLifecycle.OwnerActorID, candidate.lifecycle.OwnerActorID) {
			if err := op.validateAgentLifecycleOwner(candidate.lifecycle.OwnerActorID); err != nil {
				return reply{}, err
			}
		}
	}
	d.DraftVersion++
	d.Settings, d.UpdatedAt = candidate.json(), op.now
	d.State, d.Preflight, d.Review = "draft", nil, nil
	if editor := op.actor.Actor.ID; editor != "" && editor != d.AuthorID && !slices.Contains(d.editorIDs, editor) {
		d.editorIDs = append(d.editorIDs, editor)
	}
	result, err := op.exec(`UPDATE gateway_release_drafts SET version=$2,base_revision=$3,settings=$4,platform_only=$5,
		change_reason_code=$6,updated_at=$7,restored_from_revision=$8,editor_ids=$9,preflight=NULL,dependency_hash=NULL
		WHERE id=$1 AND version=$10 AND published_revision=0`, d.DraftID, d.DraftVersion, d.BaseRevision, nullableReleaseJSON(d.Settings),
		platformOnly, d.ChangeReasonCode, d.UpdatedAt, d.RestoredFromRevision, pq.Array(d.editorIDs), body.ExpectedDraftVersion)
	if err != nil {
		return reply{}, err
	}
	if count, _ := result.RowsAffected(); count != 1 {
		return reply{}, errReleaseDraftVersion
	}
	op.auditReleaseDraft(d.ReleaseDraft)
	op.auditAgentLifecycle(grant, d.BaseRevision, changes)
	if op.event.Actor != nil {
		op.event.Actor.Role = grant.Role
	}
	return respond(http.StatusOK, op.projectReleaseDraft(d.ReleaseDraft, op.canReadAgentLifecycle())), nil
}

// Drafts created before resource settings existed may be rebased onto a revision
// with those settings. Keep any explicit draft settings, including empty lists.
func (s *releaseSettings) inheritMissingResources(active releaseSettings) {
	if s.agent != nil && active.agent != nil && s.agent.Resources == nil {
		s.agent.Resources = active.agent.Resources
	}
	if s.assignment == nil || active.assignment == nil {
		return
	}
	if s.assignment.ResourceDelegation == nil {
		s.assignment.ResourceDelegation = active.assignment.ResourceDelegation
	}
	if s.assignment.Customization.Resources == nil {
		s.assignment.Customization.Resources = active.assignment.Customization.Resources
	}
	s.assignment.clearRevokedCustomization(active.assignment.ResourceDelegation)
}
