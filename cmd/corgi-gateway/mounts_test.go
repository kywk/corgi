package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"iter"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	sdk "github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2asrv"
	"github.com/coder/websocket"
	"github.com/whippet/corgi/internal/catalog"
	"github.com/whippet/corgi/internal/dataplane/a2a"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/mount"
	"github.com/whippet/corgi/internal/platform/config"
	"github.com/whippet/corgi/internal/platform/crypto"
	"github.com/whippet/corgi/internal/platform/database"
	"github.com/whippet/corgi/internal/platform/httpkit"
	"github.com/whippet/corgi/internal/scheduler/dispatch"
	"github.com/whippet/corgi/internal/scheduler/outbound"
	"github.com/whippet/corgi/internal/testdb"
)

const (
	projectID    = "prj_11111111-1111-4111-8111-111111111111"
	mountProject = "/v1/admin/workspaces/w/projects/" + projectID
	rulesText    = "RULES-TEXT 只回答公司政策"
	skillText    = "SKILL-TEXT 摘要三點"
)

// mountFixture runs the Gateway as main wires it.
type mountFixture struct {
	t                *testing.T
	g                gateway
	srv              *httptest.Server
	author, reviewer console
	apiKey           string
	sql              *queryLog
}

func newMountFixture(t *testing.T) *mountFixture {
	t.Helper()
	ctx, stop := context.WithCancel(t.Context())
	statements := &queryLog{}
	db, err := database.Open(ctx, testdb.New(t), statements.attach)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(err)
	t.Cleanup(db.Close)
	secret := []byte("12345678901234567890123456789012")
	keys, err := crypto.NewKeyRing(1, map[int][]byte{1: secret})
	must(err)
	allow, err := httpkit.ParseUpstreamAllowlist("127.0.0.1")
	must(err)
	srv := httptest.NewUnstartedServer(nil)
	cfg := config.Config{
		HTTP: config.HTTP{PublicURL: "http://" + srv.Listener.Addr().String()}, Tasks: config.Tasks{Timeout: time.Hour},
		EncryptionKey: secret, EncryptionKeys: keys, SigningSeed: secret, KeyID: "k1", UpstreamAllowlist: allow, SubprojectCreators: []string{"ac_client"},
	}
	var closers []func()
	g, _, err := buildGatewayStores(ctx, cfg, db, openTestRedis(t), &closers)
	must(err)
	done := make(chan error, 1)
	go func() { done <- g.hub.Run(ctx) }()
	h, err := g.handler(config.All)
	must(err)
	srv.Config.Handler = checked(t, h)
	srv.Start()
	t.Cleanup(func() { srv.Close(); stop(); <-done })

	f := &mountFixture{t: t, g: g, srv: srv, sql: statements}
	must(g.ids.PutWorkspace(ctx, identity.Workspace{ID: "w", Name: "W", Enabled: true}))
	must(g.catalog.CreateProject(ctx, catalog.Project{Scope: catalog.Scope{WorkspaceID: "w", ProjectID: projectID}, Slug: "proj", Name: "P", Enabled: true}))
	must(g.ids.PutClient(ctx, identity.AccessClient{WorkspaceID: "w", ClientID: "ac_client", Name: "C", Enabled: true}))
	must(g.ids.ReplaceGrants(ctx, identity.ClientRef{WorkspaceID: "w", ClientID: "ac_client"}, []string{projectID}))
	f.apiKey, err = g.ids.IssueKey(ctx, identity.APIKey{ClientRef: identity.ClientRef{WorkspaceID: "w", ClientID: "ac_client"}, KeyID: "key", Projects: []string{projectID}})
	must(err)
	f.author, f.reviewer = f.signIn("author"), f.signIn("reviewer")
	return f
}

