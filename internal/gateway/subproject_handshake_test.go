package gateway

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSubprojectProtocolSelectors(t *testing.T) {
	selector := crObject{"parent": "testing", "externalProjectId": ".."}
	discover := crObject{"subproject": selector, "source": "discover", "manifestVersion": "1.0"}
	manifest := crProject(crDeclaration("testing", []any{}, []any{}))
	manifest["subproject"] = selector
	for _, tc := range []struct {
		project crObject
		valid   bool
	}{
		{discover, true},
		{crObject{"subproject": crObject{"parent": projectA, "externalProjectId": "Case-1"}, "source": "discover", "manifestVersion": "1.0"}, true},
		{crObject{"ref": "testing", "subproject": selector, "source": "discover", "manifestVersion": "1.0"}, false},
		{manifest, false},
		{without(manifest, "ref"), false},
		{without(discover, "subproject"), false},
		{crObject{"subproject": crObject{"parent": "testing", "externalProjectId": "bad/id"}, "source": "discover", "manifestVersion": "1.0"}, false},
	} {
		r := httptest.NewRequest("POST", "/v1/handshake", strings.NewReader(crHandshake(tc.project)))
		r.Header.Set("Content-Type", "application/json")
		if _, err := registrationInput(r, "Handshake"); (err == nil) != tc.valid {
			t.Errorf("project %v: %v", tc.project, err)
		}
	}
}

func TestSubprojectProtocolStates(t *testing.T) {
	missing := crObject{"reason": "agent_not_configured"}
	disabled := crObject{"bindingId": "bind_disabled", "reason": "target_disabled"}
	offline := crObject{"bindingId": "bind_offline", "reason": "runtime_unavailable"}
	online := crObject{"bindingId": "bind_live", "available": true}
	for _, tc := range []struct {
		agents                []crObject
		archived, suspended   bool
		state                 string
		configured, available int
	}{
		{[]crObject{}, false, false, "PENDING_CONFIGURATION", 0, 0},
		{[]crObject{missing, disabled}, false, false, "PENDING_CONFIGURATION", 1, 0},
		{[]crObject{missing, offline}, false, false, "UNAVAILABLE", 1, 0},
		{[]crObject{online, missing}, false, false, "PARTIALLY_AVAILABLE", 1, 1},
		{[]crObject{online}, false, false, "AVAILABLE", 1, 1},
		{[]crObject{missing}, false, true, "SUSPENDED", 0, 0},
		{[]crObject{disabled}, true, true, "ARCHIVED", 1, 0},
	} {
		s := subprojectSnapshot{Agents: tc.agents}
		s.summarize(tc.archived, tc.suspended)
		if s.Status != tc.state || s.Total != len(tc.agents) || s.Available != tc.available || s.Configured != tc.configured {
			t.Errorf("want %s, got %+v", tc.state, s)
		}
	}
}

func TestSubprojectProtocolHeartbeat(t *testing.T) {
	op := operation{now: time.Unix(1000, 0), request: httptest.NewRequest("GET", "/v1/projects/"+projectB+"/availability", nil)}
	op.actor.ProjectID, op.actor.parentProjectID = projectB, projectA
	op.actor.keyID, op.actor.accessClientID, op.actor.localAccessClientID = "key", "ac_source", "ac_local"
	read := func(validator string, want int) reply {
		t.Helper()
		x := op.initialAgentStatus("writer", "", nil, false, true)
		runtimeDenied(x, "agent_not_configured")
		out, err := op.consumerHeartbeatReply(false, 1, []crObject{x}, validator)
		if err != nil || out.status != want {
			t.Fatalf("status %d, err %v", out.status, err)
		}
		return out
	}
	first := read("v1", 200)
	if first.body.(crObject)["accessClient"] != "ac_source" {
		t.Fatal("local client exposed")
	}
	op.request.Header.Set("If-None-Match", first.headers["ETag"])
	op.now = op.now.Add(10 * time.Second)
	if out := read("v1", 304); out.body != nil || out.headers["ETag"] != first.headers["ETag"] {
		t.Fatal("304 changed evidence")
	}
	read("v2", 200)
	op.now = op.now.Add(20 * time.Second)
	read("v1", 200)
}
