package gateway

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/lib/pq"
	"github.com/whippet/corgi/internal/agentresources"
)

type agentResourcePolicyAuthority struct {
	CredentialID string   `json:"credential_id,omitempty"`
	OIDCClientID string   `json:"oidc_client_id,omitempty"`
	OIDCGroups   []string `json:"oidc_groups,omitempty"`
	Workbench    bool     `json:"workbench,omitempty"`
}

func (op *operation) captureAgentResourcePolicyAuthority() (agentResourcePolicyAuthority, error) {
	a := agentResourcePolicyAuthority{CredentialID: op.actor.credentialID}
	if op.hasAction(workbenchAssign) && !op.legacyGlobalWorkbenchAction(workbenchAssign) {
		a.Workbench = true
		return a, nil
	}
	if op.actor.sessionHash != nil && a.CredentialID == "" {
		err := op.row(`SELECT oidc_client_id,approved_groups FROM gateway_sessions WHERE token_hash=$1 AND source='oidc'`,
			op.actor.sessionHash).Scan(&a.OIDCClientID, pq.Array(&a.OIDCGroups))
		return a, err
	}
	return a, nil
}

func (op *operation) agentResourcePolicyGrantRevoked(actorID string, role string) (bool, error) {
	var revoked bool
	err := op.row(`SELECT EXISTS (SELECT 1 FROM gateway_admin_grant_revocations WHERE actor_id=$1
		AND role=$2 AND project_id='' AND workspace_id='' AND permission='')`, actorID, role).Scan(&revoked)
	return revoked, err
}

