package gateway

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/agentresources"
)

type pw06TestPublications struct {
	scope       Scope
	fixture     pw06Fixture
	revoked     atomic.Bool
	sameIDGroup atomic.Bool
}

func (s *pw06TestPublications) catalog(_ *operation, scope Scope) (int64, []workbenchTargetRoute, error) {
	if scope != s.scope {
		return 0, nil, errNotFound
	}
	p := s.fixture.Publication
	var routes []workbenchTargetRoute
	for _, id := range p.DirectIDs {
		routes = append(routes, workbenchTargetRoute{WorkbenchTaskTarget: WorkbenchTaskTarget{"agent", id}, Agents: []string{id}})
	}
	for id, group := range p.Groups {
		routes = append(routes, workbenchTargetRoute{WorkbenchTaskTarget{"group", id}, group.Strategy, group.Agents})
	}
	if s.sameIDGroup.Load() {
		for _, id := range p.DirectIDs {
			routes = append(routes, workbenchTargetRoute{WorkbenchTaskTarget{"group", id}, "ordered", []string{id}})
		}
	}
	return p.Revision, routes, nil
}

func (s *pw06TestPublications) resolve(op *operation, scope Scope, request WorkbenchTaskTarget, agent string, revision int64,
	_ time.Time) (WorkbenchAttemptConfiguration, error) {
	published, routes, err := s.catalog(op, scope)
	if err != nil || revision != 0 && published != revision || !slices.ContainsFunc(routes, func(r workbenchTargetRoute) bool {
		return r.WorkbenchTaskTarget == request && slices.Contains(r.Agents, agent)
	}) {
		return WorkbenchAttemptConfiguration{}, errNotFound
	}
	p, err := op.project(scope.WorkspaceID, scope.ProjectID)
	if err != nil {
		return WorkbenchAttemptConfiguration{}, err
	}
	assignment, err := op.workspaceAgent(p.ID, p.WorkspaceID, agent)
	if err != nil {
		return WorkbenchAttemptConfiguration{}, err
	}
	if !assignment.Agent.Enabled || !assignment.Agent.allowedBy(p.Policy) {
		return WorkbenchAttemptConfiguration{}, errPolicy
	}
	snapshot, err := op.snapshotCompanyAgent(p, assignment)
	return WorkbenchAttemptConfiguration{PublicationRevision: published, Target: WorkbenchTarget(request),
		Snapshot: snapshot, scope: scope}, err
}

func (s *pw06TestPublications) binding(op *operation, scope Scope, snapshot CompanyAgentSnapshot) (workbenchDispatchModel, error) {
	primary := s.fixture.Bindings[s.fixture.Publication.DirectIDs[0]]
	if scope != s.scope || snapshot.ProviderID == primary.Provider && s.revoked.Load() {
		return workbenchDispatchModel{}, errPolicy
	}
	return (workbenchDispatchOwners{}).binding(op, scope, snapshot)
}

func pw06Start(f fixture, publications workbenchDispatchSource) fixture {
	f.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	app, err := OpenWithAdmin(ctx, f.config, f.adminConfig())
	if err != nil {
		f.t.Fatal(err)
	}
	f.app = app
	app.workbenchDispatch = publications
	app.modelHTTP.Timeout = 500 * time.Millisecond
	server := httptest.NewServer(app.Handler())
	f.t.Cleanup(func() {
		server.Close()
		app.Close()
	})
	f.base = server.URL
	return f
}

func pw06Setup(f fixture, concurrency int, requestBudget int64) (fixture, fixture, *sql.DB, issuedKey, *pw06TestPublications) {
	t := f.t
	t.Helper()
	f.config.LeaseTTL = 30 * time.Second
	s := &pw06TestPublications{scope: Scope{WorkspaceID: "ws-notes", ProjectID: fixturePrNotes}, fixture: readPW06Fixture(t)}
	scope := s.scope
	f = f.withResourceHosts(routeGateway, []Scope{scope}, "worker", "worker-0", "worker-1")
	f, second := pw06Start(f, s), pw06Start(f, s)
	policy := basicPolicy()
	policy.ModelIDs = []string{"summary-v1"}
	policy.MaxConcurrency, policy.ModelRequestBudget = concurrency, requestBudget
	f.project(scope.WorkspaceID, policy, policy, scope.ProjectID)
	db := f.releaseDB()
	return f, second, db, seedConsumerKey(t, db, scope, ""), s
}