func (f *mountFixture) signIn(id string) console {
	f.t.Helper()
	for _, err := range []error{
		f.g.ids.CreateAdmin(f.t.Context(), identity.AdminUser{ID: id, Login: id, Enabled: true}),
		f.g.ids.SetRole(f.t.Context(), id, identity.Assignment{Scope: identity.Scope{WorkspaceID: "w"}, Role: "workspace admin"}),
	} {
		if err != nil {
			f.t.Fatal(err)
		}
	}
	sess, token, err := f.g.ids.StartSession(f.t.Context(), id)
	if err != nil {
		f.t.Fatal(err)
	}
	return console{t: f.t, srv: f.srv, origin: f.g.public, csrf: sess.CSRF, ck: &http.Cookie{Name: identity.SessionCookie, Value: token, Path: "/v1/admin"}}
}

// resource publishes version 1 and returns the ID.
func (f *mountFixture) resource(kind, slug, text string) string {
	f.t.Helper()
	body, _ := json.Marshal(map[string]any{"kind": kind, "idempotencyKey": slug, "changeReasonCode": "new", "settings": map[string]any{
		"slug": slug, "name": slug, "description": "", "contentFormat": "text/plain", "textBody": text, "requiredTools": []string{},
	}})
	id := f.author.call("POST", mountProject+"/agent-resources", string(body), 201)["resource"].(map[string]any)["resourceId"].(string)
	f.author.call("POST", mountProject+"/agent-resources/"+id+"/publish", `{"expectedDraftVersion":1,"idempotencyKey":"publish"}`, 200)
	return id
}

func mounts(ids ...string) string {
	items := make([]string, len(ids))
	for i, id := range ids {
		items[i] = `{"resourceId":"` + id + `","revision":1}`
	}
	return `"resources":[` + strings.Join(items, ",") + `]`
}

func (f *mountFixture) agent(body string) string {
	f.t.Helper()
	return f.author.call("POST", mountProject+"/upstream-agents", body, 201)["id"].(string)
}

func (f *mountFixture) publish(kind, id string) {
	f.t.Helper()
	made := f.author.call("POST", mountProject+"/reviews", `{"targetType":"`+kind+`","targetId":"`+id+`","revision":1,"action":"publish","reason":"go"}`, 201)
	f.reviewer.call("POST", mountProject+"/reviews/"+made["reviewId"].(string)+"/approve", `{"reason":"ok"}`, 200)
}

func (f *mountFixture) consumer(method, path, body string, want int) []byte {
	f.t.Helper()
	return f.consumerWith(method, path, body, a2a.ResourcesURI, want)
}

func (f *mountFixture) consumerWith(method, path, body, extensions string, want int) []byte {
	f.t.Helper()
	req, err := http.NewRequestWithContext(f.t.Context(), method, f.srv.URL+"/v1/projects/"+path, strings.NewReader(body))
	if err != nil {
		f.t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+f.apiKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", "once")
	req.Header.Set("A2A-Extensions", extensions)
	resp, err := f.srv.Client().Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != want {
		f.t.Fatalf("%s %s got %d want %d: %s %v", method, path, resp.StatusCode, want, out, err)
	}
	if strings.Contains(string(out), "RULES-TEXT") || strings.Contains(string(out), "SKILL-TEXT") {
		f.t.Fatalf("a consumer received resource content: %s", out)
	}
	return out
}

type mountedTask struct {
	ID, ContextID string
	Status        struct{ State string }
	Metadata      map[string]a2a.Resources
}

func (f *mountFixture) send(project, alias, extra string, want int) mountedTask {
	f.t.Helper()
	var out struct{ Task mountedTask }
	raw := f.consumer("POST", project+"/agents/"+alias+"/http/v1/message:send", `{"configuration":{"returnImmediately":true},"message":{"messageId":"`+fmt.Sprint(time.Now().UnixNano())+`","role":"ROLE_USER","parts":[{"data":{"q":1}}]`+extra+`}}`, want)
	if want == 200 && json.Unmarshal(raw, &out) != nil {
		f.t.Fatalf("task: %s", raw)
	}
	return out.Task
}

func (f *mountFixture) task(project, alias, id string) mountedTask {
	f.t.Helper()
	var out mountedTask
	if raw := f.consumer("GET", project+"/agents/"+alias+"/http/v1/tasks/"+id, "", 200); json.Unmarshal(raw, &out) != nil {
		f.t.Fatalf("task: %s", raw)
	}
	return out
}

// used renders the resources of a task as "slug@revision" plus "+" when confirmed.
func (t mountedTask) used() string {
	var out []string
	r := t.Metadata[a2a.ResourcesURI]
	for _, list := range [][]a2a.Revision{r.Harnesses, r.Skills} {
		for _, v := range list {
			mark := ""
			if v.Confirmed {
				mark = "+"
			}
			out = append(out, fmt.Sprint(v.Slug, "@", v.Revision, mark))
		}
	}
	return strings.Join(out, " ")
}

// worker is a raw outbound Agent. Reads skip acknowledgements.
type worker struct {
	f  *mountFixture
	ws *websocket.Conn
}

func (f *mountFixture) connect(agentID, role string) worker {
	f.t.Helper()
	token := f.author.call("POST", mountProject+"/upstream-agents/"+agentID+"/credentials", `{}`, 201)["token"].(string)
	ws, _, err := websocket.Dial(f.t.Context(), "ws"+strings.TrimPrefix(f.srv.URL, "http")+"/v1/upstream/outbound/connect", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + token}}})
	if err != nil {
		f.t.Fatal(err)
	}
	ws.SetReadLimit(1 << 20)
	f.t.Cleanup(func() { _ = ws.CloseNow() })
	w := worker{f, ws}
	w.write(outbound.FrameRegister, "register", map[string]any{"name": agentID, "version": "1", "capabilities": map[string]any{"extensions": []any{
		map[string]any{"uri": outbound.AgentRuntimeExtURI, "params": map[string]any{"role": role, "maxSlots": 4, "availableSlots": 4}}}}})
	return w
}

