package main

// Independent acceptance checks for usage/v1 delivery and lookup while paused.
// Everything goes through HTTP against the Gateway as main wires it.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/scheduler/outbound"
)

const (
	accUsage    = "https://corgi.internal/ext/usage/v1"
	accReceipt  = "https://corgi.internal/ext/receipt/v1"
	accRecovery = "https://corgi.internal/ext/recovery/v1"
	accAgents   = mountProject + "/upstream-agents"
)

type acc struct{ *mountFixture }

func newAcc(t *testing.T) acc { return acc{newMountFixture(t)} }

type accReq struct {
	method, project, path, key, ext, body string
	header                                map[string]string
}

type accRes struct {
	status int
	header http.Header
	body   []byte
}

func (f acc) do(r accReq) accRes {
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
	return accRes{resp.StatusCode, resp.Header, body}
}

func (r accRes) json(t *testing.T) map[string]any {
	t.Helper()
	var out map[string]any
	if r.status != 200 || json.Unmarshal(r.body, &out) != nil {
		t.Fatalf("got %d: %s", r.status, r.body)
	}
	return out
}

// echoes counts how often the response names the extension.
func (r accRes) echoes(uri string) (n int) {
	for _, h := range r.header.Values("A2A-Extensions") {
		for _, item := range strings.Split(h, ",") {
			if strings.TrimSpace(item) == uri {
				n++
			}
		}
	}
	return n
}

func accMessage(messageID, extra string) string {
	return `{"configuration":{"returnImmediately":true},"message":{"messageId":"` + messageID +
		`","role":"ROLE_USER","parts":[{"data":{"q":1}}]` + extra + `}}`
}

func accReply(task map[string]any) string {
	return `,"taskId":"` + task["id"].(string) + `","contextId":"` + task["contextId"].(string) + `"`
}

func (f acc) send(alias, messageID, ext string) map[string]any {
	f.t.Helper()
	res := f.do(accReq{method: "POST", path: "agents/" + alias + "/http/v1/message:send", ext: ext, body: accMessage(messageID, "")})
	return res.json(f.t)["task"].(map[string]any)
}

func (f acc) get(alias, id, ext string) map[string]any {
	f.t.Helper()
	return f.do(accReq{method: "GET", path: "agents/" + alias + "/http/v1/tasks/" + id, ext: ext}).json(f.t)
}

// lookup is the recovery/v1 query. It never reads the Agent Card.
func (f acc) lookup(q accReq, alias, messageID string) accRes {
	f.t.Helper()
	q.method, q.path = "GET", "agents/"+alias+"/http/v1/tasks?pageSize=1"
	q.ext = strings.TrimSuffix(accRecovery+", "+q.ext, ", ")
	q.header = map[string]string{"Corgi-Message-Id": base64.RawURLEncoding.EncodeToString([]byte(messageID))}
	return f.do(q)
}

func (f acc) found(alias, messageID, taskID string) map[string]any {
	f.t.Helper()
	res := f.lookup(accReq{}, alias, messageID)
	out := res.json(f.t)
	tasks, _ := out["tasks"].([]any)
	if res.header.Get("Corgi-Lookup") != "found" || res.echoes(accRecovery) != 1 || len(tasks) != 1 || tasks[0].(map[string]any)["id"] != taskID {
		f.t.Fatalf("lookup %s %s: %v %s, want task %s", alias, messageID, res.header, res.body, taskID)
	}
	return tasks[0].(map[string]any)
}

func (f acc) unknown(q accReq, alias, messageID string) {
	f.t.Helper()
	res := f.lookup(q, alias, messageID)
	tasks, ok := res.json(f.t)["tasks"].([]any)
	if res.header.Get("Corgi-Lookup") != "unknown" || res.echoes(accRecovery) != 1 || !ok || len(tasks) != 0 {
		f.t.Fatalf("lookup %s %s: %v %s, want unknown", alias, messageID, res.header, res.body)
	}
}

// refused requires an error that says nothing about the outcome.
func (f acc) refused(q accReq, alias, messageID string, want ...int) accRes {
	f.t.Helper()
	res := f.lookup(q, alias, messageID)
	ok := res.header.Get("Corgi-Lookup") == "" && res.echoes(accRecovery) == 0 && !strings.Contains(string(res.body), `"tasks"`)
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

func (f acc) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.g.pool.Exec(f.t.Context(), sql, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f acc) count(sql string, args ...any) (n int) {
	f.t.Helper()
	if err := f.g.pool.QueryRow(f.t.Context(), sql, args...).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

// key issues a key for another or the same client of the mount project.
func (f acc) key(client, id string) string {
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

func (f acc) outbound(alias, role string) (string, worker) {
	f.t.Helper()
	id := f.agent(`{"alias":"` + alias + `","name":"` + alias + `","connectionMode":"outbound","role":"` + role + `"}`)
	f.publish("upstreamAgent", id)
	w := f.connect(id, role)
	w.read(outbound.FrameAck)
	return id, w
}

func (f acc) direct(alias string, up *accUpstream) string {
	f.t.Helper()
	id := f.agent(`{"alias":"` + alias + `","name":"` + alias + `","connectionMode":"direct","role":"worker","cardUrl":"` + up.URL + `/card"}`)
	f.publish("upstreamAgent", id)
	return id
}

func (f acc) group(alias string, members ...string) string {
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
		ev.Metadata = map[string]any{accUsage: usage}
	}
	w.emit(p, ev)
}