func (s *pw06TestPublications) seedAgents(f fixture, db *sql.DB) {
	f.t.Helper()
	for i, agent := range s.fixture.Publication.Groups["chain"].Agents {
		ref := s.fixture.Bindings[agent]
		snapshot := consumerFixtureSnapshot(agent, "work", 1)
		snapshot.ProviderID, snapshot.ModelID = ref.Provider, ref.Model
		snapshot.Harness, snapshot.Tools = "pinned "+agent, []string{"records.read"}
		snapshot.Pricing = AgentPricing{"fixed", int64(100 + i), "TWD"}
		f.addConsumerAgent(snapshot)
		seedConsumerAgent(f.t, db, s.scope, agent)
	}
}

func pw06Node(f fixture, scope Scope, id string) string {
	token := f.node(id, "managed", scope.WorkspaceID)
	f.want(200, "POST", "/nodes/"+id+"/register", token, "", map[string]any{
		"capabilities": []string{"work"}, "ready_model_ids": []string{"summary-v1"},
		"agent_resource_capabilities": resourceCapabilities(agentresources.MaxResolveBytes),
	})
	return token
}

// Exercise the queue used by linear runs without a consumer task HTTP adapter.
func pw06Gateway(f fixture, source workbenchDispatchSource) *Gateway {
	f.t.Helper()
	hosts, err := configureResourcePolicyHosts(f.resourceHosts)
	if err != nil {
		f.t.Fatal(err)
	}
	return &Gateway{db: f.releaseDB(), workbenchDispatch: source, resourcePolicyHosts: hosts}
}

func pw06Enqueue(ctx context.Context, g *Gateway, token string, request WorkbenchTaskSubmission) (string, error) {
	var id string
	err := g.evaluationTx(ctx, func(op *operation) error {
		actor, err := fixtureConsumer(op, token)
		if err != nil {
			return err
		}
		op.actor = actor
		p, err := op.consumerProject()
		if err != nil {
			return err
		}
		id, err = op.enqueueWorkbenchTask(p, request)
		if err != nil {
			return err
		}
		d, err := op.workbenchDispatchState(id)
		if err != nil {
			return err
		}
		return bindFixtureTask(op, id, request.Target, d.Revision)
	})
	return id, err
}

