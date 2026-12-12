package gateway

import (
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"github.com/lib/pq"
	"github.com/whippet/corgi/internal/rudysandbox"
)

type rudyResourcePlan struct {
	Scope
	Version int64              `json:"version"`
	Request rudySandboxRequest `json:"settings"`
}

type rudyCaseEvidence struct {
	Status string              `json:"status"`
	Reason string              `json:"reason_code,omitempty"`
	RunID  string              `json:"run_id,omitempty"`
	Ticket *rudyEvidenceTicket `json:"external_ticket,omitempty"`
}

// Cleanup is recorded on the run. It does not change the confirmed ticket ID.
type rudyEvidenceTicket struct {
	WorkID   string `json:"work_id"`
	TicketID string `json:"ticket_id,omitempty"`
	Status   string `json:"status"`
}

type rudyRequiredCase struct {
	ID        string            `json:"case_id"`
	Title     string            `json:"title"`
	Candidate rudyCaseEvidence  `json:"candidate"`
	Baseline  *rudyCaseEvidence `json:"baseline,omitempty"`
}

type rudyResourceComparison struct {
	Plan             *rudyResourcePlan         `json:"plan"`
	DraftVersion     int64                     `json:"draft_version"`
	BaselineRevision int64                     `json:"baseline_revision"`
	DraftSHA256      string                    `json:"draft_sha256,omitempty"`
	BaselineSHA256   string                    `json:"baseline_sha256,omitempty"`
	Cases            []rudyRequiredCase        `json:"cases"`
	PlatformCases    []rudyPlatformCaseResults `json:"platform_cases,omitempty"`
}

// The release retains this summary even after the draft or test plan changes.
type rudyResourceReleaseEvidence struct {
	Scope
	ProviderModelRef
	PlanVersion   int64                     `json:"plan_version"`
	WorkerID      string                    `json:"worker_id"`
	TestSiteID    string                    `json:"test_site_id,omitempty"`
	PreflightID   string                    `json:"preflight_id,omitempty"`
	Cases         []rudyRequiredCase        `json:"cases"`
	PlatformCases []rudyPlatformCaseResults `json:"platform_cases,omitempty"`
}

func (g *Gateway) rudyResourceEvidenceRoutes() {
	g.agentResourceRoute("GET /v1/admin/workspaces/{workspace_id}/projects/{project_id}/agent-resources/{resource_id}/sandbox/evidence", agentResourceManagerGate, "", getRudyResourceEvidence)
	g.agentResourceRoute("PUT /v1/admin/workspaces/{workspace_id}/projects/{project_id}/agent-resources/{resource_id}/sandbox/evidence", agentResourceManagerGate, "rudy.resource.plan.save", putRudyResourcePlan)
	g.agentResourceRoute("POST /v1/admin/workspaces/{workspace_id}/projects/{project_id}/agent-resources/{resource_id}/sandbox/evidence/runs", agentResourceManagerGate, "sandbox.preflight", prepareRudyResourceEvidence)
}

func (op *operation) rudyResourcePlan(r storedAgentResource) (*rudyResourcePlan, error) {
	if !r.rudyEvidence {
		return nil, nil
	}
	plan, err := op.loadRudyResourcePlan(r.ResourceID)
	if err != nil || plan == nil {
		return plan, err
	}
	return plan, op.authorizeScope(workbenchAgentWrite, plan.WorkspaceID, plan.ProjectID)
}

