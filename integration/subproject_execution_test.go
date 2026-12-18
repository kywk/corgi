package integration

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/lib/pq"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func spCheckDenied(t *testing.T, r response) {
	t.Helper()
	switch r.status {
	case 403, 404, 409:
	default:
		t.Fatalf("expected scope or state rejection, got HTTP %d", r.status)
	}
}

func (f *spExecutionFixture) state(t *testing.T, p project, status string, configured, available int, names ...string) map[string]availabilityAgent {
	t.Helper()
	result := readJSON[struct {
		ID, ParentProjectID, Status  string
		Total, Configured, Available int
		Agents                       []availabilityAgent
	}](t, f.caller.want(t, 200, "GET", spDetail(p), nil))
	expect(t, "child", result.ID, p.id)
	expect(t, "parent", result.ParentProjectID, f.parent.id)
	expect(t, "summary", result.Status, status)
	expect(t, "total", result.Total, len(names))
	expect(t, "configured", result.Configured, configured)
	expect(t, "available", result.Available, available)
	expect(t, "agent count", len(result.Agents), len(names))
	agents := map[string]availabilityAgent{}
	for _, a := range result.Agents {
		agents[a.Name] = a
	}
	for _, name := range names {
		if _, ok := agents[name]; !ok {
			t.Fatalf("missing %s in %+v", name, result)
		}
	}
	t.Logf("%s %s %d available / %d configured / %d total", p.id, status, available, configured, len(names))
	return agents
}

func spMessage(pin availabilityAgent, id string) object {
	return object{"name": pin.Name, "bindingId": pin.BindingID, "bindingRevision": pin.BindingRevision, "messageId": id, "input": object{"note_id": "welcome"}}
}

func (f *spExecutionFixture) send(t *testing.T, p project, pin availabilityAgent, msg string) string {
	t.Helper()
	out := readJSON[struct{ TaskID, ContextID string }](t, f.caller.want(t, 200, "POST", spRoot(p)+"/messages:send", spMessage(pin, msg)))
	if out.TaskID == "" || out.ContextID == "" {
		t.Fatal("missing accepted task or context")
	}
	return out.TaskID
}

func (f *spExecutionFixture) reject(t *testing.T, p project, pin availabilityAgent, msg string) {
	t.Helper()
	before := f.counts(t, p)
	for _, op := range []string{"send", "stream"} {
		r, err := f.caller.request(t.Context(), "POST", spRoot(p)+"/messages:"+op, spMessage(pin, msg+"-"+op))
		if err != nil {
			t.Fatal(err)
		}
		spCheckDenied(t, r)
		f.checkCounts(t, p, before)
	}
}

func (f *spExecutionFixture) verifyTask(t *testing.T, p project, pin availabilityAgent, id, provider string) {
	t.Helper()
	var ok bool
	err := f.db.QueryRowContext(t.Context(), `SELECT t.parent_project_id=$3 AND t.source_lineage_id=$4
 AND t.subproject_epoch=1 AND t.key_id IS NULL AND t.source_key_id=k.id
 AND t.consumer_id=m.consumer_id AND pin.access_client_id=m.local_access_client_id
 AND pin.binding_id=$5 AND pin.binding_revision=$6 AND d.provider_id=$7
 FROM gateway_tasks t JOIN gateway_task_binding_pins pin ON pin.task_id=t.id
 JOIN gateway_dispatches d ON d.task_id=t.id AND d.project_id=t.project_id AND d.workspace_id=t.workspace_id
 JOIN gateway_subproject_mappings m ON m.project_id=t.project_id AND m.epoch=t.subproject_epoch AND m.access_client_id=$8
 JOIN gateway_keys k ON k.workspace_id=t.workspace_id AND k.lineage_id=t.source_lineage_id
 WHERE t.id=$1 AND t.project_id=$2 AND t.workspace_id=$9`, id, p.id, f.parent.id, f.lineage, pin.BindingID, pin.BindingRevision, provider, spSource, workspace).Scan(&ok)
	if err != nil || !ok {
		t.Fatalf("wrong task ownership, binding or dispatch: %v", err)
	}
}

