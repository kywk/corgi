package gateway

import (
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/whippet/corgi/internal/agentchat"
)

const (
	evaluationRetention = 30 * 24 * time.Hour
	evaluationQuoteTTL  = 10 * time.Minute
	evaluationQueueTTL  = 15 * time.Minute
	evaluationRunTTL    = 10 * time.Minute
	evaluationMaxCases  = 20
	evaluationMaxRounds = 8
)

var (
	errEvaluationQuote = &apiError{409, "evaluation_quote_stale", "Refresh the evaluation estimate before submitting"}
	errEvaluationBusy  = &apiError{409, "evaluation_scope_busy", "This evaluation Workspace already has an active run"}
)

type evaluationTool struct {
	agentchat.ToolDefinition
	Response json.RawMessage `json:"response"`
}

type evaluationCase struct {
	ID        string           `json:"case_id"`
	Title     string           `json:"title"`
	InputKind string           `json:"input_kind"`
	Input     json.RawMessage  `json:"input"`
	Match     string           `json:"match"`
	Expected  string           `json:"expected"`
	Tools     []evaluationTool `json:"tool_fixtures,omitempty"`
}

type evaluationSuite struct {
	ID       string           `json:"suite_id,omitempty"`
	Revision int64            `json:"suite_revision"`
	SavedBy  string           `json:"saved_by,omitempty"`
	SavedAt  *time.Time       `json:"saved_at,omitempty"`
	Cases    []evaluationCase `json:"cases"`
}

func (g *Gateway) evaluationRoutes() {
	const path = "/v1/admin/workspaces/{workspace_id}/projects/{project_id}/publication/agents/{agent_id}/evaluation"
	g.isolatedEvaluationRoute("GET /v1/admin/company-agents/{agent_id}/evaluation", workbenchPlatformPolicyWrite, "", evaluationOptions)
	g.isolatedEvaluationRoute("GET "+path+"/suite", workbenchEvaluate, "evaluation.suite.read", readEvaluationSuite)
	g.isolatedEvaluationRoute("PUT "+path+"/suite", workbenchEvaluate, "evaluation.suite.save", saveEvaluationSuite)
	g.isolatedEvaluationRoute("POST "+path+"/quotes", workbenchEvaluate, "", quoteEvaluation)
	g.isolatedEvaluationRoute("GET "+path+"/runs", workbenchEvaluate, "", listEvaluations)
	g.isolatedEvaluationRoute("POST "+path+"/runs", workbenchEvaluate, "evaluation.run.submit", submitEvaluation)
	g.isolatedEvaluationRoute("GET "+path+"/runs/{run_id}", workbenchEvaluate, "evaluation.run.read", getEvaluation)
}

func (g *Gateway) isolatedEvaluationRoute(pattern string, gate Gate, action string, handle endpoint) {
	g.mux.HandleFunc(pattern, routeHandler(func(r *http.Request) (reply, error) {
		return g.executeOperation(r, gate, action, handle, true)
	}))
}

func (op *operation) evaluationScope() (Scope, error) {
	p, err := op.pathProject(workbenchEvaluate)
	if err != nil {
		return Scope{}, err
	}
	scope := Scope{WorkspaceID: p.WorkspaceID, ProjectID: p.ID}
	if !slices.Contains(op.gateway.evaluationScopes, scope) {
		return Scope{}, errNotFound
	}
	return scope, nil
}

func (op *operation) evaluationTarget(write bool) (ReleaseTarget, error) {
	scope, err := op.evaluationScope()
	if err != nil {
		return ReleaseTarget{}, err
	}
	id, err := op.companyAgentPathID()
	if err != nil {
		return ReleaseTarget{}, err
	}
	target := ReleaseTarget{Scope: scope, AgentID: id}
	_, err = op.workspaceAgent(scope.ProjectID, scope.WorkspaceID, id)
	if !write && errors.Is(err, errNotFound) {
		// The recorded suite remains readable after an assignment is revoked.
		var existing bool
		err = op.row(`SELECT EXISTS (SELECT 1 FROM gateway_evaluation_suites
			WHERE workspace_id=$1 AND project_id=$2 AND agent_id=$3)`, scope.WorkspaceID, scope.ProjectID, id).Scan(&existing)
		if err == nil && !existing {
			err = errNotFound
		}
	}
	return target, err
}

