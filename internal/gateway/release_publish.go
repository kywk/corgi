package gateway

import (
	"bytes"
	"encoding/json"
	"net/http"
	"slices"
	"time"

	"github.com/lib/pq"
)

type ReleaseReview struct {
	DraftID          string    `json:"draft_id"`
	DraftVersion     int64     `json:"draft_version"`
	PreflightID      string    `json:"preflight_id"`
	ActorID          string    `json:"actor_id"`
	ActorRole        string    `json:"actor_role"`
	Scope            Scope     `json:"scope"`
	At               time.Time `json:"at"`
	ReasonCode       string    `json:"reason_code"`
	ChangeReasonCode string    `json:"change_reason_code"`
}

func (op *operation) releaseVersionRequest() (storedReleaseDraft, RoleAssignment, error) {
	if !op.namedReleaseActor() {
		return storedReleaseDraft{}, RoleAssignment{}, errForbidden
	}
	d, grant, err := op.authorizedReleaseDraft()
	if err != nil {
		return d, grant, err
	}
	var body struct {
		ExpectedDraftVersion int64 `json:"expected_draft_version"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return d, grant, err
	}
	return d, grant, d.checkExpectedVersion(body.ExpectedDraftVersion)
}

func (op *operation) releaseCandidates(d ReleaseDraft) (before, after releaseSettings, err error) {
	current, err := op.latestReleaseRevision(d.Target)
	if err != nil {
		return before, after, err
	}
	if current.Revision != d.BaseRevision {
		return before, after, errReleaseBase
	}
	before, err = decodeReleaseSettings(d.Target, current.Settings)
	if err != nil {
		return before, after, err
	}
	after, err = decodeReleaseSettings(d.Target, d.Settings)
	if before.agent != nil {
		before.agent.Revision = current.Revision
	}
	if after.agent != nil {
		after.agent.Revision = current.Revision + 1
	}
	if before.assignment != nil {
		before.assignment.Revision = current.Revision
	}
	if after.assignment != nil {
		after.assignment.Revision = current.Revision + 1
	}
	return before, after, err
}

func preflightReleaseDraft(op *operation) (reply, error) {
	d, _, err := op.releaseVersionRequest()
	if err != nil {
		return reply{}, err
	}
	if d.State == "rejected" {
		return reply{}, errReleaseRejected
	}
	before, after, err := op.releaseCandidates(d.ReleaseDraft)
	if err != nil {
		return reply{}, err
	}
	preview, hash, err := op.computeReleasePreflight(d.ReleaseDraft, before, after)
	if err != nil {
		return reply{}, err
	}
	if d.Preflight != nil && bytes.Equal(d.dependencyHash, hash) {
		valid := true
		if d.Review != nil {
			valid, err = op.releaseReviewAuthorized(d)
			if err != nil {
				return reply{}, err
			}
		}
		if valid {
			return respond(http.StatusOK, projectLifecyclePreflight(d.Preflight, op.canReadAgentLifecycle())), nil
		}
	}
	if d.Preflight != nil {
		// A reviewer using the previous preview must also see a new draft version.
		preview.DraftVersion++
	}
	preview.PreflightID, err = randomID("preflight-")
	if err != nil {
		return reply{}, err
	}
	payload, err := json.Marshal(preview)
	if err != nil {
		return reply{}, err
	}
	_, err = op.exec(`UPDATE gateway_release_drafts SET version=$2,preflight=$3,dependency_hash=$4,updated_at=$5
		WHERE id=$1`, d.DraftID, preview.DraftVersion, payload, hash, op.now)
	return respond(http.StatusOK, projectLifecyclePreflight(&preview, op.canReadAgentLifecycle())), err
}

func (op *operation) verifyReleasePreflight(d storedReleaseDraft, before, after releaseSettings) error {
	if d.State == "rejected" {
		return errReleaseRejected
	}
	if d.Preflight == nil {
		return errReleasePreflight
	}
	_, hash, err := op.computeReleasePreflight(d.ReleaseDraft, before, after)
	if err == errNotFound || hash != nil && !bytes.Equal(d.dependencyHash, hash) {
		return errReleaseDependencies
	}
	return err
}

func approveReleaseDraft(op *operation) (reply, error) { return op.reviewReleaseDraft(false) }
func rejectReleaseDraft(op *operation) (reply, error)  { return op.reviewReleaseDraft(true) }

func (op *operation) reviewReleaseDraft(reject bool) (reply, error) {
	d, grant, err := op.releaseVersionRequest()
	if err != nil {
		return reply{}, err
	}
	id := op.actor.Actor.ID
	if id == d.AuthorID || slices.Contains(d.editorIDs, id) {
		return reply{}, errForbidden
	}
	before, after, err := op.releaseCandidates(d.ReleaseDraft)
	if err != nil {
		return reply{}, err
	}
	if err := op.verifyReleasePreflight(d, before, after); err != nil {
		return reply{}, err
	}
	decision := "rejected"
	if !reject {
		if d.Review != nil {
			return reply{}, errState
		}
		if d.Preflight.Blocked {
			return reply{}, errReleaseBlocked
		}
		decision = "approved"
	}
	r := ReleaseReview{
		DraftID: d.DraftID, DraftVersion: d.DraftVersion, PreflightID: d.Preflight.PreflightID,
		ActorID: id, ActorRole: grant.Role, Scope: grant.Scope, At: op.now, ReasonCode: decision,
		ChangeReasonCode: d.ChangeReasonCode,
	}
	payload, err := json.Marshal(r)
	if err != nil {
		return reply{}, err
	}
	var configID string
	var groups []string
	if op.actor.sessionHash != nil && op.actor.credentialID == "" {
		if err := op.row(`SELECT ldap_config_id,approved_groups FROM gateway_sessions WHERE token_hash=$1 AND source='ldap'`,
			op.actor.sessionHash).Scan(&configID, pq.Array(&groups)); err != nil {
			return reply{}, err
		}
	}
	if _, err := op.exec(`INSERT INTO gateway_release_reviews
		(draft_id,draft_version,preflight_id,rejected,review,credential_id,ldap_config_id,ldap_groups)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`,
		r.DraftID, r.DraftVersion, r.PreflightID, reject, payload, op.actor.credentialID, configID, pq.Array(groups)); err != nil {
		return reply{}, err
	}
	op.event.ReasonCode = r.ReasonCode
	return respond(http.StatusOK, r), nil
}

func (op *operation) releaseReviewAuthorized(d storedReleaseDraft) (bool, error) {
	r := d.Review
	if r == nil || r.ActorID == "" || r.ActorID == d.AuthorID || slices.Contains(d.editorIDs, r.ActorID) ||
		r.DraftID != d.DraftID || r.DraftVersion != d.DraftVersion || r.PreflightID != d.Preflight.PreflightID ||
		!r.Scope.covers(d.Target.Scope) {
		return false, nil
	}
	active, err := op.reviewAuthorityActive(r.ActorID, workbenchPublish, d.Target.Scope,
		d.reviewCredentialID, d.reviewLDAPConfigID, d.reviewLDAPGroups)
	if err != nil || !active || !d.platformOnly && d.Target.ProjectID != "" {
		return active, err
	}
	return op.reviewAuthorityActive(r.ActorID, workbenchPlatformPolicyWrite, d.Target.Scope,
		d.reviewCredentialID, d.reviewLDAPConfigID, d.reviewLDAPGroups)
}

func publishReleaseDraft(op *operation) (reply, error) {
	d, grant, err := op.releaseVersionRequest()
	if err != nil {
		return reply{}, err
	}
	before, after, err := op.releaseCandidates(d.ReleaseDraft)
	if err != nil {
		return reply{}, err
	}
	if err := op.verifyReleasePreflight(d, before, after); err != nil {
		return reply{}, err
	}
	if d.Preflight.Blocked {
		for _, check := range d.Preflight.TargetChecks {
			if check.PlatformCase != nil {
				return reply{}, platformCaseError(AgentResourceProblem{Code: check.ReasonCode,
					Field: check.Field, PlatformCase: check.PlatformCase})
			}
		}
		return reply{}, errReleaseBlocked
	}
	if d.Preflight.ApprovalRequired || d.Review != nil {
		authorized, err := op.releaseReviewAuthorized(d)
		if err != nil {
			return reply{}, err
		}
		if !authorized {
			return reply{}, errReleaseApproval
		}
	}

	v := ReleaseRevision{
		Target: d.Target, Revision: d.BaseRevision + 1, PreviousRevision: d.BaseRevision,
		RestoredFromRevision: d.RestoredFromRevision, PublishedBy: op.actor.Actor.ID, PublishedAt: op.now,
		DraftID: d.DraftID, DraftVersion: d.DraftVersion, ChangeReasonCode: d.ChangeReasonCode,
		Deleted: after.deleted(), Settings: d.Settings, Preflight: d.Preflight, Review: d.Review,
	}
	if after.assignment != nil {
		// Pin the catalog revision verified by preflight, just as saveWorkspaceAgent does.
		v.Settings = after.json()
	}
	if err := op.recordPublishedRevision(v); err != nil {
		return reply{}, err
	}
	if err := op.applyReleaseRevision(v, before, after); err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`UPDATE gateway_release_drafts SET published_revision=$2,updated_at=$3 WHERE id=$1`,
		d.DraftID, v.Revision, op.now); err != nil {
		return reply{}, err
	}
	op.event.Revision, op.event.PreviousRevision = v.Revision, v.PreviousRevision
	op.auditAgentLifecycle(grant, v.PreviousRevision, lifecycleChanges(before.lifecycle, after.lifecycle))
	op.event.ReasonCode = "published"
	if v.RestoredFromRevision != 0 {
		op.event.Action, op.event.ReasonCode = "revision.rollback", "restored"
	}
	projectReleaseRevision(&v, true, v.Target.ProjectID == "" && op.canReadAgentLifecycle(), v.Target.Scope, false)
	v.Target = publicReleaseTarget(v.Target)
	return respond(http.StatusOK, v), op.expire()
}

func (op *operation) recordPublishedRevision(v ReleaseRevision) error {
	preflight, err := json.Marshal(v.Preflight)
	if err != nil {
		return err
	}
	var review []byte
	if v.Review != nil {
		review, err = json.Marshal(v.Review)
		if err != nil {
			return err
		}
	}
	_, err = op.exec(`INSERT INTO gateway_release_revisions
		(project_id,workspace_id,agent_id,revision,published_at,published_by,change_reason_code,settings,
		draft_id,draft_version,restored_from_revision,preflight,review) VALUES (NULLIF($1,''),NULLIF($2,''),$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
		v.Target.ProjectID, v.Target.WorkspaceID, v.Target.AgentID, v.Revision, v.PublishedAt, v.PublishedBy,
		v.ChangeReasonCode, nullableReleaseJSON(v.Settings), v.DraftID, v.DraftVersion, v.RestoredFromRevision,
		preflight, nullableReleaseJSON(review))
	return err
}

func (op *operation) applyReleaseRevision(v ReleaseRevision, before, after releaseSettings) error {
	t := v.Target
	if t.AgentID == workbenchPublicationSubject {
		return op.publishAliases(v, after.publication)
	}
	key, _ := json.Marshal(t)
	if _, err := op.exec(`SELECT set_config('gateway.release_target',$1,true),set_config('gateway.release_actor',$2,true)`,
		string(key), v.PublishedBy); err != nil {
		return err
	}
	if t.ProjectID == "" {
		switch {
		case after.agent == nil:
			return op.removeCompanyAgent(t.AgentID)
		case v.PreviousRevision == 0:
			return op.insertCompanyAgent(*after.agent)
		default:
			return op.saveCompanyAgent(*after.agent, before.agent)
		}
	}
	if after.assignment == nil {
		return op.removeWorkspaceAgent(t)
	}
	return op.saveWorkspaceAgent(*after.assignment)
}