func TestSubprojectAC06Execution(t *testing.T) {
	f := newSPExecutionFixture(t)
	a, b := f.create(t, "team-a"), f.create(t, "team-b")
	f.enable(t, a, "writer")
	// A Group must not be approved as an Agent, even by a direct admin call.
	group := f.preview(t, a, f.proposal(t, a, "writer", "team", true))
	wantError(t, f.owner, 409, "invalid_state", "POST", spBindingPath+"/apply", group)
	f.prepare(t, b, "alternate")
	f.configure(t, b, "writer", "alternate", true)
	pins := make([]availabilityAgent, 2)
	for i, p := range []project{a, b} {
		agents := f.state(t, p, "PARTIALLY_AVAILABLE", 1, 1, "writer", "reviewer")
		pins[i] = agents["writer"]
		if !pins[i].Available || pins[i].BindingID == "" || pins[i].BindingRevision < 1 || agents["reviewer"].Reason != "agent_not_configured" {
			t.Fatalf("unexpected assignments: %+v", agents)
		}
		wantError(t, f.other, 404, "project_inaccessible", "GET", spRoot(p)+"/availability", nil)
		f.other.want(t, 404, "POST", spRoot(p)+"/messages:send", spMessage(pins[i], "private"))
	}
	if pins[0].BindingID == pins[1].BindingID {
		t.Fatal("shared child binding")
	}
	f.reject(t, b, pins[0], "foreign")
	future := pins[0]
	future.BindingRevision++
	f.reject(t, a, future, "unapproved")
	ids := []string{}
	for i, p := range []project{a, b} {
		f.checkCounts(t, p, spExecutionCounts{})
		id := f.send(t, p, pins[i], "same-message")
		if slices.Contains(ids, id) {
			t.Fatal("cross-project message replay")
		}
		ids = append(ids, id)
		f.verifyTask(t, p, pins[i], id, []string{gatewayProviderID, spOtherProvider}[i])
		f.checkCounts(t, p, spExecutionCounts{Tasks: 1, Dispatches: 1})
		f.finish(t, p, id)
		assertTaskCharge(t, f.h.admin, id, 1, (i+1)*priceMinor, priceCurrency)
	}
	a.checkState(t, "writer", ids[0], "TASK_STATE_COMPLETED")
	for _, statement := range []string{
		"UPDATE gateway_tasks SET subproject_access_revision=subproject_access_revision+1 WHERE id=$1",
		"UPDATE gateway_tasks SET subproject_prices='{}' WHERE id=$1",
	} {
		_, err := f.db.ExecContext(t.Context(), statement, ids[0])
		var pg *pq.Error
		if !errors.As(err, &pg) || pg.Code != "23514" {
			t.Fatalf("accepted task source must remain immutable: %v", err)
		}
	}
	// Replaying the accepted ID via SSE returns its terminal state without
	// creating a second dispatch or charge.
	stream := f.caller.want(t, 200, "POST", spRoot(a)+"/messages:stream", spMessage(pins[0], "same-message"))
	data, ok := bytes.CutPrefix(stream.body, []byte("data: "))
	var event struct{ TaskID, Status string }
	if !ok || json.Unmarshal(data, &event) != nil || event.TaskID != ids[0] || event.Status != "completed" {
		t.Fatal("missing terminal SSE task")
	}
	f.checkCounts(t, a, spExecutionCounts{Tasks: 1, Dispatches: 1, Receipts: 1})
	// Use the same well-formed A2A message as the pending-child denial.
	f.renew(t)
	live := a.submit(t, "direct", "writer")
	f.finish(t, a, live)
	wantError(t, f.caller, 404, "project_inaccessible", "GET", spRoot(a)+"/agents", nil)
	f.caller.want(t, 400, "POST", a.httpPath("team")+"/message:send", noteMessage("unconfigured-group"))
	f.caller.want(t, 404, "GET", b.httpPath("writer")+"/tasks/"+ids[0], nil)
	f.other.want(t, 404, "GET", a.httpPath("writer")+"/tasks/"+ids[0], nil)
	// Removing only the second provider's local grant must leave A usable.
	f.h.admin.want(t, 200, "PUT", "/v1/admin/workspaces/"+workspace+"/provider-grants/"+spOtherProvider, object{"enabled": false})
	f.reject(t, b, pins[1], "provider-revoked")
	f.finish(t, a, f.send(t, a, pins[0], "still-usable"))
}

