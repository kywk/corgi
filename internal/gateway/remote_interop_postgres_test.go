package gateway

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2aclient"
	"github.com/a2aproject/a2a-go/v2/a2asrv"
	"github.com/whippet/corgi/internal/testdb"
)

// AUTH_REQUIRED can only be continued by a delegated principal.
func remoteInteropToken(t *testing.T, cfg *Config, now time.Time) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	encode := base64.RawURLEncoding.EncodeToString
	cfg.OAuth = &OAuthConfig{Issuer: "https://idp.example", Audience: "gateway", JWKS: json.RawMessage(`{"keys":[{"kid":"test","kty":"RSA","e":"AQAB","n":"` + encode(key.N.Bytes()) + `"}]}`)}
	claims, err := json.Marshal(map[string]any{"iss": cfg.OAuth.Issuer, "aud": cfg.OAuth.Audience, "sub": "alice", "client_id": "product", "grant_type": "authorization_code", "jti": "at15", "iat": now.Unix() - 1, "exp": now.Add(5 * time.Minute).Unix(), "scope": "discover invoke read resume cancel"})
	if err != nil {
		t.Fatal(err)
	}
	input := encode([]byte(`{"kid":"test","typ":"at+jwt","alg":"RS256"}`)) + "." + encode(claims)
	digest := sha256.Sum256([]byte(input))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return input + "." + encode(sig)
}

func publishRemoteInterop(t *testing.T, f fixture, up *httptest.Server) {
	t.Helper()
	s := Scope{WorkspaceID: "team", ProjectID: fixtureWork}
	f.project(s.WorkspaceID, basicPolicy(), basicPolicy(), s.ProjectID)
	project := releaseProjectPath(s)
	c := aliasTestContract()
	c.Capabilities["multi_turn"], c.Capabilities["input_required"] = true, true
	ids := []string{"primary", "backup"}
	settings := workbenchPublicationSettings{
		DirectAgentIDs: []string{}, Agents: map[string]workbenchAgentPin{},
		Groups:  map[string]workbenchGroup{"pool": {AllowFailover: true, WorkbenchGroupRoute: WorkbenchGroupRoute{"ordered", ids}}},
		Aliases: []publicationBinding{{WorkbenchTarget{"group", "pool"}, "work", "work", c}},
	}
	for _, id := range ids {
		base := up.URL + "/" + id
		card := base + "/card"
		f.app.remoteConfig[card] = RemoteTarget{Client: up.Client(), ConnectionMode: "direct", AllowedEndpoints: []string{base}, CostPolicyID: "basic", Pricing: AgentPricing{Kind: "fixed", Currency: "USD", AmountMinor: 5}}
		path := companyAgentCatalogPath + "/" + id
		f.releaseWant(201, "POST", companyAgentCatalogPath, policyTestAuthor, map[string]any{"kind": "remote", "id": id, "name": id, "enabled": true, "capability": "work", "remote": remoteSettings{CardURL: card, ConnectionMode: "direct", Timeout: 30, CostPolicyID: "basic"}})
		f.releaseWant(202, "POST", path+"/sync", policyTestAuthor, nil)
		detail := unpack[struct {
			Remote struct{ Candidate struct{ Digest string } }
		}](t, f.releaseWant(200, "GET", path, policyTestAuthor, nil))
		f.releaseWant(200, "POST", path+"/approve", policyTestReviewer, map[string]any{"contract": c, "expected_revision": 1, "digest": detail.Remote.Candidate.Digest, "reason": "checked"})
		f.releaseWant(200, "PUT", "/admin/workspaces/team/agent-grants/"+id, policyTestAuthor, map[string]any{"expected_revision": 0, "enabled": true, "reason": "approved"})
		pin := unpack[WorkspaceAgentAssignment](t, f.releaseWant(200, "PUT", project+"/agents/"+id, policyTestAuthor, map[string]int{"remote_revision": 1}))
		settings.Agents[id] = workbenchAgentPin{AssignmentRevision: pin.Revision, RemoteRevision: pin.RemoteRevision, Contract: &c}
	}
	path := pw07PublicationPath(s)
	draft := unpack[ReleaseDraft](t, f.releaseWant(201, "POST", path+"/drafts", policyTestAuthor, releaseBody(0, "publish", settings)))
	pw07Publish(t, f, draft, path, policyTestAuthor, policyTestReviewer)
	f.want(200, "PUT", project+"/consumers/app", f.workspaceAdmin(s.WorkspaceID), "", consumerGrant{Enabled: true, Actions: []string{"discover", "invoke", "read", "resume", "cancel"}, Targets: []string{"work"}, Issuer: f.config.OAuth.Issuer, ClientID: "product"})
}