func evaluationOptions(op *operation) (reply, error) {
	if _, err := op.managedCompanyAgent(); err != nil {
		return reply{}, err
	}
	type option struct {
		Scope
		ProjectName   string `json:"project_name"`
		WorkspaceName string `json:"workspace_name"`
		CanRun        bool   `json:"can_run"`
	}
	out := struct {
		Enabled bool     `json:"enabled"`
		Scopes  []option `json:"scopes"`
	}{Enabled: len(op.gateway.evaluationScopes) > 0, Scopes: []option{}}
	for _, scope := range op.gateway.evaluationScopes {
		if op.authorize(workbenchEvaluate, scope) != nil {
			continue
		}
		item := option{Scope: scope}
		var enabled bool
		err := op.row(`SELECT p.name,w.name,p.status='active' AND w.status='active' FROM gateway_projects p JOIN gateway_workspaces w ON w.id=p.workspace_id
			WHERE p.workspace_id=$1 AND p.id=$2`, scope.WorkspaceID, scope.ProjectID).
			Scan(&item.ProjectName, &item.WorkspaceName, &enabled)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return reply{}, err
		}
		item.CanRun = enabled
		out.Scopes = append(out.Scopes, item)
	}
	return respond(http.StatusOK, out), nil
}

// Separate AEAD namespaces keep quotes and case or result content from being
// interchangeable with each other or with model credentials.
func (g *Gateway) sealEvaluation(kind, id string, value any) ([]byte, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	return g.sealCredential("evaluation/"+kind, id, string(raw))
}

func (g *Gateway) openEvaluation(kind, id string, encrypted []byte, value any) error {
	raw, err := g.openCredential("evaluation/"+kind, id, encrypted)
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(raw), value)
}

func (op *operation) currentEvaluationSuite(target ReleaseTarget) (evaluationSuite, error) {
	suite := evaluationSuite{Cases: []evaluationCase{}}
	var encrypted []byte
	err := op.row(`SELECT suite_id,revision,saved_by,saved_at,cases_ciphertext FROM gateway_evaluation_suites
		WHERE project_id=$1 AND workspace_id=$2 AND agent_id=$3 ORDER BY revision DESC LIMIT 1`,
		target.ProjectID, target.WorkspaceID, target.AgentID).
		Scan(&suite.ID, &suite.Revision, &suite.SavedBy, &suite.SavedAt, &encrypted)
	if errors.Is(err, sql.ErrNoRows) {
		return suite, nil
	}
	if err != nil {
		return suite, err
	}
	asUTC(suite.SavedAt)
	err = op.gateway.openEvaluation("suite", evaluationSuiteKey(suite.ID, suite.Revision), encrypted, &suite.Cases)
	return suite, err
}

func readEvaluationSuite(op *operation) (reply, error) {
	target, err := op.evaluationTarget(false)
	if err != nil {
		return reply{}, err
	}
	suite, err := op.currentEvaluationSuite(target)
	op.event.RequestID, op.event.Revision = suite.ID, suite.Revision
	return respond(http.StatusOK, suite), err
}

func validateEvaluationCases(cases []evaluationCase) error {
	if cases == nil || len(cases) > evaluationMaxCases {
		return invalid("Save an array of up to 20 evaluation cases")
	}
	ids := make(map[string]bool, len(cases))
	for _, test := range cases {
		if !validID(test.ID) || ids[test.ID] || !validLabel(test.Title, 256) || !validLabel(test.Expected, 2048) ||
			(test.Match != "contains" && test.Match != "equals") ||
			(test.InputKind != "synthetic" && test.InputKind != "approved_deidentified") ||
			len(test.Input) > 16<<10 || !agentchat.JSONObject(test.Input) || len(test.Tools) > 16 {
			return invalid("Invalid evaluation case or duplicate case_id")
		}
		ids[test.ID] = true
		toolIDs, names := map[string]bool{}, map[string]bool{}
		for _, tool := range test.Tools {
			if !validID(tool.ID) || toolIDs[tool.ID] || names[tool.Name] || !agentchat.FunctionName.MatchString(tool.Name) ||
				len(tool.Description) > 1024 || len(tool.Parameters) > 4<<10 || !agentchat.JSONObject(tool.Parameters) ||
				len(tool.Response) > 4<<10 || !json.Valid(tool.Response) {
				return invalid("Invalid or duplicate isolated tool fixture")
			}
			toolIDs[tool.ID], names[tool.Name] = true, true
		}
	}
	return nil
}

