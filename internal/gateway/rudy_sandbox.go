package gateway

import (
	"bytes"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/whippet/corgi/internal/agentchat"
	"github.com/whippet/corgi/internal/agentresources"
	"github.com/whippet/corgi/internal/rudysandbox"
)

const (
	rudySandboxQuoteTTL = 5 * time.Minute
	rudySandboxRunTTL   = 3 * time.Minute
)

type rudySandboxRequest struct {
	ProviderModelRef
	WorkerID     string             `json:"worker_id"`
	Version      int64              `json:"draft_version"`
	Cap          *int64             `json:"cost_cap_micros,string"`
	Rounds       int64              `json:"model_requests_per_case"`
	InputKind    string             `json:"input_kind"`
	Cases        []rudysandbox.Case `json:"cases"`
	TestSiteID   string             `json:"test_site_id,omitempty"`
	PreflightKey string             `json:"idempotency_key,omitempty"`
}

type rudySandboxDefinition struct {
	Draft               rudysandbox.Draft      `json:"draft"`
	DraftDigest         string                 `json:"draft_digest"`
	AutoWorker          bool                   `json:"auto_worker,omitempty"`
	AutoModel           bool                   `json:"auto_model,omitempty"`
	Model               rudySandboxModel       `json:"model"`
	BindingDigest       string                 `json:"model_binding_digest,omitempty"`
	ToolMode            string                 `json:"tool_mode"`
	Budget              rudySandboxBudget      `json:"budget"`
	TestSite            *sandboxTestSiteView   `json:"test_site,omitempty"`
	BaselineRevision    int64                  `json:"baseline_revision,omitempty"`
	EvidencePlanVersion int64                  `json:"evidence_plan_version,omitempty"`
	PlatformPolicy      *platformCasePolicyRef `json:"platform_policy,omitempty"`
	CaseDigests         map[string]string      `json:"-"`
}

type storedRudySandboxDefinition struct {
	rudySandboxDefinition
	CaseDigests map[string]string `json:"case_digests,omitempty"`
}

type rudySandboxRun struct {
	Scope
	rudySandboxDefinition
	ID              string               `json:"run_id"`
	WorkerID        string               `json:"target_worker_id"`
	ProviderID      string               `json:"target_provider_id"`
	ModelID         string               `json:"target_model_id"`
	RequestedBy     string               `json:"requested_by"`
	Status          string               `json:"status"`
	Reason          string               `json:"reason_code,omitempty"`
	CreatedAt       time.Time            `json:"created_at"`
	Deadline        time.Time            `json:"deadline"`
	ClaimedAt       *time.Time           `json:"claimed_at,omitempty"`
	FinishedAt      *time.Time           `json:"finished_at,omitempty"`
	ActualWorkerID  string               `json:"actual_worker_id,omitempty"`
	MountedDraft    *rudysandbox.Draft   `json:"mounted_draft,omitempty"`
	Evidence        string               `json:"evidence"`
	EvidenceCurrent bool                 `json:"evidence_current"`
	Cases           []rudysandbox.Result `json:"cases"`
	Cleanup         rudySandboxCleanup   `json:"cleanup"`
	Usage           rudySandboxUsage     `json:"usage"`
	Tickets         []sandboxTicketView  `json:"external_tickets,omitempty"`

	claimID, credentialID, testSiteBinding string
	packed                                 []byte
}

func (r rudySandboxRun) targetModel() ProviderModelRef {
	return ProviderModelRef{ProviderID: r.ProviderID, ModelID: r.ModelID}
}

type rudySandboxCleanup struct {
	Gateway  string `json:"gateway"`
	Worker   string `json:"worker"`
	External string `json:"external"`
}

type rudySandboxUsage struct {
	Requests     int64  `json:"model_requests"`
	InputTokens  *int64 `json:"input_tokens"`
	OutputTokens *int64 `json:"output_tokens"`
	UnknownCalls int64  `json:"unknown_calls"`
	Known        int64  `json:"known_cost_micros,string"`
	Held         int64  `json:"held_cost_micros,string"`
}

