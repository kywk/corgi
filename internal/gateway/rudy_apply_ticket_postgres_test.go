package gateway

import (
	"strings"
	"testing"

	"github.com/whippet/corgi/internal/rudysandbox"
)

func TestPostgresRudyApplyTicketEvidence(t *testing.T) {
	s, site := newSandboxTicketSiteFixture(t, true)
	s.register(sandboxA, s.a, rudysandbox.TicketCapability)
	s.runner(sandboxA, s.a, nil)
	releasePath, draft := s.baseAndCandidate()
	planPath := s.path + "/evidence"
	req := sandboxTicketRequest(t)
	req.Version, req.PreflightKey = draft.DraftVersion, ""
	stub := sandboxRequest(t, sandboxA, 200000).Cases[0]
	stub.Fixtures[0].ID, stub.Assertions[1].Expected = rudysandbox.TicketToolID, rudysandbox.TicketToolID
	req.Cases = append(req.Cases, stub)
	ticketCase := req.Cases[0].ID

	save := func(expected int64) rudyResourceComparison {
		t.Helper()
		return unpack[rudyResourceComparison](t, s.releaseWant(200, "PUT", planPath, sandboxWriter,
			map[string]any{"expected_plan_version": expected, "settings": req}))
	}
	read := func() rudyResourceComparison {
		t.Helper()
		return unpack[rudyResourceComparison](t, s.releaseWant(200, "GET", planPath, sandboxWriter, nil))
	}
	prepare := func(caseID, key string) rudySandboxRun {
		t.Helper()
		return unpack[rudySandboxRun](t, s.releaseWant(201, "POST", planPath+"/runs", sandboxWriter, map[string]any{
			"expected_plan_version": 1, "expected_draft_version": draft.DraftVersion, "case_ids": []string{caseID}, "idempotency_key": key,
		}))
	}
	if p := save(0); p.Plan.Request.TestSiteID != "ticket-test" || p.Plan.Request.PreflightKey != "" {
		t.Fatalf("plan lost the approved site or retained a run key: %+v", p.Plan)
	}
	fixture := prepare(stub.ID, "fixture-only-in-mixed-plan")
	if fixture.Status != "prepared" || fixture.ToolMode != "stub" || fixture.TestSite != nil || len(fixture.Tickets) != 0 {
		t.Fatalf("selecting a fixture-only case offered external writes: %+v", fixture)
	}
	s.releaseWant(202, "POST", s.path+"/runs/"+fixture.ID+"/start", sandboxWriter, nil)
	s.complete(fixture.ID)
	if site.posts.Load() != 0 {
		t.Fatal("fixture-only selection wrote to the site")
	}

	quote := prepare(ticketCase, "ticket-required-in-plan")
	if replay := prepare(ticketCase, "ticket-required-in-plan"); replay.ID != quote.ID || quote.ToolMode != "test_site" ||
		quote.EvidencePlanVersion != 1 || quote.TestSite == nil || len(quote.Tickets) != 1 || site.posts.Load() != 0 {
		t.Fatalf("expected one real-site quote with an explicit write preview: %+v", quote)
	}
	runPath := s.path + "/runs/" + quote.ID
	checkFault(t, s.releaseWant(409, "POST", runPath+"/start", sandboxWriter, nil), errSandboxWriteConfirmation.Code)
	s.startTicketRun(quote.ID)
	s.startTicketRun(quote.ID)
	s.complete(quote.ID)
	if pending := read().Cases[0].Candidate; pending.Status != "pending" || pending.Reason != "external_ticket_pending" ||
		pending.Ticket == nil || pending.Ticket.WorkID != quote.ID+"/"+ticketCase || pending.Ticket.TicketID != "" {
		t.Fatalf("pending ticket evidence was lost or qualified: %+v", pending)
	}
	check := func(version int64) AgentResourcePreflight {
		t.Helper()
		return unpack[AgentResourcePreflight](t, s.releaseWant(200, "POST", releasePath+"/draft/preflight", sandboxWriter,
			map[string]int64{"expected_draft_version": version}))
	}
	preflight := check(draft.DraftVersion)
	if len(preflight.Blockers) != 1 || preflight.Blockers[0].Field != "/rudy_evidence/cases/"+ticketCase {
		t.Fatalf("pending ticket should be the only blocker: %+v", preflight)
	}
	draft.DraftVersion, req.Version = preflight.DraftVersion, preflight.DraftVersion
	s.releaseWant(409, "POST", releasePath+"/publish", sandboxWriter, map[string]any{
		"expected_draft_version": preflight.DraftVersion, "preflight_id": preflight.PreflightID, "idempotency_key": "pending-release",
	})

	site.notVisible.Store(false)
	ticketPath := runPath + "/tickets/" + ticketCase
	proof := unpack[sandboxTicketView](t, s.releaseWant(200, "POST", ticketPath+"/reconcile", sandboxWriter, nil))
	current := read()
	if proof.TicketID != "TEST-TICKET-42" || current.Cases[0].Candidate.Status != "passed" || current.Cases[1].Candidate.Status != "passed" {
		t.Fatalf("reconciliation should satisfy the original draft case: %+v, %+v", proof, current.Cases)
	}
	title := req.Cases[0].Title
	req.Cases[0].Title += " updated"
	changed := save(1)
	if changed.Cases[0].Candidate.Reason != "case_changed" || s.read(quote.ID).EvidenceCurrent ||
		changed.Cases[1].Candidate.RunID != fixture.ID || changed.Cases[1].Candidate.Status != "passed" {
		t.Fatalf("modified external title should invalidate just the ticket case: %+v", changed.Cases)
	}
	req.Cases[0].Title = title
	save(2)
	preflight = check(draft.DraftVersion)
	if len(preflight.Blockers) != 0 || !preflight.ReviewRequired {
		t.Fatalf("confirmed evidence should leave only the named review: %+v", preflight)
	}
	s.releaseWant(200, "POST", releasePath+"/draft/approve", "sandbox-peer", map[string]any{
		"expected_draft_version": preflight.DraftVersion, "preflight_id": preflight.PreflightID,
	})
	for _, state := range []string{"failed", "deleted"} {
		clean := unpack[sandboxTicketView](t, s.releaseWant(200, "POST", ticketPath+"/cleanup", "sandbox-peer", map[string]bool{"confirm_cleanup": true}))
		if clean.Cleanup != state || clean.TicketID != proof.TicketID {
			t.Fatalf("cleanup must report its own state and retain the original ticket ID: %+v", clean)
		}
	}
	response := s.releaseWant(200, "POST", releasePath+"/publish", sandboxWriter, map[string]any{
		"expected_draft_version": preflight.DraftVersion, "preflight_id": preflight.PreflightID, "idempotency_key": "ticket-evidence-release",
	})
	if strings.Contains(string(response.body), sandboxFixtureCredential) {
		t.Fatal("release response disclosed the adapter credential")
	}
	released := unpack[AgentResourceVersion](t, response)
	record := released.RudyEvidence.Cases[0].Candidate
	if released.Review.Actor.ID != "sandbox-peer" || released.RudyEvidence.TestSiteID != req.TestSiteID ||
		record.Ticket == nil || record.Ticket.TicketID != proof.TicketID || record.Ticket.WorkID != proof.WorkID ||
		site.posts.Load() != 1 || site.deletes.Load() != 2 {
		t.Fatalf("published evidence lost the original ticket or repeated an external side effect: %+v", record)
	}
}