func (op *operation) agentResourcePolicyAuthorityActive(actor Actor, a agentResourcePolicyAuthority) (bool, error) {
	if actor.Kind != "human" || actor.Role != workbenchSuperadmin || !validID(actor.ID) {
		return false, nil
	}
	if a.Workbench {
		return op.workbenchReviewAuthorized(actor.ID, Scope{}, workbenchProjectRoute(workbenchAssign, workbenchSuperadmin))
	}
	revoked, err := op.agentResourcePolicyGrantRevoked(actor.ID, actor.Role)
	if err != nil || revoked {
		return false, err
	}
	if a.CredentialID != "" {
		var hash []byte
		err := op.row(`SELECT token_hash FROM gateway_bootstrap_credentials WHERE id=$1 AND actor_id=$2
			AND purpose='emergency' AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at>$3)`,
			a.CredentialID, actor.ID, op.now).Scan(&hash)
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return err == nil && op.gateway.configuredCredential(hash, "emergency"), err
	}
	if a.OIDCClientID == "" {
		return true, nil
	}
	oidc := op.gateway.oidc
	if oidc == nil || oidc.oauth.ClientID != a.OIDCClientID {
		return false, nil
	}
	var issuer string
	err = op.row(`SELECT issuer FROM gateway_admin_actors WHERE id=$1`, actor.ID).Scan(&issuer)
	if errors.Is(err, sql.ErrNoRows) || err == nil && issuer != oidc.issuer {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	grants, err := op.oidcGrants(actor.ID, a.OIDCGroups)
	return slices.ContainsFunc(grants, func(g RoleAssignment) bool {
		return g.Role == workbenchSuperadmin && g.Scope == (Scope{})
	}), err
}

type agentResourcePolicyPreflightInput struct {
	Expected int64 `json:"expected_draft_version"`
}

type agentResourcePolicyDecisionInput struct {
	agentResourcePolicyPreflightInput
	PreflightID     string `json:"preflight_id"`
	PreflightDigest string `json:"preflight_digest"`
}

func (input agentResourcePolicyDecisionInput) validate() error {
	if input.Expected <= 0 || !validID(input.PreflightID) || !agentResourceDigestPattern.MatchString(input.PreflightDigest) {
		return invalid("Expected a positive expected_draft_version and a valid preflight ID and digest")
	}
	return nil
}

type agentResourcePolicyReview struct {
	ResourceID      string    `json:"resource_id"`
	BaseRevision    int64     `json:"base_revision"`
	DraftVersion    int64     `json:"draft_version"`
	PreflightID     string    `json:"preflight_id"`
	PreflightDigest string    `json:"preflight_digest"`
	Actor           Actor     `json:"actor"`
	Scope           Scope     `json:"scope"`
	At              time.Time `json:"at"`
	Decision        string    `json:"decision"`
	Reason          string    `json:"reason"`
}

func preflightAgentResourcePolicyDraft(op *operation, resource storedAgentResource) (reply, error) {
	var body agentResourcePolicyPreflightInput
	if err := decodeAgentResourcePolicy(op.request, &body); err != nil {
		return reply{}, err
	}
	if err := positiveAgentResourceDraftVersion(body.Expected); err != nil {
		return reply{}, err
	}
	p, d, err := op.expectedAgentResourcePolicyDraft(resource.ResourceID, body.Expected)
	if err != nil {
		return reply{}, err
	}
	if d.State == "rejected" {
		return reply{}, errReleaseRejected
	}
	report, err := op.computeAgentResourcePolicyPreflight(resource, p.Settings, d)
	if err != nil {
		return reply{}, err
	}
	if d.Preflight != nil {
		reviewActive := true
		if d.Review != nil {
			reviewActive, err = op.agentResourcePolicyAuthorityActive(d.Review.Actor, d.reviewAuthority)
			if err != nil {
				return reply{}, err
			}
		}
		if reviewActive && report.PreflightDigest == d.Preflight.PreflightDigest {
			return respond(http.StatusOK, d.Preflight), nil
		}
		d.DraftVersion, err = op.nextAgentResourcePolicyDraftVersion(d.ResourceID)
		if err != nil {
			return reply{}, err
		}
		report.bindDraftVersion(d.DraftVersion)
	}
	report.PreflightID, err = randomID("policy-preflight-")
	if err != nil {
		return reply{}, err
	}
	preflight, err := json.Marshal(report.agentResourcePolicyPreflight)
	if err != nil {
		return reply{}, err
	}
	impacts, err := json.Marshal(report.details)
	if err != nil {
		return reply{}, err
	}
	_, err = op.exec(`UPDATE gateway_agent_resource_policy_drafts SET preflight=$2,impacts=$3,
		review=NULL,review_authority=NULL,updated_at=$4 WHERE resource_id=$1`, d.ResourceID, preflight, impacts, op.now)
	return respond(http.StatusOK, report.agentResourcePolicyPreflight), err
}

func approveAgentResourcePolicyDraft(op *operation, resource storedAgentResource) (reply, error) {
	return op.reviewAgentResourcePolicyDraft(resource, "approved")
}

func rejectAgentResourcePolicyDraft(op *operation, resource storedAgentResource) (reply, error) {
	return op.reviewAgentResourcePolicyDraft(resource, "rejected")
}

func (op *operation) reviewAgentResourcePolicyDraft(resource storedAgentResource, decision string) (reply, error) {
	var body struct {
		agentResourcePolicyDecisionInput
		Reason string `json:"reason"`
	}
	if err := decodeAgentResourcePolicy(op.request, &body); err != nil {
		return reply{}, err
	}
	if err := body.validate(); err != nil {
		return reply{}, err
	}
	if !validID(body.Reason) {
		return reply{}, invalidAgentResourceField("/reason", "Invalid reason")
	}
	p, d, err := op.expectedAgentResourcePolicyDraft(resource.ResourceID, body.Expected)
	if err != nil {
		return reply{}, err
	}
	if d.Author.ID == op.actor.Actor.ID || slices.Contains(d.editorIDs, op.actor.Actor.ID) {
		return reply{}, errForbidden
	}
	if err := d.verifyPreflightBinding(body.agentResourcePolicyDecisionInput); err != nil {
		return reply{}, err
	}
	if d.Review != nil {
		if d.Review.Actor.ID == op.actor.Actor.ID && d.Review.Decision == decision && d.Review.Reason == body.Reason {
			op.event.Action = ""
			return respond(http.StatusOK, d.Review), nil
		}
		return reply{}, errState
	}
	report, err := op.computeAgentResourcePolicyPreflight(resource, p.Settings, d)
	if err != nil {
		return reply{}, err
	}
	if report.PreflightDigest != d.Preflight.PreflightDigest {
		return reply{}, errReleaseDependencies
	}
	if decision == "approved" {
		if len(report.Blockers) != 0 {
			return reply{}, errReleaseBlocked
		}
		authorActive, err := op.agentResourcePolicyAuthorityActive(d.Author, d.authorAuthority)
		if err != nil {
			return reply{}, err
		}
		if !authorActive {
			return reply{}, errForbidden
		}
	}
	review := agentResourcePolicyReview{
		ResourceID: d.ResourceID, BaseRevision: d.BaseRevision, DraftVersion: d.DraftVersion,
		PreflightID: body.PreflightID, PreflightDigest: body.PreflightDigest,
		Actor: op.actor.Actor, Scope: Scope{}, At: op.now, Decision: decision, Reason: body.Reason,
	}
	data, err := json.Marshal(review)
	if err != nil {
		return reply{}, err
	}
	authority, err := op.captureAgentResourcePolicyAuthority()
	if err != nil {
		return reply{}, err
	}
	auth, err := json.Marshal(authority)
	if err != nil {
		return reply{}, err
	}
	_, err = op.exec(`UPDATE gateway_agent_resource_policy_drafts SET review=$2,review_authority=$3,updated_at=$4
		WHERE resource_id=$1`, d.ResourceID, data, auth, op.now)
	op.event.ReasonCode, op.event.ChangeReasonCode = decision, body.Reason
	return respond(http.StatusOK, review), err
}

func (d storedAgentResourcePolicyDraft) verifyPreflightBinding(input agentResourcePolicyDecisionInput) error {
	if d.Preflight == nil {
		return errReleasePreflight
	}
	if d.Preflight.PreflightID != input.PreflightID || d.Preflight.PreflightDigest != input.PreflightDigest {
		return errReleaseDependencies
	}
	return nil
}

func publishAgentResourcePolicy(op *operation, resource storedAgentResource) (reply, error) {
	var body struct {
		agentResourcePolicyDecisionInput
		Key string `json:"idempotency_key"`
	}
	if err := decodeAgentResourcePolicy(op.request, &body); err != nil {
		return reply{}, err
	}
	return op.idempotentAgentResourcePolicy(resource.ResourceID, body.Key, body, func() (reply, error) {
		if err := body.validate(); err != nil {
			return reply{}, err
		}
		p, d, err := op.expectedAgentResourcePolicyDraft(resource.ResourceID, body.Expected)
		if err != nil {
			return reply{}, err
		}
		if d.State == "rejected" {
			return reply{}, errReleaseRejected
		}
		if err := d.verifyPreflightBinding(body.agentResourcePolicyDecisionInput); err != nil {
			return reply{}, err
		}
		report, err := op.computeAgentResourcePolicyPreflight(resource, p.Settings, d)
		if err != nil {
			return reply{}, err
		}
		if report.PreflightDigest != d.Preflight.PreflightDigest {
			return reply{}, errReleaseDependencies
		}
		if len(report.Blockers) != 0 {
			return reply{}, errReleaseBlocked
		}
		reviewActive, err := op.agentResourcePolicyApprovalActive(d)
		if err != nil {
			return reply{}, err
		}
		if !reviewActive {
			return reply{}, errReleaseApproval
		}
		if op.actor.Actor.ID != d.Author.ID && op.actor.Actor.ID != d.Review.Actor.ID {
			return reply{}, errForbidden
		}
		authorActive, err := op.agentResourcePolicyAuthorityActive(d.Author, d.authorAuthority)
		if err != nil {
			return reply{}, err
		}
		if !authorActive {
			return reply{}, errForbidden
		}
		return op.commitAgentResourcePolicy(p, d)
	})
}

func (op *operation) agentResourcePolicyApprovalActive(d storedAgentResourcePolicyDraft) (bool, error) {
	r := d.Review
	if r == nil || r.Decision != "approved" || r.Scope != (Scope{}) || r.Actor.ID == d.Author.ID ||
		slices.Contains(d.editorIDs, r.Actor.ID) || r.ResourceID != d.ResourceID || r.BaseRevision != d.BaseRevision ||
		r.DraftVersion != d.DraftVersion || r.PreflightID != d.Preflight.PreflightID || r.PreflightDigest != d.Preflight.PreflightDigest {
		return false, nil
	}
	return op.agentResourcePolicyAuthorityActive(r.Actor, d.reviewAuthority)
}

func (op *operation) commitAgentResourcePolicy(prior storedAgentResourcePolicy, d storedAgentResourcePolicyDraft) (reply, error) {
	revision := prior.Revision + 1
	for _, override := range d.Settings.ProjectOverrides {
		rule, err := json.Marshal(override.Rule)
		if err != nil {
			return reply{}, err
		}
		if _, err := op.exec(`INSERT INTO gateway_agent_resource_policy_project_overrides (resource_id,policy_revision,project_id,rule)
			VALUES ($1,$2,$3,$4)`, d.ResourceID, revision, override.ProjectID, rule); err != nil {
			return reply{}, err
		}
	}
	baseline, err := json.Marshal(d.Settings.Baseline)
	if err != nil {
		return reply{}, err
	}
	publisher, err := json.Marshal(op.actor.Actor)
	if err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`INSERT INTO gateway_agent_resource_policy_versions
		(resource_id,revision,previous_revision,draft_version,baseline,author,published_by,published_at,
		reason,clear_emergency_disable_ids,preflight,review)
		SELECT resource_id,$2,base_revision,$3,$4,author,$5,$6,reason,$7,preflight,review
		FROM gateway_agent_resource_policy_drafts WHERE resource_id=$1`,
		d.ResourceID, revision, d.DraftVersion, baseline, publisher, op.now, pq.Array(d.Settings.ClearEmergencyDisableIDs)); err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`UPDATE gateway_agent_resource_policy_current SET revision=$2 WHERE resource_id=$1`, d.ResourceID, revision); err != nil {
		return reply{}, err
	}
	if err := op.resetAgentResourcePolicySelections(prior.Settings, d, revision, publisher); err != nil {
		return reply{}, err
	}
	if len(d.Settings.ClearEmergencyDisableIDs) > 0 {
		if _, err := op.exec(`UPDATE gateway_agent_resource_policy_emergency_blocks SET restored_by_revision=$3
			WHERE resource_id=$1 AND operation_id=ANY($2) AND restored_by_revision IS NULL`,
			d.ResourceID, pq.Array(d.Settings.ClearEmergencyDisableIDs), revision); err != nil {
			return reply{}, err
		}
	}
	if _, err := op.exec(`DELETE FROM gateway_agent_resource_policy_drafts WHERE resource_id=$1`, d.ResourceID); err != nil {
		return reply{}, err
	}
	p, err := op.loadAgentResourcePolicyRevision(d.ResourceID, revision)
	op.event.ReasonCode, op.event.ChangeReasonCode, op.event.Revision = "published", d.Reason, revision
	return agentResourcePolicyVersionReply(p), err
}