// Inject a reviewed parent revision, without fabricating a child pin or
// changing an immutable declaration. Inheritance and execution use live APIs.
func (f *spExecutionFixture) version(t *testing.T, rev int, status string, decl object) {
	t.Helper()
	body, err := json.Marshal(decl)
	if err != nil {
		t.Fatal(err)
	}
	hash := fmt.Sprintf("sha256:%x", sha256.Sum256(body))
	f.mutate(t, `WITH candidate AS (
 INSERT INTO gateway_registration_candidates(workspace_id,project_id,access_client_id,id,kind,full_name,behavior_hash,declaration,status)
 VALUES($1,$2,$3,$4,'agent','writer',$5,$6,$7) RETURNING *)
 INSERT INTO gateway_requirement_revisions(workspace_id,project_id,access_client_id,requirement_id,revision,candidate_id,requirement_hash)
 SELECT r.workspace_id,r.project_id,r.access_client_id,r.id,$8,c.id,c.behavior_hash
 FROM gateway_agent_requirements r JOIN candidate c USING(workspace_id,project_id,access_client_id)
 WHERE r.name='writer'`, workspace, f.parent.id, spSource, fmt.Sprintf("candidate-%d", rev), hash, string(body), status, rev)
}

func TestSubprojectAC07Inheritance(t *testing.T) {
	f := newSPExecutionFixture(t)
	p := f.create(t, "versions")
	f.enable(t, p, "writer")
	f.enable(t, p, "reviewer")
	initial := f.state(t, p, "AVAILABLE", 2, 2, "reviewer", "writer")
	writer, reviewer := initial["writer"], initial["reviewer"]
	f.h.assignDefault(t, f.parent, "editor")
	f.state(t, p, "PARTIALLY_AVAILABLE", 2, 2, "editor", "reviewer", "writer")
	f.version(t, 2, "pending_review", object{"name": "writer", "required": false})
	id := f.send(t, p, writer, "accepted-before-removal")
	stale := f.preview(t, p, f.proposal(t, p, "writer", "writer", false))
	f.mutate(t, `UPDATE gateway_registration_candidates SET status='retired'
 WHERE workspace_id=$1 AND project_id=$2 AND access_client_id=$3 AND kind='agent' AND full_name='writer' AND status IN ('approved','enabled','disabled')`, workspace, f.parent.id, spSource)
	f.state(t, p, "PARTIALLY_AVAILABLE", 1, 1, "editor", "reviewer")
	f.reject(t, p, writer, "removed")
	f.finish(t, p, id)
	assertTaskCharge(t, f.h.admin, id, 1, priceMinor, priceCurrency)
	f.mutate(t, `UPDATE gateway_registration_candidates SET status='approved' WHERE workspace_id=$1 AND project_id=$2 AND access_client_id=$3 AND id='candidate-2'`, workspace, f.parent.id, spSource)
	readded := f.state(t, p, "PARTIALLY_AVAILABLE", 1, 1, "editor", "reviewer", "writer")
	if readded["writer"].BindingID != "" {
		t.Fatal("retired assignment revived")
	}
	f.owner.want(t, 409, "POST", spBindingPath+"/apply", stale)
	f.reject(t, p, writer, "removed-and-readded")
	f.enable(t, p, "writer")
	next := f.state(t, p, "PARTIALLY_AVAILABLE", 2, 2, "editor", "reviewer", "writer")["writer"]
	f.reject(t, p, writer, "late-pin")
	f.version(t, 3, "pending_review", object{"name": "writer", "required": false, "preferredAgent": "writer"})
	f.version(t, 4, "approved", object{"name": "writer", "required": true, "requiredSkills": []string{"proofread"}})
	f.reject(t, p, next, "skill-missing")
	// An older approval arriving after revision four cannot bypass its Skill.
	f.mutate(t, `UPDATE gateway_registration_candidates SET status='approved' WHERE workspace_id=$1 AND project_id=$2 AND access_client_id=$3 AND id='candidate-3'`, workspace, f.parent.id, spSource)
	f.reject(t, p, next, "late-approval")
	missing := f.preview(t, p, f.proposal(t, p, "writer", "writer", true))
	wantError(t, f.owner, 409, "invalid_state", "POST", spBindingPath+"/apply", missing)
	f.finish(t, p, f.send(t, p, reviewer, "unaffected"))
	f.checkCounts(t, p, spExecutionCounts{Tasks: 2, Dispatches: 2, Receipts: 2})
}

