package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/rudysandbox"
)

const (
	rudyNotesHistory   = "/admin/workspaces/ws-notes/rudy"
	rudyRecordsHistory = "/admin/workspaces/ws-records/rudy"
	rudyHistoryPeer    = "rudy-history-peer"
	rudyHistoryAdmin   = "rudy-history-platform"
	rudyPrivatePrompt  = "私人提問 fixture private prompt"
	rudyPrivateAnswer  = "Rudy 實際回應 fixture private answer"
)

func historyRequest(t *testing.T, f fixture, client *http.Client, status int, method, path string, body any) wireResponse {
	t.Helper()
	_, result := enterpriseRequest(t, client, method, f.base+"/v1"+path, body, status)
	return result
}

func newRudyHistoryFixture(t *testing.T, ui http.Handler) rudyDiagnosisFixture {
	t.Helper()
	f := newRudyFixture(t, ui)
	for _, assignment := range []struct {
		subject, role, workspace string
	}{
		{rudyHistoryPeer, workbenchWorkspaceAdmin, "ws-notes"},
		{rudyHistoryAdmin, workbenchSuperadmin, ""},
	} {
		f.want(201, "PUT", "/admin/role-assignments/"+assignment.subject, testAdmin, "", map[string]any{
			"subject": assignment.subject, "role": assignment.role, "scope": Scope{WorkspaceID: assignment.workspace},
			"reason": "History fixture",
		})
	}
	return f
}

func historyConversation(t *testing.T, f rudyDiagnosisFixture, client *http.Client, root string, ref *rudyEvidenceRef) rudyConversation {
	t.Helper()
	path := root + "/conversations"
	if ref != nil && ref.ProjectID != "" {
		path += "?project_id=" + url.QueryEscape(ref.ProjectID)
	}
	return unpack[rudyConversation](t, historyRequest(t, f.fixture, client, 201, "POST", path, map[string]any{"evidence": ref}))
}

func historyOperation(t *testing.T, f rudyDiagnosisFixture, client *http.Client, action string, fn func(*operation) error) {
	t.Helper()
	r := httptest.NewRequest("GET", f.base+"/v1/admin/session", nil)
	for _, cookie := range client.Jar.Cookies(r.URL) {
		r.AddCookie(cookie)
	}
	if _, err := f.app.execute(r, gateSession, action, func(op *operation) (reply, error) {
		return reply{}, fn(op)
	}); err != nil {
		t.Fatal(err)
	}
}

func historyAppend(t *testing.T, f rudyDiagnosisFixture, client *http.Client, c rudyConversation, answer string, wantSaved bool) {
	t.Helper()
	historyOperation(t, f, client, "", func(op *operation) error {
		saved, err := op.appendRudyExchange(c.Scope, c.ID, "rudy-answer-1", rudyPrivatePrompt, answer)
		if saved != wantSaved {
			t.Errorf("append saved = %t, want %t", saved, wantSaved)
		}
		return err
	})
}

type historyPreview struct {
	Token   string              `json:"preview_token"`
	Summary rudyEvidenceSummary `json:"summary"`
}