func (op *operation) loadRudyResourcePlan(resourceID string) (*rudyResourcePlan, error) {
	var plan rudyResourcePlan
	var packed []byte
	err := op.row(`SELECT p.version,p.cases_ciphertext,r.workspace_id,r.project_id FROM gateway_rudy_resource_plans p
		JOIN gateway_agent_resources r ON r.id=p.resource_id WHERE p.resource_id=$1`, resourceID).
		Scan(&plan.Version, &packed, &plan.WorkspaceID, &plan.ProjectID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := op.gateway.openEvaluation("rudy-resource-plan", resourceID, packed, &plan.Request); err != nil {
		return nil, err
	}
	return &plan, nil
}

func getRudyResourceEvidence(op *operation, projectID string) (reply, error) {
	scope := Scope{WorkspaceID: op.request.PathValue("workspace_id"), ProjectID: projectID}
	r, err := op.requestedRudyResource(scope, false)
	if err != nil {
		return reply{}, err
	}
	result, err := op.rudyResourceComparison(r)
	return respond(http.StatusOK, result), err
}

func putRudyResourcePlan(op *operation, projectID string) (reply, error) {
	if !op.namedReleaseActor() {
		return reply{}, errForbidden
	}
	var body struct {
		Expected *int64             `json:"expected_plan_version"`
		Settings rudySandboxRequest `json:"settings"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if body.Expected == nil || *body.Expected < 0 {
		return reply{}, invalid("Expected a non-negative plan version")
	}
	if err := validateRudySandboxSettings(body.Settings); err != nil {
		return reply{}, err
	}
	if body.Settings.WorkerID == "" || !body.Settings.ProviderModelRef.valid() {
		return reply{}, invalid("A release evidence plan requires a Worker and model")
	}
	scope := Scope{WorkspaceID: op.request.PathValue("workspace_id"), ProjectID: projectID}
	if err := op.authorizeScope(workbenchAgentWrite, scope.WorkspaceID, scope.ProjectID); err != nil {
		return reply{}, err
	}
	if _, err := op.requestedSandboxTestSite(scope, body.Settings.TestSiteID); err != nil {
		return reply{}, err
	}
	r, err := op.requestedRudyResource(scope, true)
	if err != nil {
		return reply{}, err
	}
	g, err := op.agentResourceDraftAccess(projectID, true)
	if err != nil {
		return reply{}, err
	}
	d, err := op.expectedAgentResourceDraft(r, body.Settings.Version, g)
	if err != nil {
		return reply{}, err
	}
	if r.Archive != nil || d.Settings.Package != nil || d.State == "rejected" {
		return reply{}, errState
	}
	if d.Author.Kind != "human" {
		return reply{}, errAgentResourceNamedAuthor
	}
	prior, err := op.rudyResourcePlan(r)
	if err != nil {
		return reply{}, err
	}
	var current int64
	if prior != nil {
		current = prior.Version
	}
	if current != *body.Expected {
		return reply{}, errVersion
	}
	body.Settings.PreflightKey = "" // Selected runs carry their own idempotency keys.
	packed, err := op.gateway.sealEvaluation("rudy-resource-plan", r.ResourceID, body.Settings)
	if err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`INSERT INTO gateway_rudy_resource_plans (resource_id,version,cases_ciphertext)
		VALUES ($1,$2,$3) ON CONFLICT (resource_id) DO UPDATE
		SET version=excluded.version,cases_ciphertext=excluded.cases_ciphertext`, r.ResourceID, current+1, packed); err != nil {
		return reply{}, err
	}
	if !d.editedBy(op.actor.Actor.ID) {
		d.editorIDs = append(d.editorIDs, op.actor.Actor.ID)
	}
	if _, err := op.exec(`UPDATE gateway_agent_resource_drafts SET editor_ids=$2,updated_at=$3,
		preflight=NULL,dependency_hash=NULL,review=NULL,review_credential_id='',review_ldap_config_id='',
		review_ldap_groups=NULL,review_workbench_grant=false WHERE resource_id=$1`,
		r.ResourceID, pq.Array(d.editorIDs), op.now); err != nil {
		return reply{}, err
	}
	if !r.rudyEvidence {
		if _, err := op.exec(`UPDATE gateway_agent_resources SET rudy_evidence_required=true WHERE id=$1`, r.ResourceID); err != nil {
			return reply{}, err
		}
		r.rudyEvidence = true
	}
	op.event.WorkspaceID = scope.WorkspaceID
	result, err := op.rudyResourceComparison(r)
	return respond(http.StatusOK, result), err
}

func prepareRudyResourceEvidence(op *operation, projectID string) (reply, error) {
	if !op.namedReleaseActor() {
		return reply{}, errForbidden
	}
	var body struct {
		PlanVersion      int64                  `json:"expected_plan_version"`
		DraftVersion     int64                  `json:"expected_draft_version"`
		BaselineRevision int64                  `json:"baseline_revision,omitempty"`
		CaseIDs          []string               `json:"case_ids"`
		Key              string                 `json:"idempotency_key"`
		PlatformPolicy   *platformCasePolicyRef `json:"platform_policy,omitempty"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	selected, err := ids(body.CaseIDs)
	if err != nil || len(selected) != len(body.CaseIDs) || len(selected) < 1 || len(selected) > rudysandbox.MaxCases ||
		body.DraftVersion < 0 || body.DraftVersion == 0 && (body.PlatformPolicy == nil || body.BaselineRevision == 0) ||
		body.PlanVersion < 1 || body.BaselineRevision < 0 {
		return reply{}, invalid("Expected the plan, draft and selected cases")
	}
	if p := body.PlatformPolicy; p != nil && (!validID(p.ResourceID) || p.Revision < 1) {
		return reply{}, invalidAgentResourceField("/platform_policy", "Expected a platform resource ID and positive policy revision")
	}
	scope := Scope{WorkspaceID: op.request.PathValue("workspace_id"), ProjectID: projectID}
	r, err := op.requestedRudyResource(scope, false)
	if err != nil {
		return reply{}, err
	}
	plan, err := op.rudyResourcePlan(r)
	if err != nil {
		return reply{}, err
	}
	return op.idempotentAgentResourceMutation(body.Key, body, func() (reply, error) {
		if plan == nil || plan.Version != body.PlanVersion {
			return reply{}, errVersion
		}
		if r.Archive != nil {
			return reply{}, errAgentResourceArchived
		}
		if body.DraftVersion > 0 {
			open, err := op.openAgentResourceDraft(r, false)
			if errors.Is(err, sql.ErrNoRows) || err == nil && open.DraftVersion != body.DraftVersion {
				return reply{}, errAgentResourceDraftVersion
			}
			if err != nil {
				return reply{}, err
			}
		}
		draft, err := op.rudySandboxVersion(r, body.BaselineRevision)
		if errors.Is(err, sql.ErrNoRows) {
			return reply{}, errVersion
		}
		if err != nil {
			return reply{}, err
		}
		req := plan.Request
		available := req.Cases
		var harness *rudysandbox.PlatformHarness
		if body.PlatformPolicy != nil {
			policies, err := op.resourcePlatformCasePolicies(r, false)
			if err != nil {
				return reply{}, err
			}
			i := slices.IndexFunc(policies, func(p platformCasePolicy) bool { return p.Ref.ResourceID == body.PlatformPolicy.ResourceID })
			if i < 0 {
				return reply{}, errNotFound
			}
			policy := policies[i]
			if policy.Ref != *body.PlatformPolicy {
				return reply{}, errVersion
			}
			harness, err = op.platformCaseHarness(policy)
			if err != nil {
				return reply{}, err
			}
			if harness == nil {
				return reply{}, errReleaseDependencies
			}
			available = policy.Cases
			req.TestSiteID = ""
		}
		req.Version = draft.DraftVersion
		req.Cases = make([]rudysandbox.Case, 0, len(selected))
		digests := make(map[string]string, len(selected))
		for _, c := range available {
			if slices.Contains(selected, c.ID) {
				req.Cases = append(req.Cases, c)
				digests[c.ID] = rudyCaseDigest(c, req.Rounds)
			}
		}
		if len(req.Cases) != len(selected) {
			return reply{}, invalid("Selected cases must belong to the selected suite")
		}
		var site *sandboxTestSite
		if slices.ContainsFunc(req.Cases, func(c rudysandbox.Case) bool { return c.CreateTicket }) {
			site, err = op.requestedSandboxTestSite(scope, req.TestSiteID)
			if err != nil {
				return reply{}, err
			}
		}
		return op.prepareRudySandboxRun(scope, r, draft, req, rudySandboxDefinition{
			BaselineRevision: body.BaselineRevision, EvidencePlanVersion: plan.Version, CaseDigests: digests, PlatformPolicy: body.PlatformPolicy,
		}, harness, site, nil)
	})
}

func rudyCaseDigest(c rudysandbox.Case, rounds int64) string {
	// A ticket case sends its title to the test site.
	if !c.CreateTicket {
		c.Title = ""
	}
	return hex.EncodeToString(jsonHash(struct {
		Case   rudysandbox.Case
		Rounds int64
	}{c, rounds}))
}

func (op *operation) rudySandboxVersion(r storedAgentResource, baseline int64) (storedAgentResourceDraft, error) {
	if baseline == 0 {
		return op.openAgentResourceDraft(r, false)
	}
	if baseline != r.LatestRevision {
		return storedAgentResourceDraft{}, sql.ErrNoRows
	}
	v, err := op.lookupAgentResourceVersion(r.ownerScope(), AgentResourceReference{r.ResourceID, baseline}, true)
	if err != nil {
		return storedAgentResourceDraft{}, err
	}
	if v.Status != "published" || v.Settings == nil {
		return storedAgentResourceDraft{}, sql.ErrNoRows
	}
	return storedAgentResourceDraft{AgentResourceDraft: AgentResourceDraft{
		ResourceID: r.ResourceID, DraftVersion: v.DraftVersion, BaseRevision: v.Revision, Settings: *v.Settings, TextSHA256: v.TextSHA256,
	}}, nil
}

func (op *operation) rudyResourceComparison(r storedAgentResource) (rudyResourceComparison, error) {
	result := rudyResourceComparison{BaselineRevision: r.LatestRevision, Cases: []rudyRequiredCase{}}
	plan, err := op.rudyResourcePlan(r)
	if err != nil {
		return result, err
	}
	result.Plan = plan
	d, err := op.openAgentResourceDraft(r, false)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return result, err
	}
	if err == nil {
		result.DraftVersion, result.DraftSHA256 = d.DraftVersion, d.TextSHA256
	}
	var baseline storedAgentResourceDraft
	if r.LatestRevision > 0 {
		baseline, err = op.rudySandboxVersion(r, r.LatestRevision)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return result, err
		}
		result.BaselineSHA256 = baseline.TextSHA256
	}
	if plan != nil {
		result.Cases, err = op.rudyRequiredCases(r, d, baseline, *plan, true, nil)
		if err != nil {
			return result, err
		}
	}
	result.PlatformCases, err = op.rudyPlatformCases(r, d, baseline, plan, true)
	return result, err
}

