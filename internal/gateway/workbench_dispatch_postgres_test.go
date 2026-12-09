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
)

type pw06TestPublications struct {
	fixture     pw06Fixture
	revoked     atomic.Bool
	sameIDGroup atomic.Bool
}

func (s *pw06TestPublications) catalog(_ *operation, scope Scope) (int64, []workbenchTargetRoute, error) {
	if scope != s.fixture.Scope {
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
	ref := s.fixture.Bindings[agent]
	snapshot.ProviderID, snapshot.ModelID = ref.Provider, ref.Model
	return WorkbenchAttemptConfiguration{PublicationRevision: published, Target: WorkbenchTarget(request),
		Snapshot: snapshot, scope: scope}, err
}

func (s *pw06TestPublications) binding(_ *operation, scope Scope, model ProviderModelRef) (workbenchDispatchModel, error) {
	primary := s.fixture.Bindings[s.fixture.Publication.DirectIDs[0]]
	if scope != s.fixture.Scope || model.ProviderID == primary.Provider && s.revoked.Load() {
		return workbenchDispatchModel{}, errPolicy
	}
	return workbenchDispatchModel{ProviderID: model.ProviderID, ModelID: model.ModelID, Version: 1}, nil
}

func pw06Start(f fixture, publications workbenchDispatchSource) fixture {
	f.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	app, err := OpenWithAdmin(ctx, f.config, AdminConfig{Identity: testAdminIdentity})
	if err != nil {
		f.t.Fatal(err)
	}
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
	s := &pw06TestPublications{fixture: readPW06Fixture(t)}
	f, second := pw06Start(f, s), pw06Start(f, s)
	scope := s.fixture.Scope
	policy := basicPolicy(scope.ProjectID)
	policy.ModelIDs = []string{"summary-v1"}
	policy.MaxConcurrency, policy.ModelRequestBudget = concurrency, requestBudget
	f.project(scope.WorkspaceID, policy, policy)
	db := f.releaseDB()
	for i, agent := range s.fixture.Publication.Groups["chain"].Agents {
		f.want(201, "POST", "/admin/company-agents", testAdmin, "", map[string]any{
			"id": agent, "name": agent, "enabled": true, "capability": "work", "model_route": "gateway",
			"model_id": s.fixture.Bindings[agent].Model, "model_requests": 1, "tools": []string{"records.read"},
			"harness": "pinned " + agent, "pricing": AgentPricing{"fixed", int64(100 + i), "TWD"},
		})
		seedConsumerAgent(t, db, scope, agent)
	}
	return f, second, db, seedConsumerKey(t, db, scope, ""), s
}

func pw06Node(f fixture, scope Scope, id string) string {
	token := f.node(id, "managed", scope.WorkspaceID)
	f.want(200, "POST", "/nodes/"+id+"/register", token, "", map[string]any{
		"capabilities": []string{"work"}, "ready_model_ids": []string{"summary-v1"},
	})
	return token
}

func pw06Submit(f fixture, token string, request WorkbenchTaskSubmission) string {
	return unpack[map[string]string](f.t, f.want(202, "POST", "/tasks", token, "alice", request))["task_id"]
}

func pw06Trace(f fixture, token, id string) workbenchDispatchTaskView {
	return unpack[workbenchDispatchTaskView](f.t, f.want(200, "GET", "/tasks/"+id, token, "alice", nil))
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
			scope := source.fixture.Scope
			catalog := unpack[struct {
				Revision int64                  `json:"publication_revision"`
				Targets  []workbenchTargetRoute `json:"targets"`
			}](t, a.want(200, "GET", "/targets", key.Token, "alice", nil))
			if catalog.Revision != 4 || len(catalog.Targets) != 3 {
				t.Fatalf("catalog: %+v", catalog)
			}
			direct := source.fixture.Submissions["direct-not-sent"].Request
			group := source.fixture.Submissions["group-fallback"].Request

			type response struct {
				wireResponse
				err error
			}
			send := func(start <-chan struct{}, replies chan<- response, f fixture, path string, body any) {
				<-start
				r, err := f.exchange("POST", path, key.Token, "alice", body)
				replies <- response{r, err}
			}
			start, replies := make(chan struct{}), make(chan response, 2)
			go send(start, replies, a, "/tasks", direct)
			go send(start, replies, b, "/tasks", direct)
			close(start)
			var directID string
			for i := 0; i < 2; i++ {
				r := <-replies
				if r.err != nil || r.code != 202 {
					t.Fatalf("parallel direct reply %d: %s (%v)", r.code, r.body, r.err)
				}
				id := unpack[map[string]string](t, r.wireResponse)["task_id"]
				if i != 0 && id != directID {
					t.Fatalf("parallel submits created different task IDs: %s and %s", directID, id)
				}
				directID = id
			}
			if id := pw06Submit(b, key.Token, direct); id != directID {
				t.Fatalf("lost response replay got %s, want %s", id, directID)
			}
			source.sameIDGroup.Store(true)
			changed := direct
			changed.Target.Type = "group"
			checkFault(t, b.want(409, "POST", "/tasks", key.Token, "alice", changed), "idempotency_conflict")
			b.want(404, "GET", "/tasks/"+directID, key.Token, "other-user", nil)
			otherScope := Scope{WorkspaceID: scope.WorkspaceID, ProjectID: "other-project"}
			seedScope(t, db, otherScope.WorkspaceID, otherScope.ProjectID)
			b.want(404, "GET", "/tasks/"+directID, seedConsumerKey(t, db, otherScope, "").Token, "alice", nil)

			group.Target.ID = "balanced"
			start, replies = make(chan struct{}), make(chan response, 3)
			for i, f := range []fixture{a, b, a} {
				submission := group
				submission.IdempotencyKey = fmt.Sprintf("balance-%d", i%2)
				go send(start, replies, f, "/tasks", submission)
			}
			close(start)
			ids := map[string]bool{}
			for i := 0; i < 3; i++ {
				r := <-replies
				if r.err != nil || r.code != 202 {
					t.Fatalf("parallel group reply %d: %s (%v)", r.code, r.body, r.err)
				}
				ids[unpack[map[string]string](t, r.wireResponse)["task_id"]] = true
			}
			if len(ids) != 2 {
				t.Fatalf("two intents should produce two tasks: %v", ids)
			}
			firstAgents := map[string]bool{}
			var work []string
			for id := range ids {
				trace := pw06Trace(a, key.Token, id).Dispatch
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

			start, replies = make(chan struct{}), make(chan response, 2)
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
	backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		backupSends.Add(1)
		fmt.Fprint(w, ea6Completion)
	}))
	defer backup.Close()
	f, other, db, key, source := pw06Setup(base, 1, 6)
	scope := source.fixture.Scope
	for i, agent := range source.fixture.Publication.Groups["chain"].Agents {
		ref := source.fixture.Bindings[agent]
		endpoint := []string{primary, backup.URL}[i]
		path := "/admin/providers/" + ref.Provider
		f.want(200, "PUT", path, testAdmin, "", map[string]any{
			"kind": providerOpenAI, "enabled": true, "name": ref.Provider, "endpoint": endpoint, "credential": "fixture", "expected_version": 0,
		})
		releaseExec(t, db, `UPDATE gateway_providers SET catalog_verified=true WHERE id=$1`, ref.Provider)
		releaseExec(t, db, `INSERT INTO gateway_provider_models (provider_id,model_id) VALUES ($1,$2)`, ref.Provider, ref.Model)
		f.want(200, "PUT", "/admin/workspaces/"+scope.WorkspaceID+"/provider-grants/"+ref.Provider, testAdmin, "", map[string]bool{"enabled": true})
		f.want(200, "POST", path+"/models/"+ref.Model+"/prices", testAdmin, "", map[string]any{
			"model_version": 1, "model_route": routeGateway, "route_key": "primary", "version": 1, "effective_at": time.Now().Add(-time.Hour),
			"currency": "TWD", "input_micros_per_token": "4", "output_micros_per_token": "6",
			"input_token_limit": 10, "output_token_limit": 5, "output_limit_field": "max_completion_tokens",
		})
	}
	token := pw06Node(f, scope, "worker")
	claim := func(g fixture, id, requestID string) assignment {
		r := g.want(200, "POST", "/nodes/worker/claim", token, "", map[string]string{"request_id": requestID, "task_id": id})
		return unpack[map[string]assignment](t, r)["assignment"]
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
		view := pw06Trace(other, key.Token, taskID)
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
		return pw06Submit(f, key.Token, source.fixture.Submissions[caseID].Request)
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
	withToolID := pw06Submit(f, key.Token, withTool)
	toolAttempt := claim(f, withToolID, "tool")
	tool := f.want(200, "POST", "/nodes/worker/attempts/"+toolAttempt.AttemptID+"/tool-grants", token, "", map[string]any{
		"lease_version": toolAttempt.LeaseVersion, "call_id": "effect", "tool_id": "records.read", "arguments": map[string]any{},
	})
	grant := unpack[struct {
		ID string `json:"grant_id"`
	}](t, tool)
	f.want(200, "POST", "/tool-grants/"+grant.ID+"/consume", key.Token, "alice", map[string]any{"arguments": map[string]any{}})
	checkFault(t, model(f, toolAttempt, 502), "workbench_model_not_sent")
	notSent(f, toolAttempt)
	toolView := pw06Trace(f, key.Token, withToolID)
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
	if replay := pw06Submit(other, key.Token, source.fixture.Submissions["group-unknown"].Request); replay != unknownID {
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
	if pw06Trace(f, key.Token, unknownID).Dispatch.PendingReconciliation {
		t.Fatal("settled Workbench attempt still has a cost hold")
	}

	queuedRequest := source.fixture.Submissions["group-after-revocation"].Request
	queuedRequest.IdempotencyKey = "revoked-while-queued"
	queuedID := pw06Submit(f, key.Token, queuedRequest)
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
