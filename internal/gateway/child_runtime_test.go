package gateway

import (
	"net/http/httptest"
	"testing"
)

func TestChildRuntimeRoutes(t *testing.T) {
	const id = "prj_00000000-0000-4000-8000-000000000001"
	for _, test := range []struct {
		suffix  string
		allowed bool
	}{
		{"", true}, {"/availability", true}, {"/messages:send", true}, {"/messages:stream", true},
		{"/agents/writer/http/tasks/task-1", true}, {"/mcp", true},
		{"/agents", false}, {"/registrations", false}, {"/bindings", false}, {"/retirements", false},
		{"/resources/leases", false}, {"/tool-grants/grant/consume", false}, {"/linear-runs", false},
		{"/workflow-runs", false}, {"/subprojects", false}, {"/subprojects/other", false},
	} {
		op := operation{ctx: t.Context(), request: httptest.NewRequest("GET", "/v1/projects/"+id+test.suffix, nil)}
		if op.childRuntimeRoute(id) != test.allowed || op.childRuntimeRoute("slug") {
			t.Errorf("unexpected gate for %s", test.suffix)
		}
	}
}

func TestChildRuntimeSelection(t *testing.T) {
	p := principal{parentProjectID: "parent", accessClientID: "ac_source", localAccessClientID: "ac_local", childActivated: true,
		consumerActions: []string{"invoke"}, consumerTargets: []string{"alternate"}}
	b := subprojectBinding{Name: "writer", Alias: "alternate", Pin: reviewPin{"bind_local", 2}, LocalClient: "ac_local", Enabled: true}
	native := invocationMessage{Name: b.Name, Binding: b.Pin}
	alias := invocationMessage{Alias: b.Alias}
	check := func(actor principal, items []subprojectBinding, m invocationMessage, action string, want error) {
		t.Helper()
		got, err := actor.selectChildBinding(items, m, action)
		if err != want || err == nil && got.Pin != b.Pin {
			t.Fatalf("selection %v returned %+v, %v; want %v", m, got, err, want)
		}
	}
	items := []subprojectBinding{b}
	check(p, items, native, "invoke", nil)
	check(p, items, alias, "invoke", nil)
	check(p, items, alias, "resume", errForbidden)
	check(p, items, invocationMessage{Name: "reviewer", Binding: b.Pin}, "invoke", errChildUnconfigured)
	check(p, items, invocationMessage{Alias: "team"}, "invoke", errChildUnconfigured)
	check(p, []subprojectBinding{b, b}, alias, "invoke", errConflict)
	stale := native
	stale.Binding.Revision--
	check(p, items, stale, "invoke", errChildUnconfigured)
	other := p
	other.localAccessClientID = "ac_other"
	check(other, items, native, "invoke", errForbidden)
	other = p
	other.consumerTargets = []string{"writer"}
	check(other, items, native, "invoke", errForbidden)
	other = p
	other.childActivated = false
	check(other, items, native, "invoke", errChildUnconfigured)
	items[0].Enabled = false
	check(p, items, native, "invoke", errChildUnconfigured)
	op := operation{actor: p}
	if op.invocationArgs()[2] != p.localAccessClientID || op.regArgs()[2] != p.accessClientID {
		t.Fatal("execution identity escaped its scope")
	}
	op.actor.parentSuspended = true
	if _, err := op.childBinding(native, "invoke"); err != errRegistrationSuspended {
		t.Fatal(err)
	}
}