func (w worker) write(kind, id string, payload any) {
	w.f.t.Helper()
	raw, _ := json.Marshal(payload)
	frame, _ := json.Marshal(outbound.Frame{FrameType: kind, CorrelationID: id, Payload: raw})
	if err := w.ws.Write(w.f.t.Context(), websocket.MessageText, frame); err != nil {
		w.f.t.Fatal(err)
	}
}

func (w worker) read(kind string) outbound.Frame {
	w.f.t.Helper()
	ctx, cancel := context.WithTimeout(w.f.t.Context(), 10*time.Second)
	defer cancel()
	for {
		_, raw, err := w.ws.Read(ctx)
		var frame outbound.Frame
		if err != nil || json.Unmarshal(raw, &frame) != nil || frame.FrameType == outbound.FrameError {
			w.f.t.Fatalf("waiting for %s: %s %v", kind, raw, err)
		}
		if frame.FrameType == kind {
			return frame
		}
	}
}

// request returns the next assignment and the checked resources in it.
func (w worker) request() (outbound.A2ARequestPayload, []mount.Resource) {
	w.f.t.Helper()
	var p outbound.A2ARequestPayload
	if err := json.Unmarshal(w.read(outbound.FrameA2ARequest).Payload, &p); err != nil {
		w.f.t.Fatal(err)
	}
	list, err := mount.Resources(p.Message.Metadata)
	if err != nil {
		w.f.t.Fatal(err)
	}
	return p, list
}

func (w worker) event(p outbound.A2ARequestPayload, state string, metadata map[string]any) {
	w.f.t.Helper()
	w.write(outbound.FrameA2AEvent, p.AttemptID, outbound.A2AEventPayload{TaskID: p.TaskID, AttemptID: p.AttemptID, Status: &outbound.EventStatus{State: state}, Output: json.RawMessage(`{"ok":true}`), Metadata: metadata})
	w.read(outbound.FrameAck)
}

// delegate asks for a child task on the target Agent.
func (w worker) delegate(parent, target string) {
	w.f.t.Helper()
	w.write(outbound.FrameA2ARequest, "to-"+target, outbound.A2ARequestPayload{Operation: "send", ParentTaskID: parent, Input: json.RawMessage(`{}`),
		Metadata: map[string]any{dispatch.ManagerDispatchExtURI: map[string]any{"parentTaskId": parent, "targetAgentId": target}}})
}