type rudyCaseReceipt struct {
	ProviderModelRef
	CaseID, RunID, WorkerID, Status, RunReason         string
	CaseDigest, DraftDigest, BindingDigest, ToolMode   string
	TestSiteID, TestSiteBinding, TicketState, TicketID string
	BaselineRevision, PriceVersion                     int64
	Claimed, Loaded                                    bool
	Result                                             rudysandbox.Result
}

func (op *operation) rudyRequiredCases(r storedAgentResource, d, baseline storedAgentResourceDraft, plan rudyResourcePlan,
	compare bool, platformPolicy *platformCasePolicyRef) ([]rudyRequiredCase, error) {
	req := plan.Request
	target := rudySandboxRun{Scope: plan.Scope, WorkerID: req.WorkerID, ProviderID: req.ProviderID, ModelID: req.ModelID}
	binding, reason, err := op.rudySandboxBinding(target.Scope, req.ProviderModelRef)
	if err != nil {
		return nil, err
	}
	var worker Node
	if reason == "" {
		worker, _, reason, err = op.rudySandboxEnvironment(target)
		if err != nil {
			return nil, err
		}
		// These conditions affect a new run. They do not revoke a completed receipt.
		if slices.Contains([]string{"worker_offline", "worker_busy", "worker_draining"}, reason) {
			reason = ""
		}
	}
	site := op.gateway.sandboxTestSites[sandboxTestSiteKey{target.Scope, req.TestSiteID}]
	caseIDs := make([]string, 0, len(req.Cases))
	for _, c := range req.Cases {
		caseIDs = append(caseIDs, c.ID)
	}
	var revision int64
	if compare {
		revision = r.LatestRevision
	}
	var policyJSON []byte
	if platformPolicy != nil {
		policyJSON, err = json.Marshal(platformPolicy)
		if err != nil {
			return nil, err
		}
	}
	rows, err := op.rows(`SELECT DISTINCT ON (c->>'case_id', side.revision)
		c->>'case_id',side.revision,r.id,r.worker_id,r.provider_id,r.model_id,r.status,r.reason_code,
		c,r.definition->'case_digests'->>(c->>'case_id'),
		r.definition->>'draft_digest',COALESCE(r.definition->>'model_binding_digest',''),
		COALESCE((r.definition->'budget'->>'price_version')::bigint,0),r.definition->>'tool_mode',r.claimed_at IS NOT NULL,r.loaded,
		COALESCE(r.definition->'test_site'->>'id',''),r.test_site_binding,COALESCE(t.state,''),COALESCE(t.ticket_id,'')
		FROM gateway_rudy_sandbox_runs r
		CROSS JOIN LATERAL jsonb_array_elements(r.results) c
		CROSS JOIN LATERAL (SELECT COALESCE((r.definition->>'baseline_revision')::bigint,0) AS revision) side
		LEFT JOIN gateway_rudy_sandbox_tickets t ON t.run_id=r.id AND t.case_id=c->>'case_id'
		WHERE r.project_id=$1 AND r.resource_id=$2 AND r.workspace_id=$3 AND r.definition ? 'case_digests'
		AND c->>'case_id'=ANY($4::text[]) AND side.revision IN (0,$5)
		AND r.definition->'platform_policy' IS NOT DISTINCT FROM $6::jsonb
		ORDER BY c->>'case_id',side.revision,r.reserved_at DESC NULLS LAST,r.created_at DESC,r.id DESC`,
		plan.ProjectID, r.ResourceID, plan.WorkspaceID, pq.Array(caseIDs), revision, nullableReleaseJSON(policyJSON))
	if err != nil {
		return nil, err
	}
	receipts, err := collect(rows, func(row scanner) (rudyCaseReceipt, error) {
		var e rudyCaseReceipt
		var result []byte
		if err := row.Scan(&e.CaseID, &e.BaselineRevision, &e.RunID, &e.WorkerID, &e.ProviderID, &e.ModelID, &e.Status, &e.RunReason,
			&result, &e.CaseDigest, &e.DraftDigest, &e.BindingDigest, &e.PriceVersion, &e.ToolMode, &e.Claimed, &e.Loaded,
			&e.TestSiteID, &e.TestSiteBinding, &e.TicketState, &e.TicketID); err != nil {
			return e, err
		}
		return e, json.Unmarshal(result, &e.Result)
	})
	if err != nil {
		return nil, err
	}
	cases := make([]rudyRequiredCase, 0, len(req.Cases))
	for _, c := range req.Cases {
		targetReason := reason
		if c.CreateTicket && targetReason == "" {
			switch {
			case site.binding == "":
				targetReason = errSandboxTestSite.Code
			case !slices.Contains(worker.Capabilities, rudysandbox.TicketCapability):
				targetReason = "worker_test_site_unsupported"
			}
		}
		check := func(revision int64, version storedAgentResourceDraft) rudyCaseEvidence {
			i := slices.IndexFunc(receipts, func(e rudyCaseReceipt) bool { return e.CaseID == c.ID && e.BaselineRevision == revision })
			var receipt rudyCaseReceipt
			if i >= 0 {
				receipt = receipts[i]
			}
			return receipt.check(r, version, c, req, binding, site.binding, targetReason)
		}
		item := rudyRequiredCase{ID: c.ID, Title: c.Title, Candidate: check(0, d)}
		if revision > 0 {
			value := check(revision, baseline)
			item.Baseline = &value
		}
		cases = append(cases, item)
	}
	return cases, nil
}