func (g *Gateway) rudySandboxRoutes() {
	g.agentResourceRoute("GET /v1/admin/workspaces/{workspace_id}/projects/{project_id}/agent-resources/{resource_id}/sandbox/options", agentResourceManagerGate, "", rudySandboxOptions)
	g.agentResourceRoute("GET /v1/admin/workspaces/{workspace_id}/projects/{project_id}/agent-resources/{resource_id}/sandbox/runs", gateSession, "", listRudySandboxRuns)
	g.agentResourceRoute("POST /v1/admin/workspaces/{workspace_id}/projects/{project_id}/agent-resources/{resource_id}/sandbox/runs", agentResourceManagerGate, "sandbox.preflight", prepareRudySandbox)
	g.agentResourceRoute("GET /v1/admin/workspaces/{workspace_id}/projects/{project_id}/agent-resources/{resource_id}/sandbox/runs/{run_id}", gateSession, "", getRudySandboxRun)
	g.agentResourceRoute("POST /v1/admin/workspaces/{workspace_id}/projects/{project_id}/agent-resources/{resource_id}/sandbox/runs/{run_id}/start", agentResourceManagerGate, "sandbox.start", startRudySandbox)
	g.route("POST /v1/nodes/{node_id}/rudy-sandbox/claim", gateNode, "sandbox.claim", claimRudySandbox)
	g.mux.HandleFunc("POST /v1/nodes/{node_id}/rudy-sandbox/runs/{run_id}/model", routeHandler(g.handleRudySandboxModel))
	g.route("POST /v1/nodes/{node_id}/rudy-sandbox/runs/{run_id}/finish", gateNode, "sandbox.finish", finishRudySandbox)
	g.rudySandboxTicketRoutes()
}

const rudySandboxRunFields = `id,project_id,workspace_id,worker_id,provider_id,model_id,requested_by,status,reason_code,definition,
	results,created_at,deadline,claimed_at,finished_at,worker_released_at,loaded,known_micros,exposure_micros,test_site_binding`

func scanRudySandboxRun(row scanner, private bool) (rudySandboxRun, error) {
	var r rudySandboxRun
	var definition, results []byte
	var released *time.Time
	var loaded bool
	var exposure int64
	fields := []any{&r.ID, &r.ProjectID, &r.WorkspaceID, &r.WorkerID, &r.ProviderID, &r.ModelID, &r.RequestedBy, &r.Status, &r.Reason,
		&definition, &results, &r.CreatedAt, &r.Deadline, &r.ClaimedAt, &r.FinishedAt, &released, &loaded, &r.Usage.Known, &exposure, &r.testSiteBinding}
	if private {
		fields = append(fields, &r.claimID, &r.credentialID, &r.packed)
	}
	if err := row.Scan(fields...); err != nil {
		return r, missing(err)
	}
	var stored storedRudySandboxDefinition
	if err := json.Unmarshal(definition, &stored); err != nil {
		return r, err
	}
	r.rudySandboxDefinition = stored.rudySandboxDefinition
	r.CaseDigests = stored.CaseDigests
	if err := json.Unmarshal(results, &r.Cases); err != nil {
		return r, err
	}
	for _, at := range []*time.Time{&r.CreatedAt, &r.Deadline, r.ClaimedAt, r.FinishedAt} {
		asUTC(at)
	}
	r.Usage.Held = exposure - r.Usage.Known
	r.Cleanup = rudySandboxCleanup{Gateway: "pending", Worker: "not_allocated", External: "not_applicable"}
	if r.FinishedAt != nil {
		r.Cleanup.Gateway = "released"
	}
	if r.ClaimedAt != nil {
		r.ActualWorkerID, r.Cleanup.Worker = r.WorkerID, "pending"
		if r.FinishedAt != nil {
			r.Cleanup.Worker = "unconfirmed"
		}
	}
	if released != nil {
		r.Cleanup.Worker = "released"
	}
	if loaded {
		r.MountedDraft = &r.Draft
	}
	r.updateSandboxEvidence()
	return r, nil
}