func (w worker) child() string {
	w.f.t.Helper()
	var out dispatch.DispatchResponse
	if err := json.Unmarshal(w.read(outbound.FrameA2AResponse).Payload, &out); err != nil || out.Status != "completed" {
		w.f.t.Fatalf("delegation = %+v, %v", out, err)
	}
	return out.ChildTaskID
}

func texts(list []mount.Resource) string {
	var out []string
	for _, r := range list {
		out = append(out, r.Text)
	}
	return strings.Join(out, "|")
}

func TestOutboundMounts(t *testing.T) {
	f := newMountFixture(t)
	rules, skill := f.resource("harness", "rules", rulesText), f.resource("skill", "summary", skillText)
	node := f.agent(`{"alias":"node","name":"N","connectionMode":"outbound","role":"worker",` + mounts(rules, skill) + `}`)
	f.publish("upstreamAgent", node)
	w := f.connect(node, "worker")

	first := f.send(projectID, "node", "", 200)
	p, got := w.request()
	if texts(got) != rulesText+"|"+skillText || got[0].Kind != "harness" || got[0].Slug != "rules" {
		t.Fatalf("resources = %+v", got)
	}
	if used := f.task(projectID, "node", first.ID).used(); used != "rules@1 summary@1" {
		t.Fatalf("before the report: %q", used)
	}
	wrong := mount.Loading(got)
	wrong[1].SHA256 = strings.Repeat("0", 64)
	w.event(p, "working", mount.Report(nil, wrong))
	if used := f.task(projectID, "node", first.ID).used(); used != "rules@1+ summary@1" {
		t.Fatalf("after a report with one wrong digest: %q", used)
	}

	// Every attempt has its own record, so the answer to a question starts over.
	w.event(p, "input-required", nil)
	f.send(projectID, "node", `,"taskId":"`+first.ID+`","contextId":"`+first.ContextID+`"`, 200)
	again, got := w.request()
	if again.AttemptID == p.AttemptID || texts(got) != rulesText+"|"+skillText {
		t.Fatalf("second attempt = %+v", got)
	}
	if used := f.task(projectID, "node", first.ID).used(); used != "rules@1 summary@1" {
		t.Fatalf("second attempt: %q", used)
	}
	w.event(again, "completed", mount.Report(nil, mount.Loading(got)))
	done := f.task(projectID, "node", first.ID)
	if done.used() != "rules@1+ summary@1+" || done.Status.State != "TASK_STATE_COMPLETED" {
		t.Fatalf("finished = %+v", done)
	}

	detail := f.author.call("GET", mountProject+"/upstream-agents/"+node, "", 200)["resources"].([]any)
	if m := detail[1].(map[string]any); len(detail) != 2 || m["lastAssignedAt"] == nil || m["lastConfirmedAt"] == nil || m["status"] != "published" {
		t.Fatalf("detail = %+v", detail)
	}
	if list := string(f.consumer("GET", projectID+"/agents", "", 200)); !strings.Contains(list, `{"kind":"harness","slug":"rules","name":"rules","revision":1}`) {
		t.Fatalf("directory = %s", list)
	}

	// A child project uses the publication and the resources of its parent.
	var child struct{ ID string }
	_ = json.Unmarshal(f.consumer("POST", projectID+"/subprojects", `{"externalProjectId":"ext","name":"Child"}`, 201), &child)
	inChild := f.send(child.ID, "node", "", 200)
	if p, got = w.request(); texts(got) != rulesText+"|"+skillText {
		t.Fatalf("child project = %+v", got)
	}
	w.event(p, "completed", nil) // Reporting is optional.
	if done = f.task(child.ID, "node", inChild.ID); done.used() != "rules@1 summary@1" || done.Status.State != "TASK_STATE_COMPLETED" {
		t.Fatalf("child task = %+v", done)
	}
}

