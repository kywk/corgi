package gateway

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/lib/pq"
)

type AgentResourcePreflight struct {
	PreflightID    string                       `json:"preflight_id"`
	ResourceID     string                       `json:"resource_id"`
	BaseRevision   int64                        `json:"base_revision"`
	DraftVersion   int64                        `json:"draft_version"`
	At             time.Time                    `json:"at"`
	ReviewRequired bool                         `json:"review_required"`
	Blockers       []AgentResourceProblem       `json:"blockers"`
	RudyEvidence   *rudyResourceReleaseEvidence `json:"rudy_evidence,omitempty"`
	PlatformCases  []rudyPlatformCaseResults    `json:"platform_cases,omitempty"`
}

type AgentResourceReview struct {
	ResourceID       string    `json:"resource_id"`
	DraftVersion     int64     `json:"draft_version"`
	PreflightID      string    `json:"preflight_id"`
	Actor            Actor     `json:"actor"`
	Scope            Scope     `json:"scope"`
	At               time.Time `json:"at"`
	Decision         string    `json:"decision"`
	ChangeReasonCode string    `json:"change_reason_code"`
}

type agentResourceGovernance struct {
	Enabled        bool
	GlobalVersion  int64
	ProjectVersion int64
}

func (op *operation) agentResourceGovernance(projectID string) (agentResourceGovernance, error) {
	var g agentResourceGovernance
	// The same global and project switches as releaseGovernance also supply
	// generations here, so toggling a switch back still invalidates preflight.
	err := op.row(`SELECT COALESCE(bool_or(enabled),false),
		COALESCE(max(version) FILTER (WHERE workspace_id IS NULL AND project_id IS NULL),0),
		COALESCE(max(version) FILTER (WHERE workspace_id=$1 AND project_id=$2),0)
		FROM gateway_release_governance WHERE workspace_id IS NULL OR (workspace_id=$1 AND project_id=$2)`,
		op.event.WorkspaceID, projectID).
		Scan(&g.Enabled, &g.GlobalVersion, &g.ProjectVersion)
	return g, err
}

func (op *operation) agentResourceDraftAccess(projectID string, alwaysNamed bool) (agentResourceGovernance, error) {
	g, err := op.agentResourceGovernance(projectID)
	if err == nil && (g.Enabled || alwaysNamed) && !op.namedReleaseActor() {
		err = errForbidden
	}
	return g, err
}

var errAgentResourceNamedAuthor = &apiError{http.StatusConflict, "invalid_state", "A named administrator must update this draft before review or publication"}

func (op *operation) expectedAgentResourceDraft(r storedAgentResource, expected int64, g agentResourceGovernance) (storedAgentResourceDraft, error) {
	d, err := op.openAgentResourceDraft(r, g.Enabled)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return d, errAgentResourceDraftVersion
	case err != nil:
		return d, err
	case (d.ReviewRequired || r.rudyEvidence) && !op.namedReleaseActor():
		return d, errForbidden
	case d.DraftVersion != expected:
		return d, errAgentResourceDraftVersion
	case d.BaseRevision != r.LatestRevision:
		return d, errAgentResourceBase
	}
	op.auditAgentResourceDraft(d.AgentResourceDraft)
	if (d.ReviewRequired || r.rudyEvidence) && d.Author.Kind != "human" {
		return d, errAgentResourceNamedAuthor
	}
	return d, nil
}

func positiveAgentResourceDraftVersion(version int64) error {
	if version <= 0 {
		return invalidAgentResourceField("/expected_draft_version", "A positive expected_draft_version is required")
	}
	return nil
}