func (e rudyCaseReceipt) check(r storedAgentResource, d storedAgentResourceDraft, c rudysandbox.Case,
	req rudySandboxRequest, binding rudySandboxBinding, siteBinding, targetReason string) rudyCaseEvidence {
	out := rudyCaseEvidence{Status: "not_verified", RunID: e.RunID}
	if e.TicketState != "" {
		out.Ticket = &rudyEvidenceTicket{WorkID: e.RunID + "/" + c.ID, TicketID: e.TicketID, Status: e.TicketState}
	}
	blocker := sandboxDraftBlocker(r, d, []rudysandbox.Case{c})
	switch {
	case d.DraftVersion == 0:
		out.Reason = "version_unavailable"
	case blocker != "":
		out.Reason = blocker
	case targetReason != "":
		out.Reason = targetReason
	case e.RunID == "":
		out.Reason = "evidence_missing"
	case e.WorkerID != req.WorkerID || e.ProviderModelRef != req.ProviderModelRef:
		out.Reason = "target_changed"
	case e.CaseDigest != rudyCaseDigest(c, req.Rounds):
		out.Reason = "case_changed"
	case e.DraftDigest != rudySandboxDraftDigest(r, d):
		out.Reason = "draft_changed"
	case c.CreateTicket && (e.TestSiteID != req.TestSiteID || e.TestSiteBinding != siteBinding || e.ToolMode != "test_site"):
		out.Reason = errSandboxTestSite.Code
	case e.BindingDigest != "" && (e.BindingDigest != binding.digest() || e.PriceVersion != binding.price.Version):
		out.Reason = "model_binding_changed"
	case e.Status == "queued" || e.Status == "running" || e.Status == "prepared":
		out.Status = "pending"
	case e.Status == "completed" && e.Claimed && e.Loaded && e.BindingDigest != "" &&
		e.Result.CreateTicket == c.CreateTicket && (e.ToolMode == "stub" || e.ToolMode == "test_site"):
		if c.CreateTicket && e.Result.CreateTicket {
			applySandboxTicketEvidence(&e.Result, sandboxTicketView{State: e.TicketState, TicketID: e.TicketID})
			if e.TicketState == "pending_confirmation" && e.Result.Outcome != "failed" {
				out.Status, out.Reason = "pending", "external_ticket_pending"
				break
			}
		}
		out.Status, out.Reason = e.Result.Outcome, e.Result.Reason
	default:
		out.Reason = e.RunReason
	}
	return out
}