func TestRevokedMountStopsNewExecutions(t *testing.T) {
	f := newMountFixture(t)
	rules := f.resource("harness", "rules", rulesText)
	bad := f.agent(`{"alias":"bad","name":"Bad","connectionMode":"outbound","role":"worker",` + mounts(rules) + `}`)
	good := f.agent(`{"alias":"good","name":"Good","connectionMode":"outbound","role":"worker"}`)
	f.publish("upstreamAgent", bad)
	group := f.author.call("POST", mountProject+"/groups", `{"alias":"team","name":"Team","agentIds":["`+bad+`","`+good+`"]}`, 201)["id"].(string)
	f.publish("group", group)

	running := f.connect(bad, "worker")
	first := f.send(projectID, "bad", "", 200)
	p, _ := running.request()
	_ = running.ws.CloseNow()
	queued := f.send(projectID, "bad", "", 200)
	f.author.call("POST", mountProject+"/agent-resources/"+rules+"/versions/1/revoke", `{"changeReasonCode":"leak","idempotencyKey":"r"}`, 200)

	f.send(projectID, "bad", "", 403)
	back := f.connect(bad, "worker")
	back.read(outbound.FrameAck)
	f.send(projectID, "team", "", 200)
	if _, got := f.connect(good, "worker").request(); len(got) != 0 {
		t.Fatalf("the other member received %+v", got)
	}
	time.Sleep(200 * time.Millisecond) // Give a wrong dispatch the time to happen.
	if state := f.task(projectID, "bad", queued.ID).Status.State; state != "TASK_STATE_SUBMITTED" {
		t.Fatalf("a queued task is %s", state)
	}
	if state := f.task(projectID, "bad", first.ID).Status.State; state != "TASK_STATE_WORKING" || p.TaskID != first.ID {
		t.Fatalf("the running task is %s", state)
	}
}

func TestDelegatedMounts(t *testing.T) {
	f := newMountFixture(t)
	rules, skill := f.resource("harness", "rules", rulesText), f.resource("skill", "summary", skillText)
	up := newMountUpstream(t)
	boss := f.agent(`{"alias":"boss","name":"B","connectionMode":"outbound","role":"manager",` + mounts(rules) + `}`)
	node := f.agent(`{"alias":"node","name":"N","connectionMode":"outbound","role":"worker",` + mounts(skill) + `}`)
	remote := f.agent(`{"alias":"remote","name":"R","connectionMode":"direct","role":"worker","cardUrl":"` + up.URL + `/card",` + mounts(skill) + `}`)
	for _, id := range []string{boss, node, remote} {
		f.publish("upstreamAgent", id)
	}
	manager, w := f.connect(boss, "manager"), f.connect(node, "worker")
	w.read(outbound.FrameAck)
	f.send(projectID, "boss", "", 200)
	p, got := manager.request()
	if texts(got) != rulesText {
		t.Fatalf("the manager received %+v", got)
	}
	delegate, child := func(target string) { t.Helper(); manager.delegate(p.TaskID, target) }, manager.child
	delegate(node)
	work, got := w.request()
	if texts(got) != skillText {
		t.Fatalf("the worker received %+v", got)
	}
	w.event(work, "completed", mount.Report(nil, mount.Loading(got)))
	if used := f.task(projectID, "node", child()).used(); used != "summary@1+" {
		t.Fatalf("outbound child: %q", used)
	}
	delegate(remote)
	if used := f.task(projectID, "remote", child()).used(); used != "summary@1+" || texts(up.received()) != skillText {
		t.Fatalf("direct child: %q, sent %+v", used, up.received())
	}
	f.author.call("POST", mountProject+"/agent-resources/"+skill+"/versions/1/revoke", `{"changeReasonCode":"leak","idempotencyKey":"r"}`, 200)
	for _, target := range []string{node, remote} {
		delegate(target)
		if _, raw, err := manager.ws.Read(t.Context()); err != nil || !strings.Contains(string(raw), dispatch.ErrNoWorkerAvailable.Error()) {
			t.Fatalf("delegation to a revoked worker: %s %v", raw, err)
		}
	}
}

// mountUpstream confirms what it receives and, like many servers, returns the
// message in the history of its task.
type mountUpstream struct {
	*httptest.Server
	a2asrv.RequestHandler
	handler a2asrv.RequestHandler
	mu      sync.Mutex
	got     []mount.Resource
	ask     bool
}