func (op *operation) computeAgentResourcePreflight(r storedAgentResource, d storedAgentResourceDraft, g agentResourceGovernance) (AgentResourcePreflight, []byte, error) {
	p := AgentResourcePreflight{
		ResourceID: d.ResourceID, BaseRevision: d.BaseRevision, DraftVersion: d.DraftVersion,
		At: op.now, ReviewRequired: d.ReviewRequired, Blockers: []AgentResourceProblem{},
	}
	if err := d.Settings.validate(r.Kind); err != nil {
		var fault *agentResourceError
		if !errors.As(err, &fault) {
			return p, nil, err
		}
		p.Blockers = append(p.Blockers, fault.AgentResourceProblem)
	} else if d.Settings.Package != nil {
		problems, err := op.draftAgentResourceAttachmentProblems(d)
		if err != nil {
			return p, nil, err
		}
		p.Blockers = problems
	}
	plan, err := op.rudyResourcePlan(r)
	if err != nil {
		return p, nil, err
	}
	var evidenceBlockers []AgentResourceProblem
	p.RudyEvidence, evidenceBlockers, err = op.rudyReleaseEvidence(r, d, plan)
	if err != nil {
		return p, nil, err
	}
	p.Blockers = append(p.Blockers, evidenceBlockers...)
	p.PlatformCases, err = op.rudyPlatformCases(r, d, storedAgentResourceDraft{}, plan, false)
	if err != nil {
		return p, nil, err
	}
	p.Blockers = append(p.Blockers, platformCaseBlockers(p.PlatformCases)...)
	deps := struct {
		ResourceID                 string
		BaseRevision, DraftVersion int64
		Governance                 agentResourceGovernance
		Settings                   AgentResourceSettings
		PackageBlockers            []AgentResourceProblem       `json:",omitempty"`
		RudyEvidence               *rudyResourceReleaseEvidence `json:",omitempty"`
		PlatformCases              []rudyPlatformCaseResults    `json:",omitempty"`
	}{d.ResourceID, d.BaseRevision, d.DraftVersion, g, d.Settings, p.Blockers, p.RudyEvidence, p.PlatformCases}
	return p, jsonHash(deps), nil
}

