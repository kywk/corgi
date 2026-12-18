package integration

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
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

func TestAvailabilitySnapshotFixture(t *testing.T) {
	raw, err := os.ReadFile("testdata/availability/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases struct {
		Wire map[string]struct{ Response availabilitySnapshot }
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	a, b, paused := cases.Wire["A1"].Response, cases.Wire["B1"].Response, cases.Wire["query"].Response
	for _, s := range []availabilitySnapshot{a, b, paused} {
		if s.ID == "" || s.AccessClient == "" || len(s.Agents) != 1 || s.Agents[0].BindingID == "" || s.Agents[0].BindingRevision < 1 {
			t.Fatal("missing scoped binding")
		}
		expect(t, "same Access Client", s.AccessClient, a.AccessClient)
		expect(t, "same requirement", s.Agents[0].Name, a.Agents[0].Name)
	}
	if a.ID == b.ID || a.Agents[0].BindingID == b.Agents[0].BindingID {
		t.Fatal("expected independent project bindings")
	}
	if !a.Available || !b.Available || paused.Available {
		t.Fatal("unexpected project state")
	}
	expect(t, "paused project", paused.ID, a.ID)
	expect(t, "paused binding", paused.Agents[0].BindingID, a.Agents[0].BindingID)
	expect(t, "paused version", paused.Agents[0].BindingRevision, a.Agents[0].BindingRevision)
	a.Agents[0].check(t, "")
	b.Agents[0].check(t, "")
	paused.Agents[0].check(t, "project_suspended")
}

type availabilitySnapshot struct {
	ID, AccessClient string
	Available        bool
	Revision         int64
	Agents           []availabilityAgent
}

type availabilityAgent struct {
	Name, BindingID, Online, Reason                string
	BindingRevision                                int64
	Enabled, Available, Ready, AllowQueue          bool
	Error                                          *struct{ Code string }
	ObservedAt, OnlineValidUntil, StatusValidUntil time.Time
}

func (a availabilityAgent) check(t *testing.T, reason string) {
	t.Helper()
	// Project and publication switches do not disable the reviewed binding.
	expect(t, a.Name+" binding enabled", a.Enabled, true)
	expect(t, a.Name+" available", a.Available, reason == "")
	expect(t, a.Name+" reason", a.Reason, reason)
	if a.ObservedAt.IsZero() || a.OnlineValidUntil.IsZero() || !a.StatusValidUntil.After(a.ObservedAt) ||
		a.StatusValidUntil.Sub(a.ObservedAt) > 90*time.Second || a.OnlineValidUntil.Sub(a.ObservedAt) > 30*time.Second {
		t.Fatalf("%s invalid status deadlines", a.Name)
	}
	if reason != "" {
		if a.Ready || a.Error == nil || a.Error.Code != reason {
			t.Fatalf("%s invalid denial for %s", a.Name, reason)
		}
	} else if a.Online != "online" || !a.Ready || a.Error != nil {
		t.Fatalf("%s expected a ready worker", a.Name)
	}
}
