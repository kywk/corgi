package main

// consumerFixture drives the Gateway, as main wires it, the way a consumer does.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/scheduler/outbound"
)

const (
	usageURI    = "https://corgi.internal/ext/usage/v1"
	receiptURI  = "https://corgi.internal/ext/receipt/v1"
	recoveryURI = "https://corgi.internal/ext/recovery/v1"
)

type consumerFixture struct{ *mountFixture }

func newConsumerFixture(t *testing.T) consumerFixture { return consumerFixture{newMountFixture(t)} }

type consumerRequest struct {
	method, project, path, key, ext, body string
	header                                map[string]string
}

type consumerReply struct {
	status int
	header http.Header
	body   []byte
}

func (f consumerFixture) do(r consumerRequest) consumerReply {
	f.t.Helper()
	if r.project == "" {
		r.project = projectID
	}
	if r.key == "" {
		r.key = f.apiKey
	}
	ctx, cancel := context.WithTimeout(f.t.Context(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, r.method, f.srv.URL+"/v1/projects/"+r.project+"/"+r.path, strings.NewReader(r.body))
	if err != nil {
		f.t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+r.key)
	req.Header.Set("A2A-Version", "1.0")
	req.Header.Set("Content-Type", "application/json")
	if r.ext != "" {
		req.Header.Set("A2A-Extensions", r.ext)
	}
	for k, v := range r.header {
		req.Header.Set(k, v)
	}
	resp, err := f.srv.Client().Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		f.t.Fatal(err)
	}
	return consumerReply{resp.StatusCode, resp.Header, body}
}

func (r consumerReply) json(t *testing.T) map[string]any {
	t.Helper()
	var out map[string]any
	if r.status != 200 || json.Unmarshal(r.body, &out) != nil {
		t.Fatalf("got %d: %s", r.status, r.body)
	}
	return out
}

// echoes counts how often the response names the extension.
func (r consumerReply) echoes(uri string) (n int) {
	for _, h := range r.header.Values("A2A-Extensions") {
		for _, item := range strings.Split(h, ",") {
			if strings.TrimSpace(item) == uri {
				n++
			}
		}
	}
	return n
}

func sendBody(messageID, extra string) string {
	return `{"configuration":{"returnImmediately":true},"message":{"messageId":"` + messageID +
		`","role":"ROLE_USER","parts":[{"data":{"q":1}}]` + extra + `}}`
}

func replyFields(task map[string]any) string {
	return `,"taskId":"` + task["id"].(string) + `","contextId":"` + task["contextId"].(string) + `"`
}

func (f consumerFixture) send(alias, messageID, ext string) map[string]any {
	f.t.Helper()
	res := f.do(consumerRequest{method: "POST", path: "agents/" + alias + "/http/v1/message:send", ext: ext, body: sendBody(messageID, "")})
	return res.json(f.t)["task"].(map[string]any)
}

func (f consumerFixture) get(alias, id, ext string) map[string]any {
	f.t.Helper()
	return f.do(consumerRequest{method: "GET", path: "agents/" + alias + "/http/v1/tasks/" + id, ext: ext}).json(f.t)
}

// lookup is the recovery/v1 query. It never reads the Agent Card.
func (f consumerFixture) lookup(q consumerRequest, alias, messageID string) consumerReply {
	f.t.Helper()
	q.method, q.path = "GET", "agents/"+alias+"/http/v1/tasks?pageSize=1"
	q.ext = strings.TrimSuffix(recoveryURI+", "+q.ext, ", ")
	q.header = map[string]string{"Corgi-Message-Id": encodeMessageID(messageID)}
	return f.do(q)
}

func (f consumerFixture) found(alias, messageID, taskID string) map[string]any {
	f.t.Helper()
	res := f.lookup(consumerRequest{}, alias, messageID)
	out := res.json(f.t)
	tasks, _ := out["tasks"].([]any)
	if res.header.Get("Corgi-Lookup") != "found" || res.echoes(recoveryURI) != 1 || len(tasks) != 1 || tasks[0].(map[string]any)["id"] != taskID {
		f.t.Fatalf("lookup %s %s: %v %s, want task %s", alias, messageID, res.header, res.body, taskID)
	}
	return tasks[0].(map[string]any)
}

func (f consumerFixture) unknown(q consumerRequest, alias, messageID string) {
	f.t.Helper()
	res := f.lookup(q, alias, messageID)
	tasks, ok := res.json(f.t)["tasks"].([]any)
	if res.header.Get("Corgi-Lookup") != "unknown" || res.echoes(recoveryURI) != 1 || !ok || len(tasks) != 0 {
		f.t.Fatalf("lookup %s %s: %v %s, want unknown", alias, messageID, res.header, res.body)
	}
}

// refused requires an error that says nothing about the outcome.
func (f consumerFixture) refused(q consumerRequest, alias, messageID string, want ...int) consumerReply {
	f.t.Helper()
	res := f.lookup(q, alias, messageID)
	ok := res.header.Get("Corgi-Lookup") == "" && res.echoes(recoveryURI) == 0 && !strings.Contains(string(res.body), `"tasks"`)
	for _, status := range want {
		if res.status == status {
			if ok {
				return res
			}
		}
	}
	f.t.Errorf("lookup %s %s: got %d %v %s, want refusal %v", alias, messageID, res.status, res.header, res.body, want)
	return res
}