func pw06Submit(t *testing.T, g *Gateway, token string, request WorkbenchTaskSubmission) string {
	t.Helper()
	prepareDispatchBinding(t, g, token, request)
	id, err := pw06Enqueue(t.Context(), g, token, request)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func pw06Denied(t *testing.T, g *Gateway, token string, request WorkbenchTaskSubmission, want string) {
	t.Helper()
	if _, err := pw06Enqueue(t.Context(), g, token, request); err == nil || err.Error() != want {
		t.Fatalf("submit: got %v, want %s", err, want)
	}
}

func pw06Trace(t *testing.T, g *Gateway, id string) workbenchDispatchTaskView {
	t.Helper()
	var view workbenchDispatchTaskView
	if err := g.evaluationTx(t.Context(), func(op *operation) error {
		var err error
		view, err = readDispatchTrace(op, id)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return view
}

func TestPostgresPW06ParallelDispatch(t *testing.T) {
	for _, test := range []struct {
		name        string
		concurrency int
		budget      int64
	}{{"model_requests", 2, 1}, {"concurrency", 1, 2}} {
		t.Run(test.name, func(t *testing.T) {
			f := newPostgresFixture(t)
			a, b, db, key, source := pw06Setup(f, test.concurrency, test.budget)
			scope := source.scope
			for _, ref := range source.fixture.Bindings {
				seedConsumerModel(t, db, scope.WorkspaceID, ProviderModelRef{ProviderID: ref.Provider, ModelID: ref.Model})
			}
			source.seedAgents(a, db)
			queue := pw06Gateway(a, source)
			direct := source.fixture.Submissions["direct-not-sent"].Request
			group := source.fixture.Submissions["group-fallback"].Request

			prepareDispatchBinding(t, queue, key.Token, direct)
			type submissionResult struct {
				id  string
				err error
			}
			send := func(start <-chan struct{}, replies chan<- submissionResult, body WorkbenchTaskSubmission) {
				<-start
				id, err := pw06Enqueue(t.Context(), queue, key.Token, body)
				replies <- submissionResult{id, err}
			}
			start, submitted := make(chan struct{}), make(chan submissionResult, 3)
			go send(start, submitted, direct)
			go send(start, submitted, direct)
			close(start)
			first, second := <-submitted, <-submitted
			if first.err != nil || second.err != nil || first.id != second.id {
				t.Fatalf("parallel submit: %+v %+v", first, second)
			}
			directID := first.id
			if id := pw06Submit(t, queue, key.Token, direct); id != directID {
				t.Fatalf("lost response replay got %s, want %s", id, directID)
			}
			source.sameIDGroup.Store(true)
			changed := direct
			changed.Target.Type = "group"
			pw06Denied(t, queue, key.Token, changed, "idempotency_conflict")
			group.Target.ID = "balanced"
			prepareDispatchBinding(t, queue, key.Token, group)
			start = make(chan struct{})
			for i := range 3 {
				submission := group
				submission.IdempotencyKey = fmt.Sprintf("balance-%d", i%2)
				go send(start, submitted, submission)
			}
			close(start)
			ids := map[string]bool{}
			for range 3 {
				r := <-submitted
				if r.err != nil {
					t.Fatal(r.err)
				}
				ids[r.id] = true
			}
			if len(ids) != 2 {
				t.Fatalf("two intents should produce two tasks: %v", ids)
			}
			firstAgents := map[string]bool{}
			var work []string
			for id := range ids {
				trace := pw06Trace(t, queue, id).Dispatch
				firstAgents[trace.CandidateAgentIDs[0]] = true
				work = append(work, id)
			}
			if len(firstAgents) != 2 {
				t.Fatalf("round robin advanced per request instead of per task: %v", firstAgents)
			}
			var next int
			if err := db.QueryRow(`SELECT next_index FROM gateway_dispatch_round_robin WHERE group_id='balanced'`).Scan(&next); err != nil || next != 0 {
				t.Fatalf("two accepted tasks should make one rotation: index=%d, %v", next, err)
			}

			type response struct {
				wireResponse
				err error
			}
			start, replies := make(chan struct{}), make(chan response, 2)
			for i, f := range []fixture{a, b} {
				node := fmt.Sprintf("worker-%d", i)
				token := pw06Node(f, scope, node)
				go func(f fixture, taskID string) {
					<-start
					r, err := f.exchange("POST", "/nodes/"+node+"/claim", token, "", map[string]string{"request_id": "claim", "task_id": taskID})
					replies <- response{r, err}
				}(f, work[i])
			}
			close(start)
			var issued, waiting int
			for i := 0; i < 2; i++ {
				r := <-replies
				switch {
				case r.err == nil && r.code == 200:
					issued++
				case r.err == nil && r.code == 204:
					waiting++
				default:
					t.Fatalf("parallel claim %d: %s (%v)", r.code, r.body, r.err)
				}
			}
			var reserved int64
			err := db.QueryRow(`SELECT model_reserved FROM gateway_projects WHERE workspace_id=$1 AND id=$2`, scope.WorkspaceID, scope.ProjectID).Scan(&reserved)
			if err != nil || issued != 1 || waiting != 1 || reserved != 1 {
				t.Fatalf("issued=%d waiting=%d reserved=%d: %v", issued, waiting, reserved, err)
			}
		})
	}
}

func TestPostgresPW06ConfirmedAndUnknownDelivery(t *testing.T) {
	base := newPostgresFixture(t)
	primary := ea6UnavailableEndpoint(t)
	var backupSends, primarySends atomic.Int64
	backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			fmt.Fprint(w, `{"data":[{"id":"summary-v1"}]}`)
			return
		}
		backupSends.Add(1)
		fmt.Fprint(w, ea6Completion)
	}))
	defer backup.Close()
	f, other, db, key, source := pw06Setup(base, 1, 6)
	scope := source.scope
	for i, agent := range source.fixture.Publication.Groups["chain"].Agents {
		ref := source.fixture.Bindings[agent]
		endpoint := []string{primary, backup.URL}[i]
		model := ea5SetupOpenAIModel(t, f, ref.Provider, endpoint, "fixture", ref.Model, []string{routeGateway}, nil)
		f.want(200, "PUT", "/admin/workspaces/"+scope.WorkspaceID+"/provider-grants/"+ref.Provider, testAdmin, "", map[string]bool{"enabled": true})
		ea6Price(f, model, routeGateway, primaryModelRoute, "", 5)
	}
	source.seedAgents(f, db)
	queue := pw06Gateway(f, source)
	token := pw06Node(f, scope, "worker")
	claim := func(g fixture, id, requestID string) assignment {
		r := g.want(200, "POST", "/nodes/worker/claim", token, "", map[string]string{"request_id": requestID, "task_id": id})
		a := unpack[map[string]assignment](t, r)["assignment"]
		g.loadTaskResources("worker", token, a)
		return a
	}
	model := func(g fixture, a assignment, code int) wireResponse {
		return g.want(code, "POST", "/nodes/worker/attempts/"+a.AttemptID+"/model", token, "", modelCall{
			Version: a.LeaseVersion, RequestID: "model-0", Request: json.RawMessage(`{"messages":[{"role":"user","content":"note"}],"max_completion_tokens":5}`),
		})
	}
	notSent := func(g fixture, a assignment) wireResponse {
		return g.want(200, "POST", "/nodes/worker/attempts/"+a.AttemptID+"/finish", token, "", map[string]any{
			"lease_version": a.LeaseVersion, "status": "failed", "reclaimed": true, "dispatch_outcome": "not_sent",
		})
	}
	checkTrace := func(caseID, taskID string) workbenchDispatchTaskView {
		t.Helper()
		want := source.fixture.Submissions[caseID].Attempts
		view := pw06Trace(t, queue, taskID)
		got := view.Dispatch.Attempts
		if len(got) != len(want) {
			t.Fatalf("%s attempts: %+v", caseID, got)
		}
		for i, w := range want {
			ref := source.fixture.Bindings[w.AgentID]
			if got[i].AgentID != w.AgentID || got[i].Outcome != w.Outcome || got[i].ProviderID != ref.Provider || got[i].ProviderModelID != ref.Model {
				t.Fatalf("%s attempt %d: %+v", caseID, i+1, got[i])
			}
		}
		return view
	}
	submit := func(caseID string) string {
		return pw06Submit(t, queue, key.Token, source.fixture.Submissions[caseID].Request)
	}

	directID := submit("direct-not-sent")
	direct := claim(f, directID, "direct")
	checkFault(t, model(f, direct, 502), "workbench_model_not_sent")
	checkFault(t, model(other, direct, 502), "workbench_model_not_sent")
	notSent(other, direct)
	view := checkTrace("direct-not-sent", directID)
	if view.Task.Status != "failed" || view.Dispatch.PendingReconciliation {
		t.Fatalf("confirmed non-delivery: %+v", view)
	}
	var released bool
	if err := db.QueryRow(`SELECT state='released' AND outcome='not_sent' FROM gateway_model_ledger WHERE attempt_id=$1`,
		direct.AttemptID).Scan(&released); err != nil || !released {
		t.Fatalf("confirmed non-delivery did not release the cost hold: %v (%v)", released, err)
	}

	groupID := submit("group-fallback")
	first := claim(f, groupID, "first")
	checkFault(t, model(f, first, 502), "workbench_model_not_sent")
	recorded := notSent(other, first)
	if status := unpack[Task](t, recorded).Status; status != "queued" {
		t.Fatalf("group should requeue after safe non-delivery: %s", status)
	}
	next := claim(other, groupID, "next")
	if got := notSent(f, first); !pw06EqualReply(t, recorded.body, got.body) {
		t.Fatalf("finish replay changed after the next lease: %s and %s", recorded.body, got.body)
	}
	model(other, next, 200)
	f.finish(200, "worker", token, next, "succeeded", "result-group")
	checkTrace("group-fallback", groupID)
	var before, after, historical string
	var fees int64
	err := db.QueryRow(`SELECT d.initial_snapshot#>>'{agent_snapshot,harness}',t.agent_snapshot->>'harness',
		w.agent_snapshot->>'harness',(SELECT count(*) FROM gateway_task_charges WHERE task_id=t.id AND amount_minor=101)
		FROM gateway_dispatches d JOIN gateway_tasks t ON t.id=d.task_id
		JOIN gateway_dispatch_attempts w ON w.attempt_id=$2 WHERE t.id=$1`, groupID, first.AttemptID).
		Scan(&before, &after, &historical, &fees)
	if err != nil || before != "pinned "+first.AgentID || before != historical || after != "pinned "+next.AgentID || before == after || fees != 1 {
		t.Fatalf("snapshots or fee changed: initial %q, active %q, historical %q, fees %d, %v", before, after, historical, fees, err)
	}
	var modelUsed int64
	if err := db.QueryRow(`SELECT model_used FROM gateway_projects WHERE workspace_id=$1 AND id=$2`, scope.WorkspaceID, scope.ProjectID).Scan(&modelUsed); err != nil || modelUsed != 1 {
		t.Fatalf("confirmed non-delivery should release model request quota: %d (%v)", modelUsed, err)
	}

	// Even when the upstream request was not sent, a consumed tool grant
	// means this Agent might already have produced a domain side effect.
	withTool := source.fixture.Submissions["group-fallback"].Request
	withTool.IdempotencyKey = "already-used-tool"
	withToolID := pw06Submit(t, queue, key.Token, withTool)
	toolAttempt := claim(f, withToolID, "tool")
	tool := f.want(200, "POST", "/nodes/worker/attempts/"+toolAttempt.AttemptID+"/tool-grants", token, "", map[string]any{
		"lease_version": toolAttempt.LeaseVersion, "call_id": "effect", "tool_id": "records.read", "arguments": map[string]any{},
	})
	grant := unpack[struct {
		ID string `json:"grant_id"`
	}](t, tool)
	f.want(200, "POST", "/projects/"+scope.ProjectID+"/tool-grants/"+grant.ID+"/consume", key.Token, "", map[string]any{"arguments": map[string]any{}})
	checkFault(t, model(f, toolAttempt, 502), "workbench_model_not_sent")
	notSent(f, toolAttempt)
	toolView := pw06Trace(t, queue, withToolID)
	if toolView.Task.Status != "failed" || len(toolView.Dispatch.Attempts) != 1 || toolView.Dispatch.Attempts[0].Outcome != "unknown" {
		t.Fatalf("consumed tool grant should stop fallback: %+v", toolView)
	}

	ea6Listen(t, primary, func(_ http.ResponseWriter, r *http.Request) {
		primarySends.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
		select {
		case <-r.Context().Done():
		case <-time.After(3 * time.Second):
		}
	})
	unknownID := submit("group-unknown")
	uncertain := claim(other, unknownID, "unknown")
	checkFault(t, model(f, uncertain, 502), "model_provider_failed")
	checkFault(t, model(other, uncertain, 502), "model_provider_failed")
	f.finish(200, "worker", token, uncertain, "failed", "")
	if replay := pw06Submit(t, queue, key.Token, source.fixture.Submissions["group-unknown"].Request); replay != unknownID {
		t.Fatalf("unknown delivery replay got %s, want %s", replay, unknownID)
	}
	if !checkTrace("group-unknown", unknownID).Dispatch.PendingReconciliation || primarySends.Load() != 1 {
		t.Fatalf("unknown receipt or send count: %d", primarySends.Load())
	}
	var state, reason string
	var held int64
	err = db.QueryRow(`SELECT state,reason_code,reserved_cost_micros FROM gateway_model_ledger WHERE attempt_id=$1`, uncertain.AttemptID).
		Scan(&state, &reason, &held)
	if err != nil || state != "pending" || reason != "outcome_unknown" || held <= 0 {
		t.Fatalf("unknown cost hold was lost: %s %s %d %v", state, reason, held, err)
	}
	f.want(204, "POST", "/nodes/worker/claim", token, "", map[string]string{"request_id": "no-fallback", "task_id": unknownID})
	reconcile := map[string]any{"attempt_id": uncertain.AttemptID, "request_id": "model-0", "route_attempt": 1,
		"route_key": "primary", "status": "failed", "usage": map[string]int{"input_tokens": 2, "output_tokens": 1}}
	path := "/admin/workspaces/" + scope.WorkspaceID + "/projects/" + scope.ProjectID + "/cost-reconciliations"
	beforeReconcile := f.want(200, "POST", path, testAdmin, "", reconcile)
	if afterReconcile := other.want(200, "POST", path, testAdmin, "", reconcile); !pw06EqualReply(t, beforeReconcile.body, afterReconcile.body) {
		t.Fatalf("reconciliation replay changed its receipt: %s and %s", beforeReconcile.body, afterReconcile.body)
	}
	if pw06Trace(t, queue, unknownID).Dispatch.PendingReconciliation {
		t.Fatal("settled Workbench attempt still has a cost hold")
	}

	queuedRequest := source.fixture.Submissions["group-after-revocation"].Request
	queuedRequest.IdempotencyKey = "revoked-while-queued"
	queuedID := pw06Submit(t, queue, key.Token, queuedRequest)
	source.revoked.Store(true)
	beforeRevocation := claim(other, queuedID, "queued-before-revocation")
	model(other, beforeRevocation, 200)
	f.finish(200, "worker", token, beforeRevocation, "succeeded", "result-queued-before-revocation")
	queued := checkTrace("group-after-revocation", queuedID)
	if len(queued.Dispatch.Skipped) != 1 || queued.Dispatch.Skipped[0].AgentID != first.AgentID {
		t.Fatalf("claim did not recheck the queued binding: %+v", queued.Dispatch.Skipped)
	}
	revokedID := submit("group-after-revocation")
	revoked := claim(f, revokedID, "after-revocation")
	model(f, revoked, 200)
	f.finish(200, "worker", token, revoked, "succeeded", "result-backup")
	view = checkTrace("group-after-revocation", revokedID)
	if len(view.Dispatch.Skipped) != 1 || view.Dispatch.Skipped[0].AgentID != first.AgentID || backupSends.Load() != 3 {
		t.Fatalf("revocation skip or backup sends: %+v, %d", view.Dispatch.Skipped, backupSends.Load())
	}
}