func TestPostgresRemoteInteropAT15(t *testing.T) {
	f := newPostgresFixture(t)
	now := time.Now().UTC().Truncate(time.Second)
	token := remoteInteropToken(t, &f.config, now)
	f.config.PublicBaseURL = "https://gateway.example"
	f.config.Artifacts = &ArtifactConfig{Backend: "local", LocalDir: t.TempDir()}
	var clock atomic.Int64
	clock.Store(now.Unix())
	admin := releaseTestAdmin(map[string][]RoleAssignment{policyTestAuthor: {{Role: workbenchSuperadmin}}, policyTestReviewer: {{Role: workbenchSuperadmin}}})
	f, g := startConsumerLineageFixture(f, admin, func() time.Time { return time.Unix(clock.Load(), 0) })
	// Install routes after startup so only explicit dispatch steps consume the queue.
	g.remoteConfig = RemoteConfig{}
	mux := http.NewServeMux()
	up := httptest.NewTLSServer(mux)
	t.Cleanup(up.Close)
	for _, id := range []string{"primary", "backup"} {
		mux.Handle("GET /"+id+"/card", a2asrv.NewStaticAgentCardHandler(&a2a.AgentCard{Name: id, Version: "1", SupportedInterfaces: []*a2a.AgentInterface{a2a.NewAgentInterface(up.URL+"/"+id, a2a.TransportProtocolHTTPJSON)}}))
	}
	const send = "POST /primary/message:send"
	const working = `{"id":"job","contextId":"thread","status":{"state":"TASK_STATE_WORKING"}}`
	script := []struct{ route, text, response string }{
		{send, "finish", ""},
		{"GET /primary/tasks", "", `{"tasks":[{"id":"done","contextId":"receipt","history":[{"role":"ROLE_USER","messageId":%q}]}]}`},
		{"GET /primary/tasks/done", "", `{"id":"done","contextId":"receipt","status":{"state":"TASK_STATE_COMPLETED"},"artifacts":[{"artifactId":"result","parts":[{"data":{"result":"ok"}}]}]}`},
		{send, "start", `{"task":{"id":"job","contextId":"thread","status":{"state":"TASK_STATE_INPUT_REQUIRED"}}}`},
		{send, "more", `{"task":{"id":"job","contextId":"thread","status":{"state":"TASK_STATE_AUTH_REQUIRED"}}}`},
		{send, "approved", `{"task":` + working + `}`},
		{"POST /primary/tasks/job:cancel", "", working},
		{"GET /primary/tasks/job", "", `{"id":"job","contextId":"thread","status":{"state":"TASK_STATE_CANCELED"}}`},
	}
	var mu sync.Mutex
	var firstID string
	seen := map[string]bool{}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		route := r.Method + " " + r.URL.Path
		if len(script) == 0 || route != script[0].route || r.Header.Get("Authorization") != "" {
			t.Errorf("unexpected upstream request or forwarded bearer: %s", route)
			http.Error(w, "unexpected request", 400)
			return
		}
		call := script[0]
		script = script[1:]
		if route == send {
			var req a2a.SendMessageRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Message == nil || len(req.Message.Parts) != 1 {
				t.Errorf("invalid upstream message: %v", err)
				return
			}
			m := req.Message
			data, _ := m.Parts[0].Data().(map[string]any)
			if m.ID == "" || seen[m.ID] || data["text"] != call.text {
				t.Errorf("duplicate or incorrect message %q, want %s", m.ID, call.text)
			}
			seen[m.ID] = true
			if call.text == "more" || call.text == "approved" {
				if m.TaskID != "job" || m.ContextID != "thread" {
					t.Errorf("wrong continuation: %s %s", m.TaskID, m.ContextID)
				}
			} else if m.TaskID != "" || m.ContextID != "" {
				t.Error("downstream IDs forwarded to upstream")
			}
			if call.response == "" {
				firstID = m.ID
				panic(http.ErrAbortHandler) // Accepted, but lose the response before sending headers.
			}
		}
		w.Header().Set("Content-Type", "application/a2a+json")
		if route == "GET /primary/tasks" {
			fmt.Fprintf(w, call.response, firstID)
			return
		}
		fmt.Fprint(w, call.response)
	})
	publishRemoteInterop(t, f, up)
	approvedBinding(t, g, testdb.BindingTarget{WorkspaceID: "team", ProjectID: fixtureWork, ConsumerID: "app", Alias: "work"})
	ctx := a2aclient.AttachServiceParams(t.Context(), a2aclient.ServiceParams{"Authorization": {"Bearer " + token}})
	endpoint := a2a.NewAgentInterface(f.base+"/v1/projects/"+fixtureWork+"/agents/work/http", a2a.TransportProtocolHTTPJSON)
	client, err := a2aclient.NewFromEndpoints(ctx, []*a2a.AgentInterface{endpoint}, a2aclient.WithRESTTransport(http.DefaultClient))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Destroy()
	submit := func(prev *a2a.Task, text string) *a2a.Task {
		t.Helper()
		m := a2a.NewMessage(a2a.MessageRoleUser, a2a.NewDataPart(map[string]string{"text": text}))
		if prev != nil {
			m.TaskID, m.ContextID = prev.ID, prev.ContextID
		}
		result, err := client.SendMessage(ctx, &a2a.SendMessageRequest{Message: m, Config: &a2a.SendMessageConfig{ReturnImmediately: true}})
		task, ok := result.(*a2a.Task)
		if err != nil || !ok || task.Status.State != a2a.TaskStateSubmitted || prev != nil && (task.ID != prev.ID || task.ContextID != prev.ContextID) {
			t.Fatalf("submit %s: %+v %v", text, result, err)
		}
		return task
	}
	step := func(task *a2a.Task, want a2a.TaskState) *a2a.Task {
		t.Helper()
		clock.Add(6)
		if worked, err := g.dispatchRemote(t.Context(), a2aTransport{}); err != nil || !worked {
			t.Fatalf("dispatch to %s: %v %v", want, worked, err)
		}
		got, err := client.GetTask(ctx, &a2a.GetTaskRequest{ID: task.ID})
		if err != nil || got.Status.State != want || got.ContextID != task.ContextID {
			t.Fatalf("want %s: %+v %v", want, got, err)
		}
		return got
	}
	done := submit(nil, "finish")
	step(done, a2a.TaskStateWorking)
	var pending bool
	if err := g.db.QueryRow(`SELECT t.reconciliation_pending AND d.delivery_state='unknown' AND c.state='reserved' FROM gateway_tasks t JOIN gateway_remote_attempts d USING(attempt_id) JOIN gateway_remote_costs c USING(attempt_id) WHERE t.id=$1`, done.ID).Scan(&pending); err != nil || !pending {
		t.Fatalf("lost receipt: %v %v", pending, err)
	}
	result := step(done, a2a.TaskStateCompleted)
	if len(result.Artifacts) != 1 || len(result.Artifacts[0].Parts) != 1 {
		t.Fatalf("missing reconciled result: %+v", result)
	}
	if data, ok := result.Artifacts[0].Parts[0].Data().(map[string]any); !ok || data["result"] != "ok" {
		t.Fatalf("unexpected result: %v", data)
	}
	job := submit(nil, "start")
	step(job, a2a.TaskStateInputRequired)
	step(submit(job, "more"), a2a.TaskStateAuthRequired)
	step(submit(job, "approved"), a2a.TaskStateWorking)
	cancel, err := client.CancelTask(ctx, &a2a.CancelTaskRequest{ID: job.ID})
	if err != nil || cancel.Status.State != a2a.TaskStateWorking {
		t.Fatalf("premature cancellation: %+v %v", cancel, err)
	}
	step(job, a2a.TaskStateWorking)
	step(job, a2a.TaskStateCanceled)
	clock.Add(6)
	if worked, err := g.dispatchRemote(t.Context(), a2aTransport{}); err != nil || worked {
		t.Fatalf("terminal replay: %v %v", worked, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(script) != 0 {
		t.Fatalf("missing upstream calls: %v", script)
	}
	for _, tc := range []struct {
		id                    a2a.TaskID
		remote, thread, state string
		charge                int
	}{{done.ID, "done", "receipt", "settled", 5}, {job.ID, "job", "thread", "released", 0}} {
		var ok bool
		err := g.db.QueryRow(`SELECT t.agent_id='primary' AND NOT t.reconciliation_pending AND d.remote_task_id=$2 AND d.remote_context_id=$3
 AND c.state=$4 AND (SELECT count(*) FROM gateway_attempts WHERE task_id=t.id)=1
 AND (SELECT count(*) FROM gateway_remote_costs WHERE task_id=t.id)=1
 AND (SELECT coalesce(sum(amount_minor),0) FROM gateway_task_charges WHERE task_id=t.id)=$5
 FROM gateway_tasks t JOIN gateway_remote_attempts d USING(attempt_id) JOIN gateway_remote_costs c USING(attempt_id) WHERE t.id=$1`, tc.id, tc.remote, tc.thread, tc.state, tc.charge).Scan(&ok)
		if err != nil || !ok {
			t.Fatalf("association or settlement for %s: %v %v", tc.id, ok, err)
		}
	}
}