func (f consumerFixture) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.g.pool.Exec(f.t.Context(), sql, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f consumerFixture) count(sql string, args ...any) (n int) {
	f.t.Helper()
	if err := f.g.pool.QueryRow(f.t.Context(), sql, args...).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

// key issues a key for another or the same client of the mount project.
func (f consumerFixture) key(client, id string) string {
	f.t.Helper()
	ref := identity.ClientRef{WorkspaceID: "w", ClientID: client}
	if client != "ac_client" {
		if err := f.g.ids.PutClient(f.t.Context(), identity.AccessClient{WorkspaceID: "w", ClientID: client, Name: client, Enabled: true}); err != nil {
			f.t.Fatal(err)
		}
		if err := f.g.ids.ReplaceGrants(f.t.Context(), ref, []string{projectID}); err != nil {
			f.t.Fatal(err)
		}
	}
	token, err := f.g.ids.IssueKey(f.t.Context(), identity.APIKey{ClientRef: ref, KeyID: id, Projects: []string{projectID}})
	if err != nil {
		f.t.Fatal(err)
	}
	return token
}

func (f consumerFixture) outbound(alias, role string) (string, worker) {
	f.t.Helper()
	id := f.agent(`{"alias":"` + alias + `","name":"` + alias + `","connectionMode":"outbound","role":"` + role + `"}`)
	f.publish("upstreamAgent", id)
	w := f.connect(id, role)
	w.read(outbound.FrameAck)
	return id, w
}

func (f consumerFixture) direct(alias string, up *scriptedUpstream) string {
	f.t.Helper()
	id := f.agent(`{"alias":"` + alias + `","name":"` + alias + `","connectionMode":"direct","role":"worker","cardUrl":"` + up.URL + `/card"}`)
	f.publish("upstreamAgent", id)
	return id
}

func (f consumerFixture) group(alias string, members ...string) string {
	f.t.Helper()
	ids, _ := json.Marshal(members)
	id := f.author.call("POST", mountProject+"/groups", `{"alias":"`+alias+`","name":"`+alias+`","agentIds":`+string(ids)+`}`, 201)["id"].(string)
	f.publish("group", id)
	return id
}

// emit sends one event and returns the Gateway's answer frame.
func (w worker) emit(p outbound.A2ARequestPayload, ev outbound.A2AEventPayload) {
	w.f.t.Helper()
	ev.TaskID, ev.AttemptID = p.TaskID, p.AttemptID
	w.write(outbound.FrameA2AEvent, p.AttemptID, ev)
	w.read(outbound.FrameAck)
}

// complete finishes the assignment, reporting usage when it is not nil.
func (w worker) complete(p outbound.A2ARequestPayload, usage any) {
	w.f.t.Helper()
	ev := outbound.A2AEventPayload{Status: &outbound.EventStatus{State: "completed"}, Output: json.RawMessage(`{"ok":true}`)}
	if usage != nil {
		ev.Metadata = map[string]any{usageURI: usage}
	}
	w.emit(p, ev)
}

func inputRequired() outbound.A2AEventPayload {
	return outbound.A2AEventPayload{Status: &outbound.EventStatus{State: "input-required"}}
}

func wholeNumber(v float64) string { return strconv.FormatInt(int64(v), 10) }

func (r consumerReply) json201(t *testing.T) map[string]any {
	t.Helper()
	var out map[string]any
	if json.Unmarshal(r.body, &out) != nil {
		t.Fatalf("%d: %s", r.status, r.body)
	}
	return out
}

// awaitLock returns once a query of the pending request waits for the lock.
func (f consumerFixture) awaitLock(done <-chan consumerReply) {
	f.t.Helper()
	for range 500 {
		select {
		case res := <-done:
			f.t.Fatalf("the lookup finished without reading the keys: %d %s", res.status, res.body)
		default:
		}
		if f.count(`SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock' AND query LIKE '%scheduler_task_idempotency%'`) > 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	f.t.Fatal("the lookup never reached the keys")
}

func (f consumerFixture) lookupAcrossRevocation(key string) consumerReply {
	f.t.Helper()
	tx, err := f.g.pool.Begin(f.t.Context())
	if err != nil {
		f.t.Fatal(err)
	}
	// Registered after the pool, so a failed test releases the lock first.
	f.t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
	if _, err = tx.Exec(f.t.Context(), `LOCK TABLE scheduler_task_idempotency IN ACCESS EXCLUSIVE MODE`); err != nil {
		f.t.Fatal(err)
	}
	done := make(chan consumerReply, 1)
	go func() {
		defer close(done)
		done <- f.lookup(consumerRequest{}, "node", key)
	}()
	f.awaitLock(done)
	f.exec(`UPDATE identity_api_keys SET revoked_at=now() WHERE key_id='key'`)
	if err = tx.Commit(f.t.Context()); err != nil {
		f.t.Fatal(err)
	}
	return <-done
}

// withT reports the checks of a subtest to that subtest.
func (f consumerFixture) withT(t *testing.T) *mountFixture {
	g := *f.mountFixture
	g.t = t
	return &g
}

func encodeMessageID(messageID string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(messageID))
}