func pw06EqualReply(t *testing.T, first, replay []byte) bool {
	t.Helper()
	a, err := canonicalJSON(first)
	if err != nil {
		t.Fatal(err)
	}
	b, err := canonicalJSON(replay)
	if err != nil {
		t.Fatal(err)
	}
	return bytes.Equal(a, b)
}

type workbenchAttemptView struct {
	AttemptID             string `json:"attempt_id"`
	AgentID               string `json:"agent_id"`
	ProviderID            string `json:"provider_id"`
	ProviderModelID       string `json:"model_id"`
	ModelVersion          int64  `json:"model_version"`
	CompanyRevision       int64  `json:"company_revision"`
	AssignmentRevision    int64  `json:"assignment_revision"`
	PolicyVersion         int64  `json:"policy_version"`
	Outcome               string `json:"outcome"`
	ReasonCode            string `json:"reason_code,omitempty"`
	PendingReconciliation bool   `json:"pending_reconciliation"`
}

type workbenchDispatchTrace struct {
	Target                WorkbenchTaskTarget     `json:"target"`
	PublicationRevision   int64                   `json:"publication_revision"`
	CandidateAgentIDs     []string                `json:"candidate_agent_ids"`
	Skipped               []workbenchSkippedAgent `json:"skipped"`
	Attempts              []workbenchAttemptView  `json:"attempts"`
	PendingReconciliation bool                    `json:"pending_reconciliation"`
}