func (r *rudySandboxRun) updateSandboxEvidence() {
	r.Evidence = "not_verified"
	if r.Status == "completed" && r.MountedDraft != nil {
		r.Evidence = "passed"
		for _, result := range r.Cases {
			if result.Outcome == "failed" {
				r.Evidence = "failed"
				break
			}
			if result.Outcome != "passed" {
				r.Evidence = "not_verified"
			}
		}
	}
}

func (op *operation) rudySandboxByID(id string) (rudySandboxRun, error) {
	return scanRudySandboxRun(op.row(`SELECT `+rudySandboxRunFields+`,COALESCE(claim_id,''),COALESCE(claim_credential_id,''),
		execution_ciphertext FROM gateway_rudy_sandbox_runs WHERE id=$1`, id), true)
}

func (op *operation) requestedRudyResource(scope Scope, lock bool) (storedAgentResource, error) {
	id := op.request.PathValue("resource_id")
	if !validID(id) {
		return storedAgentResource{}, invalid("Invalid resource_id")
	}
	query := `SELECT ` + agentResourceFields + agentResourceData + ` WHERE r.id=$1 AND r.workspace_id=$2 AND r.project_id=$3`
	if lock {
		query += ` FOR UPDATE OF r`
	}
	resource, err := scanAgentResource(op.row(query, id, scope.WorkspaceID, scope.ProjectID))
	if err == nil && op.event.Action != "" {
		op.event.ResourceID = resource.ResourceID
	}
	return resource, err
}

func (op *operation) rudySandboxResourceRun(r storedAgentResource) (rudySandboxRun, error) {
	id := op.request.PathValue("run_id")
	if !validID(id) {
		return rudySandboxRun{}, invalid("Invalid run_id")
	}
	run, err := op.rudySandboxByID(id)
	if err != nil {
		return run, err
	}
	if run.WorkspaceID != op.request.PathValue("workspace_id") || run.ProjectID != r.ProjectID || run.Draft.ID != r.ResourceID {
		return run, errNotFound
	}
	return run, nil
}

func (op *operation) rudySandboxAudit(run rudySandboxRun) {
	op.event.ProjectID, op.event.WorkspaceID = run.ProjectID, run.WorkspaceID
	op.event.ResourceID, op.event.DraftVersion = run.Draft.ID, run.Draft.Version
	op.event.RequestID, op.event.NodeID, op.event.ReasonCode = run.ID, run.WorkerID, run.Reason
	op.event.Revision = run.BaselineRevision
}

func validateRudySandboxRequest(req rudySandboxRequest) error {
	if req.PreflightKey != "" && !validID(req.PreflightKey) {
		return invalid("Invalid idempotency_key")
	}
	if req.TestSiteID != "" && req.PreflightKey == "" {
		return invalid("A test site preflight requires an idempotency key")
	}
	return validateRudySandboxSettings(req)
}

