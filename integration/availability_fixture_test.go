package integration

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

type fixtureTransport func(*http.Request) *http.Response

func (f fixtureTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r), nil }

func TestAvailabilityFixture(t *testing.T) {
	const id = "prj_019b4a2e-7c12-7000-8000-123456789abc"
	const root = "/v1/admin/workspaces/qa"
	var calls int
	client := &http.Client{Transport: fixtureTransport(func(r *http.Request) *http.Response {
		calls++
		var b object
		if r.Body != nil {
			defer r.Body.Close()
			if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
				t.Fatal(err)
			}
		}
		status, raw := 201, ""
		switch r.Method + " " + r.URL.Path {
		case "POST " + root + "/projects":
			if _, ok := b["id"]; ok || b["slug"] != "alpha" {
				t.Error("create must send slug and omit id")
			}
			raw = `{"id":"` + id + `","slug":"alpha"}`
		case "GET " + root + "/api-keys":
			status, raw = 200, `{"items":[],"revision":17}`
		case "POST " + root + "/api-keys":
			grants, ok := b["grants"].([]any)
			if !ok || len(grants) != 1 || grants[0].(object)["projectId"] != id || grants[0].(object)["enabled"] != true || b["revision"] != float64(17) || b["owner"] == nil || b["owningTeam"] == nil {
				t.Error("invalid workspace grant or revision")
			}
			raw = `{"key":{"id":"k","lineageId":"l","revision":18},"token":"fixture"}`
		case "POST /v1/projects/" + id + "/agents/summary/http/message:send":
			if r.Header.Get("A2A-Version") != "1.0" || r.Header.Get("Content-Type") != "application/a2a+json" || r.Header.Get("Authorization") != "Bearer fixture" {
				t.Error("missing scoped A2A headers")
			}
			status, raw = 200, `{"task":{"id":"one","status":{"state":"TASK_STATE_SUBMITTED"}}}`
		default:
			t.Fatalf("unexpected route %s", r.URL.Path)
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(raw))}
	})}
	h := harness{admin: api{base: "https://fixture.invalid", client: client}}
	p := h.createProject(t, "qa", "alpha", "default", nil, nil)
	expect(t, "server project", p.id, id)
	expect(t, "scoped card", p.cardPath("summary"), "/v1/projects/"+id+"/agents/summary/.well-known/agent-card.json")
	p.consumer = h.admin
	p.consumer.token = h.admin.issueKey(t, "sample", p).Token
	expect(t, "task", p.submit(t, "msg", "summary"), "one")
	expect(t, "calls", calls, 4)
}