type workbenchDispatchTaskView struct {
	Task     Task                    `json:"task"`
	Dispatch *workbenchDispatchTrace `json:"dispatch,omitempty"`
}

func scanWorkbenchAttemptView(row scanner) (workbenchAttemptView, error) {
	var view workbenchAttemptView
	err := row.Scan(&view.AttemptID, &view.AgentID, &view.ProviderID, &view.ProviderModelID, &view.ModelVersion,
		&view.CompanyRevision, &view.AssignmentRevision, &view.PolicyVersion, &view.Outcome, &view.ReasonCode, &view.PendingReconciliation)
	return view, err
}

func readDispatchTrace(op *operation, id string) (workbenchDispatchTaskView, error) {
	t, err := op.task(id)
	if err != nil {
		return workbenchDispatchTaskView{}, err
	}
	t.ResultRef, err = op.taskResultReference(t)
	if err != nil {
		return workbenchDispatchTaskView{}, err
	}
	d, err := op.workbenchDispatchState(id)
	if err != nil {
		return workbenchDispatchTaskView{}, err
	}
	rows, err := op.rows(`SELECT w.attempt_id,w.agent_snapshot->>'agent_id',w.provider_id,w.provider_model_id,w.model_version,
		COALESCE((w.agent_snapshot->>'agent_revision')::bigint,0),COALESCE((w.agent_snapshot->>'assignment_revision')::bigint,0),
		COALESCE((w.agent_snapshot->>'policy_version')::bigint,0),
		CASE WHEN w.outcome='running' AND l.unresolved THEN 'unknown' ELSE w.outcome END,
		CASE WHEN w.outcome='running' AND l.unresolved THEN 'outcome_unknown' ELSE w.reason_code END,COALESCE(l.pending,false)
		FROM gateway_dispatch_attempts w JOIN gateway_attempts a ON a.id=w.attempt_id
		CROSS JOIN LATERAL (SELECT bool_or(state='pending') AS pending,
			bool_or(state='pending' AND outcome='unknown') AS unresolved
			FROM gateway_model_ledger WHERE attempt_id=w.attempt_id) l
		WHERE w.task_id=$1
		ORDER BY a.lease_version,a.id`, t.ID)
	if err != nil {
		return workbenchDispatchTaskView{}, err
	}
	attempts, err := collect(rows, scanWorkbenchAttemptView)
	if err != nil {
		return workbenchDispatchTaskView{}, err
	}
	var pending bool
	for _, attempt := range attempts {
		pending = pending || attempt.PendingReconciliation
	}
	return workbenchDispatchTaskView{Task: t.Task, Dispatch: &workbenchDispatchTrace{
		Target: d.Target, PublicationRevision: d.Revision, CandidateAgentIDs: d.CandidateIDs,
		Skipped: d.Skipped, Attempts: attempts, PendingReconciliation: pending,
	}}, nil
}