func validateRudySandboxSettings(req rudySandboxRequest) error {
	if req.WorkerID != "" && !validID(req.WorkerID) || req.ProviderModelRef != (ProviderModelRef{}) && !req.ProviderModelRef.valid() || req.Version <= 0 ||
		req.Cap == nil || *req.Cap < 0 || req.InputKind != "synthetic" || req.Rounds < 1 || req.Rounds > rudysandbox.MaxRounds ||
		len(req.Cases) == 0 || len(req.Cases) > rudysandbox.MaxCases {
		return invalid("Expected draft version, synthetic cases, request allowance, cost cap and valid target identifiers when specified")
	}
	if req.TestSiteID != "" && (!validID(req.TestSiteID) || req.Rounds < 2) {
		return invalid("A test site requires a site ID and at least two model requests per case")
	}
	caseIDs := make(map[string]bool, len(req.Cases))
	var hasTicket bool
	for _, c := range req.Cases {
		if !validRudySandboxCaseInput(c.ID, c.Title, c.Input, c.Assertions) || caseIDs[c.ID] || len(c.Fixtures) > 16 {
			return invalid("Invalid or duplicate sandbox case")
		}
		caseIDs[c.ID] = true
		ids, names := map[string]bool{}, map[string]bool{}
		for _, f := range c.Fixtures {
			if !validID(f.ID) || ids[f.ID] || names[f.Name] || !agentchat.FunctionName.MatchString(f.Name) ||
				len(f.Description) > 1024 || len(f.Parameters) > 4<<10 || !agentchat.JSONObject(f.Parameters) ||
				len(f.Response) > 4<<10 || !json.Valid(f.Response) || c.CreateTicket && rudysandbox.ConflictsWithTicketTool(f.ToolDefinition) {
				return invalid("Invalid or duplicate sandbox fixture")
			}
			ids[f.ID], names[f.Name] = true, true
		}
		var checksTicket bool
		for _, a := range c.Assertions {
			if !validLabel(a.Expected, 2048) || !slices.Contains([]string{"output_contains", "output_equals", "fixture_called", "external_result"}, a.Kind) ||
				a.Kind == "fixture_called" && !ids[a.Expected] {
				return invalid("Invalid sandbox assertion")
			}
			checksTicket = checksTicket || a.Kind == "external_result" && a.Expected == rudysandbox.TicketToolID
		}
		if c.CreateTicket && !checksTicket {
			return invalid("A test ticket case requires the tickets.create external_result assertion")
		}
		hasTicket = hasTicket || c.CreateTicket
	}
	if hasTicket != (req.TestSiteID != "") {
		return invalid("Select an approved test site and explicitly allow ticket creation in at least one case")
	}
	return nil
}

func validRudySandboxCaseInput(id, title string, input json.RawMessage, assertions []rudysandbox.Assertion) bool {
	return validID(id) && validLabel(title, 256) && len(input) <= 16<<10 && agentchat.JSONObject(input) &&
		len(assertions) >= 1 && len(assertions) <= 16
}

func rudySandboxDraftDigest(resource storedAgentResource, d storedAgentResourceDraft) string {
	return hex.EncodeToString(jsonHash(struct {
		Kind, Format, Text string
		Base               int64
		Tools              []string
		Package            *agentresources.Package
	}{resource.Kind, d.Settings.ContentFormat, d.TextSHA256, d.BaseRevision, d.Settings.RequiredTools, d.Settings.Package}))
}

func prepareRudySandbox(op *operation, projectID string) (reply, error) {
	if !op.namedReleaseActor() {
		return reply{}, errForbidden
	}
	var req rudySandboxRequest
	if err := decode(op.request, &req, false); err != nil {
		return reply{}, err
	}
	if err := validateRudySandboxRequest(req); err != nil {
		return reply{}, err
	}
	scope := Scope{WorkspaceID: op.request.PathValue("workspace_id"), ProjectID: projectID}
	if err := op.authorizeScope(workbenchAgentWrite, scope.WorkspaceID, scope.ProjectID); err != nil {
		return reply{}, err
	}
	resource, err := op.requestedRudyResource(scope, false)
	if err != nil {
		return reply{}, err
	}
	var digest []byte
	if req.PreflightKey != "" {
		digest = jsonHash(req)
		var priorID string
		var priorDigest []byte
		err := op.row(`SELECT id,preflight_digest FROM gateway_rudy_sandbox_runs
			WHERE workspace_id=$1 AND project_id=$2 AND resource_id=$3 AND requested_by=$4 AND preflight_key=$5`,
			scope.WorkspaceID, scope.ProjectID, resource.ResourceID, op.actor.Actor.ID, req.PreflightKey).Scan(&priorID, &priorDigest)
		if err == nil {
			if !bytes.Equal(priorDigest, digest) {
				return reply{}, errConflict
			}
			op.event.Action = ""
			return op.rudySandboxReply(http.StatusCreated, priorID)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return reply{}, err
		}
	}
	site, err := op.requestedSandboxTestSite(scope, req.TestSiteID)
	if err != nil {
		return reply{}, err
	}
	draft, err := op.openAgentResourceDraft(resource, false)
	if errors.Is(err, sql.ErrNoRows) {
		return reply{}, errAgentResourceDraftVersion
	}
	if err != nil {
		return reply{}, err
	}
	if draft.DraftVersion != req.Version {
		return reply{}, errAgentResourceDraftVersion
	}
	return op.prepareRudySandboxRun(scope, resource, draft, req, rudySandboxDefinition{}, nil, site, digest)
}