func preflightAgentResourceDraft(op *operation, projectID string) (reply, error) {
	g, err := op.agentResourceDraftAccess(projectID, false)
	if err != nil {
		return reply{}, err
	}
	r, err := op.requestedAgentResource(projectID, true)
	if err != nil {
		return reply{}, err
	}
	if r.Archive != nil {
		return reply{}, errAgentResourceArchived
	}
	var body struct {
		Expected int64 `json:"expected_draft_version"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if err := positiveAgentResourceDraftVersion(body.Expected); err != nil {
		return reply{}, err
	}
	d, err := op.expectedAgentResourceDraft(r, body.Expected, g)
	if err != nil {
		return reply{}, err
	}
	if d.State == "rejected" {
		return reply{}, errReleaseRejected
	}
	p, hash, err := op.computeAgentResourcePreflight(r, d, g)
	if err != nil {
		return reply{}, err
	}
	if d.Preflight != nil {
		if bytes.Equal(hash, d.dependencyHash) {
			valid := true
			if d.Review != nil {
				valid, err = op.agentResourceReviewValid(r, d)
				if err != nil {
					return reply{}, err
				}
			}
			if valid {
				return respond(http.StatusOK, d.Preflight), nil
			}
		}
		// A reviewer holding the previous preflight must observe a new version.
		d.DraftVersion, err = op.nextAgentResourceDraftVersion(r)
		if err != nil {
			return reply{}, err
		}
		p, hash, err = op.computeAgentResourcePreflight(r, d, g)
		if err != nil {
			return reply{}, err
		}
	}
	p.PreflightID, err = randomID("preflight-")
	if err != nil {
		return reply{}, err
	}
	data, err := json.Marshal(p)
	if err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`UPDATE gateway_agent_resource_drafts SET preflight=$2,dependency_hash=$3,updated_at=$4,
		review=NULL,review_credential_id='',review_ldap_config_id='',review_ldap_groups=NULL,review_workbench_grant=false WHERE resource_id=$1`,
		d.ResourceID, data, hash, op.now); err != nil {
		return reply{}, err
	}
	return respond(http.StatusOK, p), nil
}

func approveAgentResourceDraft(op *operation, projectID string) (reply, error) {
	return op.reviewAgentResourceDraft(projectID, "approved")
}

func rejectAgentResourceDraft(op *operation, projectID string) (reply, error) {
	return op.reviewAgentResourceDraft(projectID, "rejected")
}

func (op *operation) reviewAgentResourceDraft(projectID, decision string) (reply, error) {
	g, err := op.agentResourceDraftAccess(projectID, true)
	if err != nil {
		return reply{}, err
	}
	r, err := op.requestedAgentResource(projectID, true)
	if err != nil {
		return reply{}, err
	}
	if r.Archive != nil {
		return reply{}, errAgentResourceArchived
	}
	var body struct {
		Expected    int64  `json:"expected_draft_version"`
		PreflightID string `json:"preflight_id"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if err := positiveAgentResourceDraftVersion(body.Expected); err != nil {
		return reply{}, err
	}
	if !validID(body.PreflightID) {
		return reply{}, invalidAgentResourceField("/preflight_id", "Invalid preflight_id")
	}
	d, err := op.expectedAgentResourceDraft(r, body.Expected, g)
	if err != nil {
		return reply{}, err
	}
	if d.editedBy(op.actor.Actor.ID) {
		return reply{}, errForbidden
	}
	if d.Preflight == nil {
		return reply{}, errReleasePreflight
	}
	if d.Preflight.PreflightID != body.PreflightID {
		return reply{}, errReleaseDependencies
	}
	p, hash, err := op.computeAgentResourcePreflight(r, d, g)
	if err != nil {
		return reply{}, err
	}
	if !bytes.Equal(hash, d.dependencyHash) {
		return reply{}, errReleaseDependencies
	}
	if len(p.Blockers) > 0 {
		return reply{}, errReleaseBlocked
	}
	if d.Review != nil {
		if d.Review.Actor.ID == op.actor.Actor.ID && d.Review.Decision == decision {
			op.event.Action = ""
			return respond(http.StatusOK, d.Review), nil
		}
		return reply{}, errState
	}
	grants := op.assignmentsFor(agentResourceManagerGate.actions(), r.ownerScope())
	if len(grants) == 0 {
		return reply{}, errForbidden
	}
	actor := op.actor.Actor
	actor.Role = grants[0].Role
	review := AgentResourceReview{
		ResourceID: r.ResourceID, DraftVersion: d.DraftVersion, PreflightID: body.PreflightID,
		Actor: actor, Scope: grants[0].Scope, At: op.now, Decision: decision, ChangeReasonCode: d.ChangeReasonCode,
	}
	data, err := json.Marshal(review)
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
	if _, err := op.exec(`UPDATE gateway_agent_resource_drafts SET review=$2,review_credential_id=$3,
		review_ldap_config_id=$4,review_ldap_groups=$5,updated_at=$6,review_workbench_grant=$7 WHERE resource_id=$1`, d.ResourceID,
		data, op.actor.credentialID, configID, pq.Array(groups), op.now, true); err != nil {
		return reply{}, err
	}
	op.event.ReasonCode = decision
	if p.RudyEvidence != nil {
		op.event.RequestID = body.PreflightID
	}
	return respond(http.StatusOK, review), nil
}

func (d storedAgentResourceDraft) editedBy(actorID string) bool {
	return d.Author.Kind == "human" && d.Author.ID == actorID || slices.Contains(d.editorIDs, actorID)
}

func (op *operation) agentResourceReviewValid(r storedAgentResource, d storedAgentResourceDraft) (bool, error) {
	review := d.Review
	if review == nil || d.Preflight == nil || review.Decision != "approved" || review.Actor.Kind != "human" ||
		review.Actor.ID == "" || d.editedBy(review.Actor.ID) || review.ResourceID != r.ResourceID ||
		review.DraftVersion != d.DraftVersion || review.PreflightID != d.Preflight.PreflightID ||
		!slices.Contains([]string{workbenchSuperadmin, workbenchWorkspaceAdmin, workbenchWorkspaceManager}, review.Actor.Role) || !review.Scope.covers(r.ownerScope()) {
		return false, nil
	}
	revoked, err := op.actorRevoked(review.Actor.ID, agentResourceManagerGate.actions(), r.ownerScope())
	if err != nil || revoked {
		return false, err
	}
	if d.reviewCredentialID != "" {
		var hash []byte
		err := op.row(`SELECT token_hash FROM gateway_bootstrap_credentials WHERE id=$1 AND actor_id=$2
			AND purpose='emergency' AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at>$3)`,
			d.reviewCredentialID, review.Actor.ID, op.now).Scan(&hash)
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return err == nil && op.gateway.configuredCredential(hash, "emergency"), err
	}
	if d.reviewLDAPConfigID != "" {
		ldap := op.gateway.ldap
		if ldap == nil || d.reviewLDAPConfigID != ldap.configID {
			return false, nil
		}
		var issuer string
		err := op.row(`SELECT issuer FROM gateway_admin_actors WHERE id=$1`, review.Actor.ID).Scan(&issuer)
		if errors.Is(err, sql.ErrNoRows) || err == nil && issuer != ldap.issuer {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		assignments, err := op.currentAssignments(review.Actor.ID, d.reviewLDAPGroups, true)
		return slices.ContainsFunc(assignments, func(a RoleAssignment) bool {
			return a.Role == review.Actor.Role && a.Scope.covers(review.Scope)
		}), err
	}
	return true, nil
}

func publishAgentResource(op *operation, projectID string) (reply, error) {
	g, err := op.agentResourceDraftAccess(projectID, false)
	if err != nil {
		return reply{}, err
	}
	r, err := op.requestedAgentResource(projectID, true)
	if err != nil {
		return reply{}, err
	}
	var body struct {
		Expected    int64  `json:"expected_draft_version"`
		Key         string `json:"idempotency_key"`
		PreflightID string `json:"preflight_id,omitempty"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	return op.idempotentAgentResourceMutation(body.Key, body, func() (reply, error) {
		if r.Archive != nil {
			return reply{}, errAgentResourceArchived
		}
		if err := positiveAgentResourceDraftVersion(body.Expected); err != nil {
			return reply{}, err
		}
		d, err := op.expectedAgentResourceDraft(r, body.Expected, g)
		if err != nil {
			return reply{}, err
		}
		if d.State == "rejected" {
			return reply{}, errReleaseRejected
		}
		p, hash, err := op.computeAgentResourcePreflight(r, d, g)
		if err != nil {
			return reply{}, err
		}
		evidenceRequired := r.rudyEvidence || len(p.PlatformCases) != 0
		if (d.ReviewRequired || evidenceRequired) && d.Preflight == nil {
			return reply{}, errReleasePreflight
		}
		if evidenceRequired && body.PreflightID != d.Preflight.PreflightID {
			return reply{}, errReleaseDependencies
		}
		if d.Preflight != nil && !bytes.Equal(hash, d.dependencyHash) {
			return reply{}, errReleaseDependencies
		}
		if len(p.Blockers) > 0 {
			for _, problem := range p.Blockers {
				if problem.Code == platformCasesRequired || problem.Code == platformCasesFailed {
					return reply{}, platformCaseError(problem)
				}
			}
			return reply{}, errReleaseBlocked
		}
		if d.ReviewRequired || d.Review != nil {
			valid, err := op.agentResourceReviewValid(r, d)
			if err != nil {
				return reply{}, err
			}
			if !valid {
				return reply{}, errReleaseApproval
			}
		}
		if d.ReviewRequired && op.actor.Actor.ID != d.Author.ID && op.actor.Actor.ID != d.Review.Actor.ID {
			return reply{}, errForbidden
		}
		if p.RudyEvidence != nil {
			p.RudyEvidence.PreflightID = d.Preflight.PreflightID
			p.RudyEvidence.PlatformCases = p.PlatformCases
			op.event.RequestID = p.RudyEvidence.PreflightID
		}
		return op.commitAgentResourceVersion(r, d, p.RudyEvidence)
	})
}

func (op *operation) commitAgentResourceVersion(r storedAgentResource, d storedAgentResourceDraft, evidence *rudyResourceReleaseEvidence) (reply, error) {
	settings, err := json.Marshal(d.Settings)
	if err != nil {
		return reply{}, err
	}
	author, err := json.Marshal(d.Author)
	if err != nil {
		return reply{}, err
	}
	publisher, err := json.Marshal(op.actor.Actor)
	if err != nil {
		return reply{}, err
	}
	var review []byte
	if d.Review != nil {
		review, err = json.Marshal(d.Review)
		if err != nil {
			return reply{}, err
		}
	}
	revision := r.LatestRevision + 1
	var evidenceJSON []byte
	if evidence != nil {
		evidenceJSON, err = json.Marshal(evidence)
		if err != nil {
			return reply{}, err
		}
	}
	if _, err := op.exec(`INSERT INTO gateway_agent_resource_versions
		(resource_id,revision,previous_revision,draft_version,settings,text_sha256,text_size_bytes,
		author,published_by,published_at,change_reason_code,review,rudy_evidence)
		VALUES ($1,$2,NULLIF($3::bigint,0),$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`, r.ResourceID, revision,
		r.LatestRevision, d.DraftVersion, settings, d.TextSHA256, d.TextSizeBytes, author, publisher, op.now,
		d.ChangeReasonCode, nullableReleaseJSON(review), nullableReleaseJSON(evidenceJSON)); err != nil {
		return reply{}, err
	}
	if err := op.publishReviewDerivative(r, d, revision); err != nil {
		return reply{}, err
	}
	if d.Settings.Package != nil {
		if err := op.publishAgentResourceAttachments(r.ResourceID, revision); err != nil {
			return reply{}, err
		}
	}
	if _, err := op.exec(`UPDATE gateway_agent_resources SET latest_revision=$2 WHERE id=$1`, r.ResourceID, revision); err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`DELETE FROM gateway_agent_resource_drafts WHERE resource_id=$1`, r.ResourceID); err != nil {
		return reply{}, err
	}
	v, err := op.lookupAgentResourceVersion(r.ownerScope(), AgentResourceReference{r.ResourceID, revision}, true)
	op.event.ReasonCode, op.event.Revision, op.event.PreviousRevision = "published", revision, r.LatestRevision
	return respond(http.StatusOK, v.AgentResourceVersion), err
}

func archiveAgentResource(op *operation, projectID string) (reply, error) {
	r, err := op.requestedAgentResource(projectID, true)
	if err != nil {
		return reply{}, err
	}
	var body struct {
		ChangeReasonCode string `json:"change_reason_code"`
		Key              string `json:"idempotency_key"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	return op.idempotentAgentResourceMutation(body.Key, body, func() (reply, error) {
		if r.Archive != nil {
			return reply{}, errAgentResourceArchived
		}
		if !validID(body.ChangeReasonCode) {
			return reply{}, invalidAgentResourceField("/change_reason_code", "Invalid change_reason_code")
		}
		r.Status = "archived"
		r.Archive = &AgentResourceLifecycleRecord{Actor: op.actor.Actor, At: op.now, ChangeReasonCode: body.ChangeReasonCode}
		data, err := json.Marshal(r.Archive)
		if err != nil {
			return reply{}, err
		}
		if _, err := op.exec(`UPDATE gateway_agent_resources SET archive=$2 WHERE id=$1`, r.ResourceID, data); err != nil {
			return reply{}, err
		}
		op.event.ReasonCode, op.event.ChangeReasonCode, op.event.Revision = "archived", body.ChangeReasonCode, r.LatestRevision
		return respond(http.StatusOK, r.AgentResource), nil
	})
}

func (op *operation) idempotentAgentResourceMutation(key string, body any, write func() (reply, error)) (reply, error) {
	if !validID(key) {
		return reply{}, invalidAgentResourceField("/idempotency_key", "Invalid idempotency_key")
	}
	actor, r := op.actor.Actor, op.request
	args := []any{actor.Kind, actor.ID, r.Method, r.URL.Path, key}
	hash := jsonHash(body)
	var priorHash, payload []byte
	var status int
	err := op.row(`SELECT request_hash,response_status,response_body FROM gateway_agent_resource_operations
		WHERE actor_kind=$1 AND actor_id=$2 AND method=$3 AND path=$4 AND idempotency_key=$5`, args...).
		Scan(&priorHash, &status, &payload)
	if err == nil {
		if !bytes.Equal(priorHash, hash) {
			return reply{}, errConflict
		}
		op.event.Action = ""
		return respond(status, json.RawMessage(payload)), nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return reply{}, err
	}
	out, err := write()
	if err != nil {
		return reply{}, err
	}
	payload, err = json.Marshal(out.body)
	if err != nil {
		return reply{}, err
	}
	args = append(args, op.event.ResourceID, hash, out.status, payload)
	if _, err := op.exec(`INSERT INTO gateway_agent_resource_operations
		(actor_kind,actor_id,method,path,idempotency_key,resource_id,request_hash,response_status,response_body)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`, args...); err != nil {
		return reply{}, err
	}
	out.body = json.RawMessage(payload)
	return out, nil
}
