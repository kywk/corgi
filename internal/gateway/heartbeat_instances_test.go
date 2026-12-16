package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/protocol"
)

func TestCR40InstanceHeaders(t *testing.T) {
	for key, value := range map[string]string{"Corgi-Instance-Id": "not-a-uuid", "Corgi-App-Name": "private/path", "Corgi-App-Version": strings.Repeat("a", 65), "Corgi-Sdk-Language": "python", "Corgi-Sdk-Version": "", "Corgi-Manifest-Hash": "sha256:abc"} {
		r := httptest.NewRequest("GET", "/", nil)
		r.Header.Set(key, value)
		if (&operation{request: r}).observeHeartbeat() == nil {
			t.Errorf("accepted %s", key)
		}
	}
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Add("Corgi-App-Name", "one")
	r.Header.Add("Corgi-App-Name", "two")
	if (&operation{request: r}).observeHeartbeat() == nil {
		t.Fatal("duplicate label")
	}
	if _, err := Open(t.Context(), Config{EncryptionKey: make([]byte, 32), DatabaseURL: "unused", InstanceRetention: 89 * time.Second}); err == nil || !strings.Contains(err.Error(), "retention") {
		t.Fatal(err)
	}
}

func TestCR40Instances(t *testing.T) {
	f := newReviewFixture(t, false)
	g := f.g
	base := time.Now().UTC().Truncate(time.Second)
	now := base
	g.clock = func() time.Time { return now }
	const first = "00000000-0000-4000-8000-000000000001"
	const second = "00000000-0000-4000-8000-000000000002"
	g.route("GET /v1/projects/{project}/observe", gateConsumer, "", func(op *operation) (reply, error) {
		return respond(304, nil), op.observeHeartbeat()
	})
	send := func(project, id, version string) {
		t.Helper()
		r := httptest.NewRequest("GET", "/v1/projects/"+project+"/observe", nil)
		r.Header.Set("Authorization", "Bearer "+f.key)
		if id != "" {
			r.Header.Set("Corgi-Instance-Id", id)
		}
		if version != "" {
			r.Header.Set("Corgi-App-Name", "app")
			r.Header.Set("Corgi-App-Version", version)
			r.Header.Set("Corgi-Sdk-Language", "go")
			r.Header.Set("Corgi-Sdk-Version", "1.0")
			r.Header.Set("Corgi-Manifest-Hash", "sha256:"+strings.Repeat("a", 64))
		}
		w := httptest.NewRecorder()
		g.mux.ServeHTTP(w, r)
		if w.Code != 304 {
			t.Fatalf("observe %d %s", w.Code, w.Body.String())
		}
	}
	data, err := os.ReadFile("../../contracts/openapi-consumer-registration.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc crObject
	if err = json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	doc["$ref"] = "#/components/schemas/Instances"
	schema, err := compileOffline(doc)
	if err != nil {
		t.Fatal(err)
	}
	path := crAdmin + "/access-clients/" + f.client + "/instances"
	list := func(url string, want int) crObject {
		t.Helper()
		r := httptest.NewRequest("GET", url, nil)
		r.AddCookie(&http.Cookie{Name: adminCookie, Value: f.sessions["manager"]})
		w := httptest.NewRecorder()
		g.mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("instances %d want %d %s", w.Code, want, w.Body.String())
		}
		var out crObject
		if want == 200 {
			if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
				t.Fatal(err)
			}
			if err := schema.Validate(out); err != nil {
				t.Fatal(err)
			}
		}
		return out
	}
	check := func(count, online int) {
		t.Helper()
		v := list(path, 200)
		if len(array(v, "instances")) != count || v["onlineCount"] != float64(online) {
			t.Fatal(v)
		}
	}
	send(projectA, "", "one")
	send(projectB, first, "other")
	check(0, 0)
	send(projectA, first, "old")
	now = base.Add(time.Second)
	send(projectA, first, "new")
	send(projectA, second, "")
	check(2, 2)
	page := list(path+"?limit=1", 200)
	item := array(page, "instances")[0].(crObject)
	if item["instanceId"] != first || item["appVersion"] != "new" || item["expiresAt"] != now.Add(24*time.Hour).Format(time.RFC3339) || page["onlineCount"] != float64(2) {
		t.Fatal(page)
	}
	next := path + "?limit=1&cursor=" + regString(page, "nextCursor")
	page = list(next, 200)
	item = array(page, "instances")[0].(crObject)
	if item["instanceId"] != second || len(item) != 3 || page["nextCursor"] != nil || page["onlineCount"] != float64(2) {
		t.Fatal(page)
	}
	list(strings.Replace(next, projectA, projectB, 1), 400)
	list(strings.Replace(path, f.client, "ac_unknown", 1), 404)
	list(strings.Replace(path, "one/projects/"+projectA, "two/projects/"+projectD, 1), 404)
	for _, bad := range []string{"?limit=201", "?limit=0", "?limit=1&limit=2", "?cursor=bad", "?extra=x"} {
		list(path+bad, 400)
	}
	pa21Request(t, g, f.key, path, "", 401)
	now = base.Add(90 * time.Second)
	check(2, 2)
	now = now.Add(time.Second)
	check(2, 0)
	g.instanceRetention = 90 * time.Second
	send(projectA, second, "")
	check(2, 1)
	now = now.Add(90 * time.Second)
	check(1, 0)
	releaseExec(t, g.db, "UPDATE gateway_sessions SET expires_at=expires_at+interval '2 days'")
	now = base.Add(24*time.Hour + time.Second)
	check(0, 0)
	if err := g.sweepInstances(t.Context()); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := g.db.QueryRow("SELECT count(*) FROM gateway_client_instances").Scan(&n); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	releaseExec(t, g.db, "UPDATE gateway_role_assignments SET role='business manager' WHERE actor_id='manager'")
	list(path, 403)
}

func TestCR40ActualSubmission(t *testing.T) {
	f, g, a, _ := invocationFixture(t)
	key := invocationKey(t, f, a)
	pin := approveInvocation(t, g, key, a, "upstream")
	svc := pa22Service(g, key, a)
	msg := protocol.Message{Alias: "upstream", MessageID: "first", Input: []byte(`{"text":"hello"}`)}
	task, err := svc.Send(t.Context(), msg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = svc.Send(t.Context(), msg); err != nil {
		t.Fatal(err)
	}
	var n int
	err = g.db.QueryRow(`SELECT count(*) FROM gateway_task_binding_pins p JOIN gateway_tasks t ON t.id=p.task_id
 WHERE p.workspace_id=$1 AND p.project_id=$2 AND p.binding_id=$3 AND p.binding_revision=$4 AND p.task_id=$5
 AND p.created_at=t.created_at AND NOT EXISTS(SELECT FROM gateway_client_instances)`, a.WorkspaceID, a.ProjectID, pin.ID, pin.Revision, task.ID).Scan(&n)
	if err != nil || n != 1 {
		t.Fatal(n, err)
	}
}