func (op *operation) prepareRudySandboxRun(scope Scope, resource storedAgentResource, draft storedAgentResourceDraft,
	req rudySandboxRequest, definition rudySandboxDefinition, harness *rudysandbox.PlatformHarness, site *sandboxTestSite, preflightDigest []byte) (reply, error) {
	id, err := randomID("sandbox-")
	if err != nil {
		return reply{}, err
	}
	run := rudySandboxRun{
		Scope: scope, ID: id, WorkerID: req.WorkerID, ProviderID: req.ProviderID, ModelID: req.ModelID, RequestedBy: op.actor.Actor.ID,
		Status: "prepared", CreatedAt: op.now, Deadline: op.now.Add(rudySandboxQuoteTTL),
		rudySandboxDefinition: definition,
		Cases:                 make([]rudysandbox.Result, 0, len(req.Cases)),
	}
	run.Draft = rudysandbox.Draft{ID: resource.ResourceID, Kind: resource.Kind, Version: draft.DraftVersion, SHA256: draft.TextSHA256}
	run.DraftDigest, run.ToolMode, run.Budget.UserCap = rudySandboxDraftDigest(resource, draft), "stub", *req.Cap
	run.AutoWorker, run.AutoModel = req.WorkerID == "", req.ModelID == ""
	if site != nil {
		run.ToolMode, run.TestSite, run.testSiteBinding = "test_site", &site.sandboxTestSiteView, site.binding
	}
	assignment := rudysandbox.Assignment{RunID: id, Draft: run.Draft, Text: draft.Settings.TextBody, Rounds: req.Rounds,
		Cases: req.Cases, PlatformHarness: harness}
	for _, c := range req.Cases {
		run.Cases = append(run.Cases, c.Pending())
	}
	blocker := sandboxDraftBlocker(resource, draft, req.Cases)
	if blocker == "" {
		blocker, err = op.routeRudySandbox(&run, assignment)
		if err != nil {
			return reply{}, err
		}
	}
	var packed []byte
	if blocker == "" {
		assignment.WorkerID = run.WorkerID
		packed, err = op.gateway.sealEvaluation("sandbox-assignment", id, assignment)
	} else {
		run.Status, run.Reason, run.FinishedAt = "not_verified", blocker, &op.now
	}
	if err != nil {
		return reply{}, err
	}
	data, err := json.Marshal(storedRudySandboxDefinition{run.rudySandboxDefinition, run.CaseDigests})
	if err != nil {
		return reply{}, err
	}
	results, err := json.Marshal(run.Cases)
	if err != nil {
		return reply{}, err
	}
	_, err = op.exec(`INSERT INTO gateway_rudy_sandbox_runs
		(id,project_id,workspace_id,resource_id,worker_id,provider_id,model_id,model_version,requested_by,status,reason_code,
		 definition,execution_ciphertext,results,created_at,deadline,finished_at,currency,test_site_binding,preflight_key,preflight_digest)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,NULLIF($18,''),$19,NULLIF($20,''),$21)`,
		id, scope.ProjectID, scope.WorkspaceID, resource.ResourceID, run.WorkerID, run.ProviderID, run.ModelID, run.Model.Version, run.RequestedBy,
		run.Status, run.Reason, data, packed, results, op.now, run.Deadline, run.FinishedAt, run.Budget.Currency,
		run.testSiteBinding, req.PreflightKey, preflightDigest)
	if err != nil {
		return reply{}, err
	}
	op.rudySandboxAudit(run)
	op.event.Outcome = run.Status
	return op.rudySandboxReply(http.StatusCreated, id)
}