func spToggle(t *testing.T, admin api, p project, alias string, enabled bool) {
	t.Helper()
	path := projectPath(workspace, p.id)
	if alias != "" {
		path += "/publications/" + alias
	}
	path += "/availability"
	current := readJSON[struct{ Revision int64 }](t, admin.want(t, 200, "GET", path, nil))
	admin.want(t, 200, "PUT", path, object{"enabled": enabled, "revision": current.Revision})
}

func TestSubprojectAC08Availability(t *testing.T) {
	f := newSPExecutionFixture(t)
	p := f.create(t, "states")
	f.state(t, p, "PENDING_CONFIGURATION", 0, 0, "writer", "reviewer")
	f.enable(t, p, "writer")
	rows := f.state(t, p, "PARTIALLY_AVAILABLE", 1, 1, "writer", "reviewer")
	writer := rows["writer"]
	missing := writer
	missing.Name = "reviewer"
	for _, op := range []string{"send", "stream"} {
		wantError(t, f.caller, 409, "agent_not_configured", "POST", spRoot(p)+"/messages:"+op, spMessage(missing, "not-configured-"+op))
	}
	f.enable(t, p, "reviewer")
	f.state(t, p, "AVAILABLE", 2, 2, "writer", "reviewer")
	f.configure(t, p, "reviewer", "reviewer", false)
	f.state(t, p, "PARTIALLY_AVAILABLE", 2, 1, "writer", "reviewer")
	spToggle(t, f.h.admin, f.parent, "", false)
	f.state(t, p, "SUSPENDED", 2, 0, "writer", "reviewer")
	wantError(t, f.caller, 403, "project_suspended", "POST", spRoot(p)+"/messages:send", spMessage(writer, "suspended"))
	spProtocolsDenied(t, p, "writer")
	spToggle(t, f.h.admin, f.parent, "", true)
	restored := f.state(t, p, "PARTIALLY_AVAILABLE", 2, 1, "writer", "reviewer")
	if restored["reviewer"].Enabled || !restored["writer"].Available {
		t.Fatal("parent resume lost child switches")
	}
	spToggle(t, f.owner, p, "", false)
	f.state(t, p, "SUSPENDED", 2, 0, "writer", "reviewer")
	f.reject(t, p, writer, "child-paused")
	spToggle(t, f.owner, p, "", true)
	spToggle(t, f.owner, p, "writer", false)
	f.reject(t, p, writer, "target-disabled")
	spToggle(t, f.owner, p, "writer", true)
	f.checkCounts(t, p, spExecutionCounts{})
	f.finish(t, p, f.send(t, p, writer, "resumed"))
	// A closed session is positive offline evidence. A stale heartbeat alone
	// would be unknown and would not exercise the require-online policy.
	f.mutate(t, `INSERT INTO gateway_node_sessions(node_id,session_id,epoch,protocol_version,client_name,client_version,opened_at,last_seen_at,closed_at)
 VALUES ($1,'closed-session',1,1,'fixture','1',now(),now(),now())`, spWorker(p))
	offline := f.state(t, p, "UNAVAILABLE", 2, 0, "writer", "reviewer")
	expect(t, "explicit disconnect", offline["writer"].Online, "offline")
	wantError(t, f.caller, 409, "runtime_unavailable", "POST", spRoot(p)+"/messages:send", spMessage(writer, "offline"))
	// Archive is SP3. Set both projections as in the quota fixture.
	f.mutate(t, `UPDATE gateway_projects SET status='archived' WHERE workspace_id=$1 AND id=$2`, workspace, p.id)
	f.mutate(t, `UPDATE gateway_subprojects SET archived_at=now(),revision=revision+1 WHERE project_id=$1`, p.id)
	archived := readJSON[struct {
		Status    string
		Available int
	}](t, f.caller.want(t, 200, "GET", spDetail(p), nil))
	expect(t, "archived", archived.Status, "ARCHIVED")
	expect(t, "archived availability", archived.Available, 0)
	f.reject(t, p, writer, "archived")
	f.checkCounts(t, p, spExecutionCounts{Tasks: 1, Dispatches: 1, Receipts: 1})
}

