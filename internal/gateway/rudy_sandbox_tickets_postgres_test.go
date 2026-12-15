package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/rudysandbox"
)

const sandboxFixtureCredential = "synthetic-ticket-secret"

type sandboxTicketSiteFixture struct {
	server                  *httptest.Server
	started                 chan string
	posts, lookups, deletes atomic.Int64
	notVisible              atomic.Bool
	revealAfterLookup       atomic.Bool
	mu                      sync.Mutex
	tickets                 map[string]string
}

func newSandboxTicketSiteFixture(t *testing.T, allowCleanup bool) (*sandboxFixture, *sandboxTicketSiteFixture) {
	t.Helper()
	site := &sandboxTicketSiteFixture{started: make(chan string, 5), tickets: make(map[string]string)}
	site.notVisible.Store(true)
	site.server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+sandboxFixtureCredential || r.URL.Path != "/tickets" {
			t.Error("ticket request did not use the configured path and dedicated credential")
			http.Error(w, "fixture denied", http.StatusForbidden)
			return
		}
		writeReceipt := func(id, work string, status int) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			json.NewEncoder(w).Encode(map[string]string{"ticket_id": id, "work_id": work, "private": "synthetic-site-private-data"})
		}
		switch r.Method {
		case http.MethodPost:
			count := site.posts.Add(1)
			var body map[string]string
			if json.NewDecoder(r.Body).Decode(&body) != nil || len(body) != 2 || !strings.HasPrefix(body["title"], "[Sandbox] ") ||
				body["work_id"] != r.Header.Get("Idempotency-Key") || r.URL.RawQuery != "" {
				t.Error("external write did not use the approved case title and work ID")
				http.Error(w, "invalid fixture", http.StatusBadRequest)
				return
			}
			id := "TEST-TICKET-42"
			site.mu.Lock()
			site.tickets[body["work_id"]] = id
			site.mu.Unlock()
			site.started <- body["work_id"]
			if count == 1 {
				// The write committed before the caller's deadline.
				<-r.Context().Done()
				return
			}
			writeReceipt(id, body["work_id"], http.StatusCreated)
		case http.MethodGet:
			site.lookups.Add(1)
			work := r.URL.Query().Get("work_id")
			site.mu.Lock()
			id := site.tickets[work]
			site.mu.Unlock()
			if site.notVisible.Load() || id == "" {
				if site.revealAfterLookup.Load() {
					site.notVisible.Store(false)
				}
				http.NotFound(w, r)
				return
			}
			writeReceipt(id, work, http.StatusOK)
		case http.MethodDelete:
			work, id := r.URL.Query().Get("work_id"), r.URL.Query().Get("ticket_id")
			site.mu.Lock()
			defer site.mu.Unlock()
			if site.tickets[work] != id || id == "" || r.Header.Get("Idempotency-Key") != work+"/cleanup" {
				t.Error("cleanup did not target the recorded work and ticket ID")
				http.Error(w, "invalid fixture", http.StatusBadRequest)
				return
			}
			if site.deletes.Add(1) == 1 {
				http.Error(w, "synthetic cleanup failure", http.StatusServiceUnavailable)
				return
			}
			delete(site.tickets, work)
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected ticket method %q", r.Method)
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	t.Cleanup(site.server.Close)
	t.Setenv("CORGI_SANDBOX_SITE_FIXTURE", sandboxFixtureCredential)
	s := newSandboxFixture(t, "skill", RudySandboxTestSite{Scope: Scope{WorkspaceID: sandboxWorkspace, ProjectID: sandboxProject}, ID: "ticket-test", Name: "工單測試站",
		Endpoint: site.server.URL + "/tickets", CredentialEnv: "CORGI_SANDBOX_SITE_FIXTURE", AllowCleanup: allowCleanup})
	s.g.sandboxTicketHTTP.Transport = site.server.Client().Transport // Trust this fixture's certificate only.
	return s, site
}

func (s *sandboxFixture) respondTicketModel(w http.ResponseWriter, input string, messages int, toolAnswer string) {
	if messages == 2 && !strings.Contains(input, "skip-ticket") {
		args := "{}"
		if strings.Contains(input, "unexpected-arguments") {
			args = `{"title":"arbitrary content","url":"https://other.example.invalid"}`
		}
		io.WriteString(w, `{"model":"fixture-model","choices":[{"message":{"role":"assistant","tool_calls":[{"id":"ticket-call","type":"function","function":{"name":"create_test_ticket","arguments":`)
		json.NewEncoder(w).Encode(args)
		io.WriteString(w, `}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":11,"completion_tokens":3}}`)
		return
	}
	if messages != 2 && (messages != 4 || strings.Contains(toolAnswer, "private") ||
		!strings.Contains(toolAnswer, `"status":"created"`) && !strings.Contains(toolAnswer, `"status":"pending_confirmation"`)) {
		s.t.Errorf("model got an unexpected ticket transcript (%d messages): %s", messages, toolAnswer)
	}
	io.WriteString(w, `{"model":"fixture-model","choices":[{"message":{"role":"assistant","content":"verified synthetic result"},"finish_reason":"stop"}],"usage":{"prompt_tokens":19,"completion_tokens":2}}`)
}