func newMountUpstream(t *testing.T) *mountUpstream {
	u := &mountUpstream{}
	u.handler = u
	u.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/card" {
			_, _ = fmt.Fprintf(w, `{"name":"R","version":"1","capabilities":{"streaming":true,"extensions":[{"uri":%q}]},"supportedInterfaces":[{"url":%q,"protocolBinding":"HTTP+JSON","protocolVersion":"1.0"}]}`, mount.URI, u.URL)
			return
		}
		a2asrv.NewRESTHandler(u.handler).ServeHTTP(w, r)
	}))
	t.Cleanup(u.Close)
	return u
}

func (u *mountUpstream) received() []mount.Resource {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.got
}

func (u *mountUpstream) SendMessage(_ context.Context, r *sdk.SendMessageRequest) (sdk.SendMessageResult, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	var err error
	if u.got, err = mount.Resources(r.Message.Metadata); err != nil {
		return nil, err
	}
	state := sdk.TaskStateCompleted
	if u.ask {
		state, u.ask = sdk.TaskStateInputRequired, false
	}
	return &sdk.Task{ID: "up", ContextID: "up-context", Status: sdk.TaskStatus{State: state}, History: []*sdk.Message{r.Message},
		Artifacts: []*sdk.Artifact{{ID: "a", Parts: sdk.ContentParts{sdk.NewDataPart(map[string]any{"ok": true})}}},
		Metadata:  mount.Report(nil, mount.Loading(u.got))}, nil
}

func (u *mountUpstream) SendStreamingMessage(ctx context.Context, r *sdk.SendMessageRequest) iter.Seq2[sdk.Event, error] {
	return func(yield func(sdk.Event, error) bool) {
		res, err := u.SendMessage(ctx, r)
		if err != nil {
			yield(nil, err)
			return
		}
		task := res.(*sdk.Task)
		start := *task
		start.Status.State, start.Artifacts = sdk.TaskStateWorking, nil
		// The report comes with an early event, the result with the last one.
		if yield(&start, nil) {
			yield(&sdk.TaskStatusUpdateEvent{TaskID: "up", ContextID: "up-context", Status: sdk.TaskStatus{State: sdk.TaskStateCompleted, Message: r.Message}}, nil)
		}
	}
}

func TestDirectMounts(t *testing.T) {
	f := newMountFixture(t)
	rules := f.resource("harness", "rules", rulesText)
	up := newMountUpstream(t)
	remote := f.agent(`{"alias":"remote","name":"R","connectionMode":"direct","role":"worker","cardUrl":"` + up.URL + `/card",` + mounts(rules) + `}`)
	f.publish("upstreamAgent", remote)

	if task := f.send(projectID, "remote", "", 200); task.used() != "rules@1+" || texts(up.received()) != rulesText {
		t.Fatalf("task = %+v, sent %+v", task, up.received())
	}
	stream := string(f.consumer("POST", projectID+"/agents/remote/http/v1/message:stream", `{"message":{"messageId":"stream","role":"ROLE_USER","parts":[{"data":{}}]}}`, 200))
	if !strings.Contains(stream, "TASK_STATE_COMPLETED") || !strings.Contains(stream, `"confirmed":true`) || strings.Contains(stream, mount.URI) {
		t.Fatalf("stream = %s", stream)
	}

	up.ask = true
	first := f.send(projectID, "remote", "", 200)
	if first.Status.State != "TASK_STATE_INPUT_REQUIRED" {
		t.Fatalf("task = %+v", first)
	}
	reply := `,"taskId":"` + first.ID + `","contextId":"` + first.ContextID + `"`
	up.got = nil
	if task := f.send(projectID, "remote", reply, 200); task.used() != "rules@1+" || texts(up.received()) != rulesText {
		t.Fatalf("answered task = %+v, sent %+v", task, up.received())
	}

	up.ask = true
	first = f.send(projectID, "remote", "", 200)
	f.author.call("POST", mountProject+"/agent-resources/"+rules+"/versions/1/revoke", `{"changeReasonCode":"leak","idempotencyKey":"r"}`, 200)
	f.send(projectID, "remote", "", 403)
	f.send(projectID, "remote", `,"taskId":"`+first.ID+`","contextId":"`+first.ContextID+`"`, 403)
}