func TestPostgresRudyHistoryHandoff(t *testing.T) {
	f := newRudyHistoryFixture(t, nil)
	owner, peer, limited := f.login(t, "rudy-reader"), f.login(t, rudyHistoryPeer), f.login(t, "rudy-ai")
	auditor := f.login(t, "rudy-auditor")
	read := func(client *http.Client, status int, method, path string, body any) wireResponse {
		t.Helper()
		if strings.HasPrefix(path, rudyNotesHistory+"/") && !strings.Contains(path, "?") {
			path += "?project_id=" + fixturePrNotes
		}
		return historyRequest(t, f.fixture, client, status, method, path, body)
	}
	ref := &rudyEvidenceRef{Kind: "task", ProjectID: fixturePrNotes, WorkID: "rudy-task", AttemptID: f.attempt}
	c := historyConversation(t, f, owner, rudyNotesHistory, ref)
	if c.Scope != (Scope{WorkspaceID: "ws-notes", ProjectID: fixturePrNotes}) {
		t.Fatalf("conversation did not retain the Project scope: %+v", c)
	}
	other := historyConversation(t, f, owner, rudyRecordsHistory, nil)
	path := rudyNotesHistory + "/conversations/" + c.ID
	otherPath := rudyRecordsHistory + "/conversations/" + other.ID
	for _, access := range []struct{ method, path string }{
		{"GET", path}, {"DELETE", path}, {"POST", path + "/handoff-preview"}, {"GET", path + "/evidence"},
	} {
		checkFault(t, read(peer, 404, access.method, access.path, nil), errNotFound.Code)
	}
	read(owner, 404, "GET", rudyRecordsHistory+"/conversations/"+c.ID, nil)
	read(owner, 404, "GET", path+"?project_id="+fixturePrOther, nil)
	historyRequest(t, f.fixture, owner, 404, "GET", path, nil)
	read(owner, 404, "GET", rudyNotesHistory+"/conversations/"+other.ID, nil)
	read(owner, 404, "POST", rudyRecordsHistory+"/conversations", map[string]any{"evidence": ref})
	read(owner, 400, "POST", rudyNotesHistory+"/conversations", map[string]any{"owner_id": "someone-else"})
	read(enterpriseBrowserClient(t), 401, "GET", path, nil)
	f.want(403, "GET", rudyNotesHistory+"/conversations", testAdmin, "", nil)
	for _, test := range []struct {
		actor *http.Client
		root  string
		ids   []string
	}{{owner, rudyNotesHistory, []string{c.ID}}, {owner, rudyRecordsHistory, []string{other.ID}}, {peer, rudyNotesHistory, nil}} {
		listed := unpack[map[string][]rudyConversation](t, read(test.actor, 200, "GET", test.root+"/conversations", nil))["conversations"]
		var ids []string
		for _, row := range listed {
			ids = append(ids, row.ID)
		}
		if !slices.Equal(ids, test.ids) {
			t.Fatalf("unexpected conversation list %v, want %v", ids, test.ids)
		}
	}
	historyAppend(t, f, peer, c, "untrusted peer", false)
	historyAppend(t, f, owner, c, rudyPrivateAnswer, true)
	historyAppend(t, f, owner, c, "a replay must preserve the first answer", true)
	historyOperation(t, f, owner, "", func(op *operation) error {
		question, answer, err := op.readRudyExchange(c.Scope, c.ID, "rudy-answer-1")
		if question != rudyPrivatePrompt || answer != rudyPrivateAnswer {
			t.Error("the chat replay bridge did not read the original exchange")
		}
		return err
	})
	var cipher []byte
	if err := f.app.db.QueryRow(`SELECT ciphertext FROM gateway_rudy_exchanges WHERE conversation_id=$1`, c.ID).Scan(&cipher); err != nil ||
		bytes.Contains(cipher, []byte(rudyPrivateAnswer)) || bytes.Contains(cipher, []byte(rudyPrivatePrompt)) {
		t.Fatal("exchange was not stored as ciphertext", err)
	}
	detail := unpack[struct {
		Exchanges []rudyConversationExchange `json:"exchanges"`
	}](t, read(owner, 200, "GET", path, nil))
	if len(detail.Exchanges) != 1 || detail.Exchanges[0].Answer != rudyPrivateAnswer || detail.Exchanges[0].Question != rudyPrivatePrompt {
		t.Fatal("conversation did not preserve the exact exchange once")
	}

	clean := func(result wireResponse) wireResponse {
		t.Helper()
		for _, forbidden := range []string{rudyPrivatePrompt, rudyPrivateAnswer, "private-result", "private-snapshot", c.ID, providerTestCredential} {
			if bytes.Contains(result.body, []byte(forbidden)) {
				t.Fatalf("handoff response exposed %q", forbidden)
			}
		}
		return result
	}
	preview := func() historyPreview {
		return unpack[historyPreview](t, clean(read(owner, 200, "POST", path+"/handoff-preview", nil)))
	}
	before := preview()
	if before.Summary.Evidence.ProjectID != fixturePrNotes || before.Summary.Evidence.AttemptID != f.attempt ||
		!slices.Contains(before.Summary.Results, rudyEvidenceFact{"reason_code", "provider_connect_failed"}) || len(before.Summary.Pending) == 0 {
		t.Fatalf("bad preview: %+v", before.Summary)
	}
	confirm := func(status int, token string) wireResponse {
		return clean(read(owner, status, "POST", path+"/handoffs", map[string]string{"preview_token": token}))
	}
	checkFault(t, confirm(409, ""), errRudyHandoffPreview.Code)
	checkFault(t, confirm(409, "tampered"), errRudyHandoffPreview.Code)
	second := historyConversation(t, f, owner, rudyNotesHistory, ref)
	checkFault(t, read(owner, 409, "POST", rudyNotesHistory+"/conversations/"+second.ID+"/handoffs", map[string]string{"preview_token": before.Token}), errRudyHandoffPreview.Code)
	ea3Exec(t, f.app.db, `UPDATE gateway_dispatch_attempts SET reason_code='provider_timeout' WHERE attempt_id=$1`, f.attempt)
	checkFault(t, confirm(409, before.Token), errRudyHandoffPreview.Code)
	current := preview()
	handoff := unpack[rudyHandoff](t, confirm(201, current.Token))
	handoffPath := rudyNotesHistory + "/handoffs/" + handoff.ID
	read(limited, 404, "GET", handoffPath, nil)
	read(auditor, 404, "GET", handoffPath, nil)
	read(owner, 404, "GET", rudyRecordsHistory+"/handoffs/"+handoff.ID, nil)
	read(owner, 404, "GET", handoffPath+"?project_id="+fixturePrOther, nil)
	read(enterpriseBrowserClient(t), 401, "GET", handoffPath, nil)
	if shared := unpack[rudyHandoff](t, clean(read(peer, 200, "GET", handoffPath, nil))); !slices.Contains(shared.Summary.Results, rudyEvidenceFact{"reason_code", "provider_timeout"}) {
		t.Fatalf("recipient received the old preview: %+v", shared)
	}
	ea3Exec(t, f.app.db, `UPDATE gateway_dispatch_attempts SET reason_code='provider_unavailable' WHERE attempt_id=$1`, f.attempt)
	if replay := unpack[rudyHandoff](t, confirm(200, current.Token)); replay.ID != handoff.ID {
		t.Fatal("retry created another handoff")
	}
	if shared := unpack[rudyHandoff](t, clean(read(peer, 200, "GET", handoffPath, nil))); !slices.Contains(shared.Summary.Results, rudyEvidenceFact{"reason_code", "provider_unavailable"}) {
		t.Fatalf("recipient did not get current evidence: %+v", shared)
	}
	read(owner, 204, "DELETE", path, nil)
	read(owner, 404, "GET", path, nil)
	read(owner, 404, "POST", path+"/handoff-preview", nil)
	read(owner, 200, "GET", otherPath, nil)
	historyAppend(t, f, owner, c, "late answer", false)
	historyOperation(t, f, owner, "", func(op *operation) error {
		_, _, err := op.readRudyExchange(c.Scope, c.ID, "rudy-answer-1")
		if err != errNotFound {
			t.Errorf("deleted exchange is replayable: %v", err)
		}
		return nil
	})
	var remaining int
	if err := f.app.db.QueryRow(`SELECT count(*) FROM gateway_rudy_exchanges WHERE conversation_id=$1`, c.ID).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatal("deleting a conversation retained a private exchange", err)
	}
	clean(read(peer, 200, "GET", handoffPath, nil))
	audit := unpack[auditEventPage](t, clean(read(auditor, 200, "GET", "/admin/audit/events?workspace_id=ws-notes&project_id="+fixturePrNotes+"&action=rudy.handoff.share", nil)))
	if len(audit.Events) != 1 || audit.Events[0].RequestID != handoff.ID || audit.Events[0].Actor == nil || audit.Events[0].Actor.Kind != "human" {
		t.Fatalf("handoff audit was removed or duplicated: %+v", audit.Events)
	}
	f.want(204, "POST", "/admin/role-assignments/"+rudyHistoryPeer+"/revoke", testAdmin, "", map[string]string{"reason": "History fixture"})
	// An admin session with no remaining authorization may be rejected by the session gate.
	historyRequest(t, f.fixture, peer, 403, "GET", handoffPath, nil)
}