// Exercise the actual A2A and MCP wire formats so a malformed body cannot
// turn a missing authorization check into a passing test.
func spProtocolsDenied(t *testing.T, p project, alias string) {
	t.Helper()
	a := p.consumer
	for _, target := range []string{alias, "team"} {
		r, err := a.request(t.Context(), "POST", p.httpPath(target)+"/message:send", noteMessage("http-"+target))
		if err != nil {
			t.Fatal(err)
		}
		spCheckDenied(t, r)
		rpc := readJSON[struct {
			Error  *struct{ Code int }
			Result any
		}](t, a.want(t, 200, "POST", p.agentPath(target)+"/a2a", object{"jsonrpc": "2.0", "id": 1, "method": "SendMessage", "params": noteMessage("rpc-" + target)}))
		if rpc.Result != nil || rpc.Error == nil || rpc.Error.Code == 0 {
			t.Fatalf("A2A accepted %s", target)
		}
	}
	const version = "2026-07-28"
	meta := object{sdk.MetaKeyProtocolVersion: version, sdk.MetaKeyClientInfo: object{"name": "fixture", "version": "1"}, sdk.MetaKeyClientCapabilities: object{"extensions": object{"io.modelcontextprotocol/tasks": object{}}}}
	body, err := json.Marshal(object{"jsonrpc": "2.0", "id": 2, "method": "tools/call", "params": object{"_meta": meta, "name": alias, "arguments": object{"note_id": "welcome"}}})
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), "POST", a.base+spRoot(p)+"/mcp", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+a.token)
	req.Header.Set("Mcp-Protocol-Version", version)
	req.Header.Set("Mcp-Method", "tools/call")
	req.Header.Set("Mcp-Name", alias)
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Content-Type", "application/json")
	resp, err := a.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var rpc struct {
		Error  *struct{ Code int }
		Result any
	}
	if err := json.NewDecoder(resp.Body).Decode(&rpc); err != nil || rpc.Error == nil || rpc.Error.Code == 0 || rpc.Result != nil || resp.StatusCode >= 500 {
		t.Fatalf("invalid MCP refusal HTTP %d %+v %v", resp.StatusCode, rpc, err)
	}
}

func TestSubprojectAC08RevocationRace(t *testing.T) {
	f := newSPExecutionFixture(t)
	p := f.create(t, "concurrent")
	f.enable(t, p, "writer")
	writer := f.state(t, p, "PARTIALLY_AVAILABLE", 1, 1, "writer", "reviewer")["writer"]
	// Race the same message on two Gateway instances. Both successful
	// responses must identify one accepted task and one eventual charge.
	peer := openHarness(t, f.h.cfg, "", f.hosts...).serviceKey(f.token)
	type outcome struct {
		response
		err error
	}
	start := make(chan struct{})
	done := make(chan outcome, 2)
	for _, caller := range []api{peer, f.caller} {
		go func() {
			<-start
			r, err := caller.request(t.Context(), "POST", spRoot(p)+"/messages:send", spMessage(writer, "concurrent"))
			done <- outcome{r, err}
		}()
	}
	close(start)
	var id string
	for range 2 {
		result := <-done
		if result.err != nil || result.status != 200 {
			t.Fatalf("concurrent send: HTTP %d %v", result.status, result.err)
		}
		got := readJSON[struct{ TaskID string }](t, result.response).TaskID
		if got == "" || id != "" && id != got {
			t.Fatal("concurrent send did not converge")
		}
		id = got
	}
	f.checkCounts(t, p, spExecutionCounts{Tasks: 1, Dispatches: 1})
	// Revoke while the task is running. Stale clients lose both new sends
	// and result access, but the worker must still settle the original task.
	node := f.workers[p.id]
	work := claimFixtureTask(t, node, spWorker(p), id)
	f.checkCounts(t, p, spExecutionCounts{Tasks: 1, Dispatches: 1, Reservations: 1})
	f.h.admin.want(t, 200, "PATCH", workspaceKeys(workspace)+"/"+f.lineage, object{"revision": f.h.admin.revision(t, workspace), "grants": []object{}})
	for _, caller := range []api{peer, f.caller} {
		wantError(t, caller, 404, "project_inaccessible", "GET", spRoot(p)+"/availability", nil)
		caller.want(t, 404, "POST", spRoot(p)+"/messages:send", spMessage(writer, "concurrent"))
		caller.want(t, 404, "POST", spRoot(p)+"/messages:stream", spMessage(writer, "after-revoke"))
	}
	finishFixtureTask(t, node, spWorker(p), work, "succeeded")
	peer.want(t, 404, "GET", p.httpPath("writer")+"/tasks/"+id, nil)
	f.checkCounts(t, p, spExecutionCounts{Tasks: 1, Dispatches: 1, Receipts: 1})
	assertTaskCharge(t, f.h.admin, id, 1, priceMinor, priceCurrency)
}