func sandboxDraftBlocker(r storedAgentResource, d storedAgentResourceDraft, cases []rudysandbox.Case) string {
	if r.Archive != nil || d.State == "rejected" || d.BaseRevision != r.LatestRevision {
		return "draft_unavailable"
	}
	if d.Settings.Package != nil {
		return "draft_package_unsupported"
	}
	for _, c := range cases {
		for _, id := range d.Settings.RequiredTools {
			if c.CreateTicket && id == rudysandbox.TicketToolID {
				continue
			}
			if !slices.ContainsFunc(c.Fixtures, func(f rudysandbox.Fixture) bool { return f.ID == id }) {
				return "required_fixture_missing"
			}
		}
	}
	return ""
}

func (op *operation) rudySandboxReply(status int, id string) (reply, error) {
	run, err := op.rudySandboxByID(id)
	if err == nil {
		err = op.readRudySandboxDetail(&run)
	}
	return respond(status, run), err
}

func listRudySandboxRuns(op *operation, projectID string) (reply, error) {
	scope := Scope{WorkspaceID: op.request.PathValue("workspace_id"), ProjectID: projectID}
	resource, err := op.requestedRudyResource(scope, false)
	if err != nil {
		return reply{}, err
	}
	rows, err := op.rows(`SELECT id,workspace_id,project_id,worker_id,status,definition->'draft',
		COALESCE((definition->>'baseline_revision')::bigint,0),created_at FROM gateway_rudy_sandbox_runs
		WHERE workspace_id=$1 AND project_id=$2 AND resource_id=$3 ORDER BY created_at DESC,id DESC LIMIT 30`,
		scope.WorkspaceID, scope.ProjectID, resource.ResourceID)
	if err != nil {
		return reply{}, err
	}
	type summary struct {
		ID               string            `json:"run_id"`
		WorkspaceID      string            `json:"workspace_id"`
		ProjectID        string            `json:"project_id"`
		WorkerID         string            `json:"target_worker_id"`
		Status           string            `json:"status"`
		Draft            rudysandbox.Draft `json:"draft"`
		BaselineRevision int64             `json:"baseline_revision,omitempty"`
		CreatedAt        time.Time         `json:"created_at"`
	}
	runs, err := collect(rows, func(row scanner) (summary, error) {
		var record summary
		var draft []byte
		if err := row.Scan(&record.ID, &record.WorkspaceID, &record.ProjectID, &record.WorkerID, &record.Status, &draft, &record.BaselineRevision, &record.CreatedAt); err != nil {
			return record, err
		}
		asUTC(&record.CreatedAt)
		err := json.Unmarshal(draft, &record.Draft)
		return record, err
	})
	return respond(http.StatusOK, map[string]any{"runs": runs}), err
}

func getRudySandboxRun(op *operation, projectID string) (reply, error) {
	scope := Scope{WorkspaceID: op.request.PathValue("workspace_id"), ProjectID: projectID}
	resource, err := op.requestedRudyResource(scope, false)
	if err != nil {
		return reply{}, err
	}
	run, err := op.rudySandboxResourceRun(resource)
	if err != nil {
		return reply{}, err
	}
	if run.Status == "completed" && run.MountedDraft != nil && resource.Archive == nil {
		draft, err := op.rudySandboxVersion(resource, run.BaselineRevision)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return reply{}, err
		}
		if err == nil && draft.State != "rejected" && rudySandboxDraftDigest(resource, draft) == run.DraftDigest {
			run.EvidenceCurrent, err = op.currentRudySandboxBinding(run)
			if err != nil {
				return reply{}, err
			}
			if run.EvidenceCurrent {
				run.EvidenceCurrent, err = op.rudySandboxCasesCurrent(run)
				if err != nil {
					return reply{}, err
				}
			}
			if run.TestSite != nil {
				_, err := op.gateway.sandboxRunTestSite(run)
				run.EvidenceCurrent = run.EvidenceCurrent && err == nil
			}
		}
	}
	err = op.readRudySandboxDetail(&run)
	return respond(http.StatusOK, run), err
}

func (op *operation) readRudySandboxDetail(run *rudySandboxRun) error {
	if err := op.readRudySandboxUsage(run); err != nil {
		return err
	}
	return op.readRudySandboxTickets(run)
}