func sandboxTicketRequest() rudySandboxRequest {
	req := sandboxRequest(sandboxA, 200000)
	req.TestSiteID, req.PreflightKey = "ticket-test", "sample-test-ticket-1"
	req.Cases = []rudysandbox.Case{{
		ID: "ticket-case", Title: "合成資料工單", Input: json.RawMessage(`{"sample":"synthetic"}`), CreateTicket: true,
		Assertions: []rudysandbox.Assertion{{Kind: "output_contains", Expected: "verified"}, {Kind: "external_result", Expected: rudysandbox.TicketToolID}},
	}}
	return req
}

func (s *sandboxFixture) startTicketRun(runID string) string {
	s.t.Helper()
	path := s.path + "/runs/" + runID
	s.releaseWant(202, "POST", path+"/start", sandboxWriter, map[string]bool{"confirm_external_write": true})
	return path
}

func TestPostgresRudySandboxTestSite(t *testing.T) {
	s, site := newSandboxTicketSiteFixture(t, true)
	options := s.releaseWant(200, "GET", s.path+"/options", sandboxWriter, nil)
	if !strings.Contains(string(options.body), `"id":"ticket-test"`) || strings.Contains(string(options.body), sandboxFixtureCredential) ||
		strings.Contains(string(options.body), "CORGI_SANDBOX_SITE_FIXTURE") {
		t.Fatalf("options did not expose only the scoped destination: %s", options.body)
	}
	req := sandboxTicketRequest()
	req.TestSiteID = "unconfigured"
	s.releaseWant(404, "POST", s.path+"/runs", sandboxWriter, req)
	req.TestSiteID = "ticket-test"
	s.releaseWant(404, "POST", strings.Replace(s.path, "/workspaces/alpha/", "/workspaces/beta/", 1)+"/runs", sandboxWriter, req)
	req.Cases[0].CreateTicket = false
	s.releaseWant(400, "POST", s.path+"/runs", sandboxWriter, req)
	req.Cases[0].CreateTicket = true
	s.register(sandboxA, s.a)
	if old := s.prepare(req); old.Reason != "worker_test_site_unsupported" {
		t.Fatalf("the old Worker was offered a real write: %+v", old)
	}
	req.PreflightKey += "-current"
	s.register(sandboxA, s.a, rudysandbox.TicketCapability)
	run := s.prepare(req)
	if run.Status != "prepared" || run.ToolMode != "test_site" || len(run.Tickets) != 1 || run.Tickets[0].State != "not_sent" || site.posts.Load() != 0 {
		t.Fatalf("preview did not disclose an unexecuted write: %+v", run)
	}
	if repeat := s.prepare(req); repeat.ID != run.ID {
		t.Fatalf("repeated preflight produced a new run: %s", repeat.ID)
	}
	changed := req
	changed.ModelID = "other-model"
	checkFault(t, s.releaseWant(409, "POST", s.path+"/runs", sandboxWriter, changed), errConflict.Code)
	path := s.path + "/runs/" + run.ID
	checkFault(t, s.releaseWant(409, "POST", path+"/start", sandboxWriter, nil), errSandboxWriteConfirmation.Code)
	s.releaseWant(403, "POST", path+"/start", "sandbox-peer", map[string]bool{"confirm_external_write": true})
	s.startTicketRun(run.ID)
	s.startTicketRun(run.ID)
	claim := rudysandbox.Claim{ClaimID: "ticket-claim"}
	nodePath := sandboxNodePath(sandboxA)
	a := unpack[rudysandbox.Assignment](t, s.want(200, "POST", nodePath+"/claim", s.a, "", claim))
	caseID := a.Cases[0].ID
	toolPath := nodePath + "/runs/" + a.RunID + "/ticket"
	call := rudysandbox.TicketCall{Claim: claim, CaseID: caseID}
	checkFault(t, s.want(409, "POST", toolPath, s.a, "", call), errSandboxTicketNotCalled.Code)
	checkFault(t, s.want(404, "POST", sandboxNodePath(sandboxB)+"/runs/"+a.RunID+"/ticket", s.b, "", call), "not_found")
	request, err := a.Chat(a.Cases[0])
	if err != nil {
		t.Fatal(err)
	}
	digest, err := rudysandbox.RequestDigest(request)
	if err != nil {
		t.Fatal(err)
	}
	s.want(200, "POST", nodePath+"/runs/"+a.RunID+"/model", s.a, "", rudysandbox.ModelCall{Claim: claim, CaseID: caseID, SHA256: digest})
	call.CaseID = "other-case"
	checkFault(t, s.want(409, "POST", toolPath, s.a, "", call), errSandboxTicketNotCalled.Code)
	call.CaseID = caseID
	response := make(chan wireResponse, 1)
	go func() { out, _ := s.exchange("POST", toolPath, s.a, "", call); response <- out }()
	var workID string
	select {
	case workID = <-site.started:
	case <-time.After(2 * time.Second):
		t.Fatal("configured site did not receive the verified tool call")
	}
	if workID != run.ID+"/"+caseID {
		t.Fatalf("write was not bound to the original work: %s", workID)
	}
	checkFault(t, s.want(409, "POST", toolPath, s.a, "", call), errSandboxTicketBusy.Code)
	if answer := <-response; answer.code != http.StatusOK || unpack[rudysandbox.TicketAnswer](t, answer).Status != "pending_confirmation" {
		t.Fatalf("lost response was not marked pending: %+v", answer)
	}
	if again := unpack[rudysandbox.TicketAnswer](t, s.want(200, "POST", toolPath, s.a, "", call)); again.Status != "pending_confirmation" ||
		site.posts.Load() != 1 || site.lookups.Load() != 1 {
		t.Fatalf("resend contacted the site again: %+v", again)
	}
	if err := s.g.evaluationTx(context.Background(), func(op *operation) error {
		if _, err := op.exec(`UPDATE gateway_rudy_sandbox_runs SET deadline=$2 WHERE id=$1`, run.ID, op.now); err != nil {
			return err
		}
		return op.expireRudySandbox()
	}); err != nil {
		t.Fatal(err)
	}
	if expired := s.read(run.ID); expired.Status != "expired" || expired.Cleanup.Gateway != "released" ||
		expired.Cleanup.Worker != "unconfirmed" || expired.Cleanup.External != "unconfirmed" || expired.Tickets[0].WorkID != workID {
		t.Fatalf("expiry lost the independent cleanup or work states: %+v", expired)
	}
	s.want(200, "POST", nodePath+"/runs/"+run.ID+"/finish", s.a, "", rudysandbox.Finish{Claim: claim, DraftSHA256: a.Draft.SHA256})
	ticketPath := path + "/tickets/" + caseID
	s.releaseWant(403, "POST", ticketPath+"/reconcile", "sandbox-view", nil)
	s.releaseWant(404, "POST", ticketPath+"/reconcile", "sandbox-other", nil)
	unknown := unpack[sandboxTicketView](t, s.releaseWant(200, "POST", ticketPath+"/reconcile", sandboxWriter, nil))
	if unknown.State != "pending_confirmation" || unknown.ReconciledAt == nil || site.posts.Load() != 1 {
		t.Fatalf("missing ticket was treated as permission to create: %+v", unknown)
	}
	site.notVisible.Store(false)
	for range 2 {
		receipt := s.releaseWant(200, "POST", ticketPath+"/reconcile", sandboxWriter, nil)
		item := unpack[sandboxTicketView](t, receipt)
		if item.TicketID != "TEST-TICKET-42" || item.WorkID != workID || item.Cleanup != "pending" ||
			strings.Contains(string(receipt.body), sandboxFixtureCredential) || strings.Contains(string(receipt.body), "synthetic-site-private-data") {
			t.Fatalf("reconciliation did not return the original sanitized receipt: %s", receipt.body)
		}
	}
	if site.lookups.Load() != 3 || site.posts.Load() != 1 {
		t.Fatal("replaying a reconciled operation caused additional traffic")
	}
	checkFault(t, s.releaseWant(409, "POST", ticketPath+"/cleanup", sandboxWriter, nil), errSandboxCleanupConfirmation.Code)
	clean := map[string]bool{"confirm_cleanup": true}
	s.releaseWant(403, "POST", ticketPath+"/cleanup", "sandbox-view", clean)
	for _, want := range []string{"failed", "deleted", "deleted"} {
		item := unpack[sandboxTicketView](t, s.releaseWant(200, "POST", ticketPath+"/cleanup", "sandbox-peer", clean))
		if item.Cleanup != want || item.TicketID != "TEST-TICKET-42" {
			t.Fatalf("cleanup should preserve the ticket ID and report %q: %+v", want, item)
		}
	}
	current := s.read(run.ID)
	if current.Evidence != "not_verified" || current.Cleanup.External != "deleted" || current.Cleanup.Worker != "released" ||
		current.Cases[0].Assertions[1].Outcome != "passed" || site.deletes.Load() != 2 || site.posts.Load() != 1 {
		t.Fatalf("cleanup or expired execution evidence was lost: %+v", current)
	}
	if err := s.g.evaluationTx(context.Background(), func(op *operation) error {
		var count int
		err := op.row(`SELECT count(*) FROM gateway_audit WHERE request_id=$1 AND action='sandbox.ticket.cleanup.result'
			AND actor_id='sandbox-peer' AND workspace_id=$2 AND project_id=$3 AND tool_id='tickets.create'`,
			run.ID, sandboxWorkspace, sandboxProject).Scan(&count)
		if err == nil && count != 2 {
			t.Errorf("missing named cleanup audit results: %d", count)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestPostgresRudySandboxTestSiteToolPolicy(t *testing.T) {
	s, site := newSandboxTicketSiteFixture(t, false)
	s.runner(sandboxA, s.a, nil)
	s.register(sandboxA, s.a, rudysandbox.TicketCapability)
	for _, scenario := range []string{"skip-ticket", "unexpected-arguments"} {
		req := sandboxTicketRequest()
		req.PreflightKey = scenario
		req.Cases[0].Input = json.RawMessage(`{"scenario":"` + scenario + `"}`)
		run := s.prepare(req)
		s.startTicketRun(run.ID)
		result := s.complete(run.ID)
		if result.Evidence != "not_verified" || result.Tickets[0].State != "not_sent" || site.posts.Load() != 0 || site.lookups.Load() != 0 {
			t.Fatalf("unrequested or malformed tool call generated external evidence: %+v", result)
		}
	}
	site.notVisible.Store(false)
	req := sandboxTicketRequest()
	run := s.prepare(req)
	path := s.startTicketRun(run.ID)
	result := s.complete(run.ID)
	if !result.EvidenceCurrent || result.Evidence != "passed" || result.Cleanup.External != "retained" || site.posts.Load() != 1 || site.lookups.Load() != 1 {
		t.Fatalf("an authorized write did not preserve the result and configured retention: %+v", result)
	}
	checkFault(t, s.releaseWant(409, "POST", path+"/tickets/"+req.Cases[0].ID+"/cleanup", sandboxWriter,
		map[string]bool{"confirm_cleanup": true}), errSandboxTicketState.Code)
	if site.deletes.Load() != 0 {
		t.Fatal("cleanup was sent without site approval")
	}
}

type lostSandboxTicketReply struct{ lost atomic.Bool }

func (l *lostSandboxTicketReply) RoundTrip(r *http.Request) (*http.Response, error) {
	response, err := http.DefaultTransport.RoundTrip(r)
	if err == nil && response.StatusCode == http.StatusOK && strings.HasSuffix(r.URL.Path, "/ticket") && l.lost.CompareAndSwap(false, true) {
		response.Body.Close()
		return nil, errors.New("synthetic lost Gateway ticket response")
	}
	return response, err
}

func TestPostgresRudySandboxTicketBrowser(t *testing.T) {
	python := os.Getenv("GATEWAY_RUDY_SANDBOX_PLAYWRIGHT")
	if python == "" {
		t.Skip("set GATEWAY_RUDY_SANDBOX_PLAYWRIGHT to a Python executable with Playwright")
	}
	if _, err := os.Stat("../../ui/admin/dist/index.html"); err != nil {
		t.Fatal("build the Admin UI before running the browser acceptance")
	}
	s, site := newSandboxTicketSiteFixture(t, true)
	site.revealAfterLookup.Store(true)
	lost := &lostSandboxTicketReply{}
	s.runner(sandboxA, s.a, lost)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, python, "-I", filepath.Join("testdata", "rudy_sandbox_ticket_browser.py"), s.base, s.resource, site.server.URL+"/tickets", sandboxProject)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Playwright failed (%v):\n%s", err, output)
	}
	if !lost.lost.Load() || site.posts.Load() != 1 || site.lookups.Load() != 2 || site.deletes.Load() != 2 {
		t.Fatalf("expected one write, two lookups and an explicit cleanup retry, got %d/%d/%d", site.posts.Load(), site.lookups.Load(), site.deletes.Load())
	}
}