// The SP3 management endpoint is not needed to force this interleaving.
// Hold the denial uncommitted until PostgreSQL observes the sender waiting
// on this transaction. The sender must re-check the grant after waking.
func TestSubprojectAC08ConcurrentDenial(t *testing.T) {
	f := newSPExecutionFixture(t)
	p := f.create(t, "locked")
	f.enable(t, p, "writer")
	pin := f.state(t, p, "PARTIALLY_AVAILABLE", 1, 1, "writer", "reviewer")["writer"]
	tx, err := f.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var blocker int
	if err = tx.QueryRowContext(t.Context(), `UPDATE gateway_subproject_access SET denied=true,revision=revision+1
 WHERE source_workspace_id=$1 AND access_client_id=$2 AND project_id=$3 RETURNING pg_backend_pid()`, workspace, spSource, p.id).Scan(&blocker); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		r, err := f.caller.request(t.Context(), "POST", spRoot(p)+"/messages:send", spMessage(pin, "in-flight"))
		if err == nil && r.status != 404 {
			err = fmt.Errorf("concurrent denial: HTTP %d", r.status)
		}
		done <- err
	}()
	eventually(t, "sender to block on the grant", func() bool {
		select {
		case err := <-done:
			t.Fatalf("send did not wait for the grant: %v", err)
		default:
		}
		var waiting bool
		if err := f.db.QueryRowContext(t.Context(), `SELECT EXISTS (SELECT FROM pg_stat_activity
 WHERE datname=current_database() AND $1=ANY(pg_blocking_pids(pid)))`, blocker).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		return waiting
	})
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	wantError(t, f.caller, 404, "project_inaccessible", "GET", spDetail(p), nil)
	f.checkCounts(t, p, spExecutionCounts{})
}

func TestSubprojectAC33ProviderOffline(t *testing.T) {
	f := newSPExecutionFixture(t)
	p := f.create(t, "provider-offline")
	f.enable(t, p, "writer")
	f.enable(t, p, "reviewer")
	before := f.state(t, p, "AVAILABLE", 2, 2, "writer", "reviewer")
	f.mutate(t, "UPDATE gateway_providers SET available_until=now()-interval '1 minute' WHERE id=$1", gatewayProviderID)
	offline := f.state(t, p, "UNAVAILABLE", 2, 0, "writer", "reviewer")
	for name, pin := range before {
		a := offline[name]
		if !a.Enabled || a.Available || a.Ready || a.AllowQueue || a.Reason != "dependency_unavailable" || a.BindingID != pin.BindingID || a.BindingRevision != pin.BindingRevision {
			t.Fatalf("unexpected offline state for %s: %+v", name, a)
		}
		for _, op := range []string{"send", "stream"} {
			wantError(t, f.caller, 403, "policy_denied", "POST", spRoot(p)+"/messages:"+op, spMessage(pin, "offline-"+name+"-"+op))
			f.checkCounts(t, p, spExecutionCounts{})
		}
	}
	f.renew(t)
	after := f.state(t, p, "AVAILABLE", 2, 2, "writer", "reviewer")
	for name, pin := range before {
		if a := after[name]; a.BindingID != pin.BindingID || a.BindingRevision != pin.BindingRevision {
			t.Fatalf("binding changed for %s", name)
		}
		f.finish(t, p, f.send(t, p, pin, "restored-"+name))
	}
	f.mutate(t, "UPDATE gateway_provider_grants SET enabled=false WHERE workspace_id=$1 AND provider_id=$2", workspace, gatewayProviderID)
	revoked := f.state(t, p, "PENDING_CONFIGURATION", 2, 0, "writer", "reviewer")
	for name, a := range revoked {
		if a.Enabled || a.Reason != "agent_not_configured" {
			t.Fatalf("revoked grant still configured for %s", name)
		}
	}
}