func policyAllowsProjectSelection(rule agentresources.PlatformPolicyRule) bool {
	return rule.State == agentresources.PlatformPolicyOptional || rule.State == agentresources.PlatformPolicyDefaultOn
}

func (op *operation) resetAgentResourcePolicySelections(before agentresources.PlatformPolicyRules, d storedAgentResourcePolicyDraft, revision int64, publisher []byte) error {
	rows, err := op.rows(`SELECT project_id,selection,selection_version,policy_revision
		FROM gateway_agent_resource_policy_selections WHERE resource_id=$1 ORDER BY project_id`, d.ResourceID)
	if err != nil {
		return err
	}
	selections, err := collect(rows, scanAgentResourcePolicySelection)
	if err != nil {
		return err
	}
	for _, s := range selections {
		if policyAllowsProjectSelection(d.Settings.RuleForProject(s.ProjectID)) ||
			(!policyAllowsProjectSelection(before.RuleForProject(s.ProjectID)) && s.Selection == "inherit") {
			continue
		}
		if _, err := op.exec(`UPDATE gateway_agent_resource_policy_selections SET selection='inherit',
			selection_version=selection_version+1,policy_revision=$3,actor=$4,reason=$5,updated_at=$6
			WHERE project_id=$1 AND resource_id=$2`, s.ProjectID, d.ResourceID, revision, publisher, d.Reason, op.now); err != nil {
			return err
		}
		actor := op.actor.Actor
		if err := op.audit(AuditEvent{
			At: op.now, Action: "agent_resource_policy.selection.put", Outcome: "ok",
			ProjectID: s.ProjectID, ResourceID: d.ResourceID, Actor: &actor,
			ReasonCode: "policy_selection_reset", Reason: s.Selection, ChangeReasonCode: d.Reason,
			PreviousRevision: s.PolicyRevision, Revision: revision,
		}); err != nil {
			return err
		}
	}
	return nil
}

type storedAgentResourcePolicySelection struct {
	ProjectID        string
	Selection        string
	SelectionVersion int64
	PolicyRevision   int64
}

func scanAgentResourcePolicySelection(row scanner) (storedAgentResourcePolicySelection, error) {
	var s storedAgentResourcePolicySelection
	err := row.Scan(&s.ProjectID, &s.Selection, &s.SelectionVersion, &s.PolicyRevision)
	return s, err
}