func (op *operation) rudyReleaseEvidence(r storedAgentResource, d storedAgentResourceDraft, plan *rudyResourcePlan) (*rudyResourceReleaseEvidence, []AgentResourceProblem, error) {
	if plan == nil {
		if r.rudyEvidence {
			return nil, []AgentResourceProblem{{Code: "rudy_plan_required"}}, nil
		}
		return nil, nil, nil
	}
	cases, err := op.rudyRequiredCases(r, d, storedAgentResourceDraft{}, *plan, false, nil)
	if err != nil {
		return nil, nil, err
	}
	e := &rudyResourceReleaseEvidence{Scope: plan.Scope, ProviderModelRef: plan.Request.ProviderModelRef, PlanVersion: plan.Version,
		WorkerID: plan.Request.WorkerID, TestSiteID: plan.Request.TestSiteID, Cases: cases}
	var blockers []AgentResourceProblem
	for _, c := range cases {
		if c.Candidate.Status != "passed" {
			blockers = append(blockers, AgentResourceProblem{Code: "rudy_evidence_required",
				Field: "/rudy_evidence/cases/" + c.ID})
		}
	}
	return e, blockers, nil
}

func (op *operation) rudySandboxCasesCurrent(run rudySandboxRun) (bool, error) {
	if run.EvidencePlanVersion == 0 {
		return true, nil
	}
	plan, err := op.loadRudyResourcePlan(run.Draft.ID)
	if err != nil || plan == nil {
		return false, err
	}
	req := plan.Request
	if plan.Scope != run.Scope || req.WorkerID != run.WorkerID || req.ProviderModelRef != run.targetModel() {
		return false, nil
	}
	if run.PlatformPolicy != nil {
		policy, err := op.rudySandboxPlatformPolicy(run)
		if err != nil || policy == nil {
			return false, err
		}
		req.Cases = policy.Cases
	}
	matched := 0
	for _, c := range req.Cases {
		if digest, ok := run.CaseDigests[c.ID]; ok && digest == rudyCaseDigest(c, req.Rounds) {
			if c.CreateTicket && (run.TestSite == nil || run.TestSite.ID != req.TestSiteID) {
				return false, nil
			}
			matched++
		}
	}
	return matched > 0 && matched == len(run.Cases), nil
}

func (op *operation) rudyResourceExpandsTools(r storedAgentResource, settings AgentResourceSettings) (bool, error) {
	if !r.rudyEvidence || len(settings.RequiredTools) == 0 {
		return false, nil
	}
	if r.LatestRevision == 0 {
		return true, nil
	}
	v, err := op.lookupAgentResourceVersion(r.ownerScope(), AgentResourceReference{r.ResourceID, r.LatestRevision}, true)
	if err != nil {
		return false, err
	}
	return v.Settings == nil || !subset(settings.RequiredTools, v.Settings.RequiredTools), nil
}