func saveEvaluationSuite(op *operation) (reply, error) {
	target, err := op.evaluationTarget(true)
	if err != nil {
		return reply{}, err
	}
	var body struct {
		ExpectedRevision *int64           `json:"expected_suite_revision"`
		Cases            []evaluationCase `json:"cases"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if err := validateEvaluationCases(body.Cases); err != nil {
		return reply{}, err
	}
	suite, err := op.currentEvaluationSuite(target)
	if err != nil {
		return reply{}, err
	}
	if body.ExpectedRevision == nil || *body.ExpectedRevision < 0 {
		return reply{}, invalid("expected_suite_revision is required")
	}
	if suite.Revision != *body.ExpectedRevision {
		return reply{}, errVersion
	}
	if suite.Revision == 0 {
		suite.ID, err = randomID("suite_")
	} else {
		_, err = op.exec(`UPDATE gateway_evaluation_suites SET expires_at=$3 WHERE suite_id=$1 AND revision=$2`,
			suite.ID, suite.Revision, op.now.Add(evaluationRetention))
	}
	if err != nil {
		return reply{}, err
	}
	suite.Revision++
	suite.SavedAt, suite.SavedBy, suite.Cases = &op.now, op.actor.Actor.ID, body.Cases
	encrypted, err := op.gateway.sealEvaluation("suite", evaluationSuiteKey(suite.ID, suite.Revision), suite.Cases)
	if err != nil {
		return reply{}, err
	}
	_, err = op.exec(`INSERT INTO gateway_evaluation_suites
		(project_id,workspace_id,agent_id,suite_id,revision,saved_by,saved_at,cases_ciphertext)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, target.ProjectID, target.WorkspaceID, target.AgentID,
		suite.ID, suite.Revision, suite.SavedBy, op.now, encrypted)
	op.event.RequestID, op.event.Revision = suite.ID, suite.Revision
	return respond(http.StatusOK, suite), err
}

func quoteEvaluation(op *operation) (reply, error) {
	target, err := op.evaluationTarget(true)
	if err != nil {
		return reply{}, err
	}
	var request evaluationRequest
	if err := decode(op.request, &request, false); err != nil {
		return reply{}, err
	}
	if !request.WorkbenchTarget.valid() {
		return reply{}, invalid("A valid workbench_target is required")
	}
	plan, err := op.planEvaluation(target, request)
	if err != nil {
		return reply{}, err
	}
	ticket := evaluationTicket{
		Target: target, Actor: op.actor.Actor.ID, ExpiresAt: op.now.Add(evaluationQuoteTTL), Request: request,
		Fingerprint: plan.fingerprint(),
	}
	encrypted, err := op.gateway.sealEvaluation("quote", "", ticket)
	if err != nil {
		return reply{}, err
	}
	return respond(http.StatusOK, struct {
		evaluationDefinition
		Token     string    `json:"quote_token"`
		ExpiresAt time.Time `json:"expires_at"`
	}{plan.Definition, base64.RawURLEncoding.EncodeToString(encrypted), ticket.ExpiresAt}), nil
}

func submitEvaluation(op *operation) (reply, error) {
	target, err := op.evaluationTarget(true)
	if err != nil {
		return reply{}, err
	}
	var body struct {
		Token string `json:"quote_token"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	var ticket evaluationTicket
	encrypted, err := base64.RawURLEncoding.Strict().DecodeString(body.Token)
	if len(body.Token) > 4096 || err != nil || base64.RawURLEncoding.EncodeToString(encrypted) != body.Token ||
		op.gateway.openEvaluation("quote", "", encrypted, &ticket) != nil ||
		ticket.Target != target || ticket.Actor != op.actor.Actor.ID {
		return reply{}, errEvaluationQuote
	}
	return op.acceptEvaluation(ticket, tokenHash(body.Token))
}