func TestPostgresRudyHistoryGatewayAudit(t *testing.T) {
	f := newRudyHistoryFixture(t, nil)
	owner, low := f.login(t, rudyHistoryAdmin), f.login(t, "rudy-reader")
	read := func(client *http.Client, status int, method, path string, body any) wireResponse {
		t.Helper()
		return historyRequest(t, f.fixture, client, status, method, path, body)
	}
	upstream := httptest.NewServer(&rudyTestUpstream{})
	t.Cleanup(upstream.Close)
	state := unpack[rudyGatewayState](t, read(owner, 200, "PUT", rudyAdminPath, map[string]any{
		"provider_id": "history-gateway", "name": "History Gateway", "endpoint": upstream.URL + "/v1",
		"expected_version": 0, "credential": rudyTestKey,
	}))
	state = unpack[rudyGatewayState](t, read(owner, 200, "POST", rudyAdminPath+"/discover", map[string]int64{"expected_version": state.Draft.Version}))
	input := rudyVerificationRequest{ModelID: rudyModelA, ConnectionVersion: state.Draft.ConnectionVersion, HardLimitTokens: rudyVerificationLimit}
	body, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	verificationRequest, err := http.NewRequest("POST", f.base+"/v1"+rudyAdminPath+"/verifications", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	verificationRequest.Header.Set("Content-Type", "application/json")
	verificationRequest.Header.Set("Idempotency-Key", "history-verification")
	result, err := owner.Do(verificationRequest)
	if err != nil {
		t.Fatal(err)
	}
	var work rudyVerification
	decodeErr := json.NewDecoder(result.Body).Decode(&work)
	result.Body.Close()
	if result.StatusCode != http.StatusCreated || decodeErr != nil || work.Status != "succeeded" {
		t.Fatalf("fixture verification: HTTP %d %+v (%v)", result.StatusCode, work, decodeErr)
	}
	active := unpack[rudyGatewayState](t, read(owner, 200, "POST", rudyAdminPath+"/activate", map[string]any{
		"expected_version": state.Draft.Version, "work_id": work.ID, "confirmed": true,
	}))
	if active.Activation == nil || active.Activation.ConfirmedBy == "" {
		t.Fatal("fixture did not produce a named confirmation")
	}
	c := historyConversation(t, f, owner, rudyNotesHistory, &rudyEvidenceRef{Kind: "gateway", WorkID: work.ID})
	historyAppend(t, f, owner, c, rudyPrivateAnswer, true)
	path := rudyNotesHistory + "/conversations/" + c.ID
	preview := unpack[historyPreview](t, read(owner, 200, "POST", path+"/handoff-preview", nil))
	handoff := unpack[rudyHandoff](t, read(owner, 201, "POST", path+"/handoffs", map[string]string{"preview_token": preview.Token}))
	read(low, 404, "GET", rudyNotesHistory+"/handoffs/"+handoff.ID, nil)
	read(owner, 204, "DELETE", path, nil)
	read(owner, 200, "GET", rudyNotesHistory+"/handoffs/"+handoff.ID, nil)
	read(owner, 200, "GET", rudyAdminPath+"/verifications/"+work.ID, nil)
	audit := read(owner, 200, "GET", "/admin/audit/events?action=rudy.gateway.activate", nil)
	events := unpack[auditEventPage](t, audit).Events
	if len(events) != 1 || events[0].Actor == nil || events[0].Actor.ID != active.Activation.ConfirmedBy ||
		events[0].RequestID != work.ID || events[0].DraftVersion != active.Activation.DraftVersion || bytes.Contains(audit.body, []byte(rudyPrivateAnswer)) {
		t.Fatalf("deletion affected formal confirmation audit: %s", audit.body)
	}
}

func TestPostgresRudyHistorySandbox(t *testing.T) {
	s := newSandboxFixture(t, "skill")
	s.register(sandboxA, s.a)
	run := s.prepare(sandboxRequest(sandboxA, 200000))
	s.releaseWant(202, "POST", s.path+"/runs/"+run.ID+"/start", sandboxWriter, nil)
	claim := rudysandbox.Claim{ClaimID: "history-sandbox-claim"}
	node := sandboxNodePath(sandboxA)
	assignment := unpack[rudysandbox.Assignment](t, s.want(200, "POST", node+"/claim", s.a, "", claim))
	if err := s.g.evaluationTx(context.Background(), func(op *operation) error {
		if _, err := op.exec(`UPDATE gateway_rudy_sandbox_runs SET deadline=$2 WHERE id=$1`, run.ID, op.now); err != nil {
			return err
		}
		return op.expireRudySandbox()
	}); err != nil {
		t.Fatal(err)
	}
	root := "/admin/workspaces/" + sandboxWorkspace + "/rudy"
	const projectQuery = "?project_id=" + sandboxProject
	c := unpack[rudyConversation](t, s.releaseWant(201, "POST", root+"/conversations"+projectQuery, sandboxWriter, map[string]any{"evidence": rudyEvidenceRef{
		Kind: "sandbox", WorkID: run.ID,
	}}))
	path := root + "/conversations/" + c.ID
	preview := unpack[historyPreview](t, s.releaseWant(200, "POST", path+"/handoff-preview"+projectQuery, sandboxWriter, nil))
	if !slices.Contains(preview.Summary.Results, rudyEvidenceFact{"status", "expired"}) ||
		!slices.Contains(preview.Summary.Results, rudyEvidenceFact{"worker_cleanup", "unconfirmed"}) ||
		preview.Summary.SandboxSource == nil || preview.Summary.SandboxSource.ResourceID != s.resource || preview.Summary.SandboxSource.Scope != run.Scope {
		t.Fatalf("handoff lost timeout or cleanup evidence: %+v", preview.Summary)
	}
	handoff := unpack[rudyHandoff](t, s.releaseWant(201, "POST", path+"/handoffs"+projectQuery, sandboxWriter, map[string]string{"preview_token": preview.Token}))
	sharePath := root + "/handoffs/" + handoff.ID + projectQuery
	s.releaseWant(404, "GET", sharePath, "sandbox-other", nil)
	s.releaseWant(200, "GET", sharePath, "sandbox-peer", nil)
	s.releaseWant(204, "DELETE", path+projectQuery, sandboxWriter, nil)
	s.want(200, "POST", node+"/runs/"+run.ID+"/finish", s.a, "", rudysandbox.Finish{Claim: claim, DraftSHA256: assignment.Draft.SHA256})
	shared := unpack[rudyHandoff](t, s.releaseWant(200, "GET", sharePath, "sandbox-peer", nil))
	if !slices.Contains(shared.Summary.Results, rudyEvidenceFact{"worker_cleanup", "released"}) ||
		!slices.Contains(shared.Summary.Results, rudyEvidenceFact{"status", "expired"}) {
		t.Fatalf("handoff did not refresh cleanup independently of the result: %+v", shared.Summary)
	}
}

func TestPostgresRudyChatHistoryBrowser(t *testing.T) {
	python := os.Getenv("GATEWAY_RUDY_HISTORY_PLAYWRIGHT")
	if python == "" {
		t.Skip("set GATEWAY_RUDY_HISTORY_PLAYWRIGHT to a Python executable with Playwright")
	}
	if _, err := os.Stat("../../ui/admin/dist/index.html"); err != nil {
		t.Fatal("build the Admin UI before running the browser acceptance")
	}
	f := newRudyHistoryFixture(t, http.FileServer(http.Dir("../../ui/admin/dist")))
	admin := rudyChatFixtureAdmin(f)
	upstream := &rudyChatFixtureProvider{}
	const provider = "browser-history-support"
	rudyChatRegisterProvider(f.fixture, provider, chatFixtureEndpoint(t, upstream))
	settings := rudyChatAdminPath + "/settings"
	check := unpack[rudyChatModelCheck](t, chatWant(f.fixture, admin, 201, "POST", settings+"/verifications", "verify-browser-history", map[string]any{
		"provider_id": provider, "model_id": chatFixtureModel, "hard_limit_tokens": rudyVerificationLimit,
	}))
	chatWant(f.fixture, admin, 200, "PUT", settings, "", map[string]any{"expected_version": 0, "confirmed": true,
		"routes": []rudyChatRoute{{ProviderModelRef: check.ProviderModelRef, VerificationWorkID: check.ID, DataPolicy: rudyChatWorkspace}},
	})
	f.want(200, "PUT", "/admin/workspaces/ws-notes/provider-grants/"+provider, testAdmin, "", map[string]bool{"enabled": true})
	peer, low := f.login(t, rudyHistoryPeer), f.login(t, "rudy-ai")
	endpoint, err := url.Parse(f.base + "/v1/admin/session")
	if err != nil {
		t.Fatal(err)
	}
	tokens := map[string]string{"answer": chatFixtureAnswer}
	for name, client := range map[string]*http.Client{"peer": peer, "limited": low} {
		for _, cookie := range client.Jar.Cookies(endpoint) {
			if cookie.Name == adminCookie {
				tokens[name] = cookie.Value
			}
		}
		if tokens[name] == "" {
			t.Fatal("fixture did not issue a browser session")
		}
	}
	f.idp.workbenchIdentity("rudy-reader", nil)
	secrets, err := json.Marshal(tokens)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, python, "-I", filepath.Join("testdata", "rudy_history_browser.py"), f.base, fixturePrNotes)
	cmd.Stdin = bytes.NewReader(secrets)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Playwright: %v\n%s", err, output)
	} else {
		t.Log(string(output))
	}
	if upstream.chats.Load() != 2 {
		t.Fatal("the two browser questions should dispatch exactly two model calls")
	}
}
