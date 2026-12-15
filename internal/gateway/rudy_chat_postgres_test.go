package gateway

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const rudyChatAdminPath = "/admin/rudy/chat"
const chatFixtureModel = "fixture/support"
const chatFixtureAnswer = "請核對這筆工作的上游連線與授權。"

type rudyChatFixtureProvider struct {
	probeFails bool
	chatFails  bool
	chats      atomic.Int32
	probes     atomic.Int32
	requests   chan string
	pause      chan struct{}
}

func (p *rudyChatFixtureProvider) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+rudyTestKey {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if r.Method == http.MethodGet && r.URL.Path == "/v1/models" {
		fmt.Fprintf(w, `{"data":[{"id":%q}]}`, chatFixtureModel)
		return
	}
	var call struct {
		Model    string            `json:"model"`
		Max      int               `json:"max_tokens"`
		N        int               `json:"n"`
		Stream   bool              `json:"stream"`
		Messages []rudyChatMessage `json:"messages"`
	}
	if r.URL.Path != "/v1/chat/completions" || json.NewDecoder(r.Body).Decode(&call) != nil ||
		call.Model != chatFixtureModel || call.N != 1 || call.Stream {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	input := 7
	if call.Max == rudyVerificationOutput && len(call.Messages) == 1 && call.Messages[0].Content == rudyVerificationPrompt {
		p.probes.Add(1)
		if p.probeFails {
			w.WriteHeader(http.StatusGatewayTimeout)
			return
		}
	} else if call.Max == rudyChatOutputLimit && len(call.Messages) == 2 && call.Messages[0].Role == "system" && call.Messages[1].Role == "user" {
		p.chats.Add(1)
		if p.requests != nil {
			p.requests <- call.Messages[1].Content
		}
		if p.pause != nil {
			select {
			case <-p.pause:
			case <-r.Context().Done():
				return
			}
		}
		if p.chatFails {
			w.WriteHeader(http.StatusGatewayTimeout)
			return
		}
		input = 550
	} else {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	fmt.Fprintf(w, `{"model":%q,"choices":[{"message":{"role":"assistant","content":%q}}],"usage":{"prompt_tokens":%d,"completion_tokens":14}}`,
		call.Model, chatFixtureAnswer, input)
}

func chatFixtureEndpoint(t *testing.T, p *rudyChatFixtureProvider) string {
	t.Helper()
	s := httptest.NewServer(p)
	t.Cleanup(s.Close)
	return s.URL + "/v1"
}

func rudyChatRegisterProvider(f fixture, id, endpoint string) {
	f.t.Helper()
	f.want(200, "PUT", providerAdminPath+"/"+id, testAdmin, "", map[string]any{
		"kind": providerOpenAI, "name": id, "endpoint": endpoint, "enabled": true, "expected_version": 0, "credential": rudyTestKey,
	})
	f.want(200, "POST", providerAdminPath+"/"+id+"/sync", testAdmin, "", nil)
}

func rudyChatFixtureAdmin(f rudyDiagnosisFixture) *http.Client {
	f.t.Helper()
	f.want(201, "PUT", "/admin/role-assignments/rudy-chat-owner", testAdmin, "", map[string]any{
		"subject": "chat-owner", "role": workbenchSuperadmin, "scope": Scope{}, "reason": "fixture",
	})
	return f.login(f.t, "chat-owner")
}

func rudyChatFixtureTarget(f rudyDiagnosisFixture, admin *http.Client) rudyVerification {
	f.t.Helper()
	endpoint := chatFixtureEndpoint(f.t, &rudyChatFixtureProvider{probeFails: true})
	_, draft := enterpriseRequest(f.t, admin, "PUT", f.base+"/v1"+rudyAdminPath, map[string]any{
		"provider_id": "tested-target", "name": "Tested target", "endpoint": endpoint, "credential": rudyTestKey, "expected_version": 0,
	}, 200)
	version := unpack[rudyGatewayState](f.t, draft).Draft.Version
	_, discovery := enterpriseRequest(f.t, admin, "POST", f.base+"/v1"+rudyAdminPath+"/discover", map[string]int64{"expected_version": version}, 200)
	work := unpack[rudyGatewayState](f.t, discovery).Draft
	return unpack[rudyVerification](f.t, chatWant(f.fixture, admin, 201, "POST", rudyAdminPath+"/verifications", "failed-target",
		rudyVerificationRequest{ModelID: chatFixtureModel, ConnectionVersion: work.ConnectionVersion, HardLimitTokens: rudyVerificationLimit}))
}

func chatExchange(f fixture, client *http.Client, method, path, key string, input any) (wireResponse, error) {
	var body []byte
	if input != nil {
		var err error
		body, err = json.Marshal(input)
		if err != nil {
			return wireResponse{}, err
		}
	}
	r, err := http.NewRequest(method, f.base+"/v1"+path, bytes.NewReader(body))
	if err != nil {
		return wireResponse{}, err
	}
	r.Header.Set("Content-Type", "application/json")
	if key != "" {
		r.Header.Set("Idempotency-Key", key)
	}
	res, err := client.Do(r)
	if err != nil {
		return wireResponse{}, err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	return wireResponse{res.StatusCode, data}, err
}

func chatWant(f fixture, client *http.Client, status int, method, path, key string, input any) wireResponse {
	f.t.Helper()
	wire, err := chatExchange(f, client, method, path, key, input)
	if err != nil || wire.code != status {
		f.t.Fatalf("%s %s got %d %s (%v), want %d", method, path, wire.code, wire.body, err, status)
	}
	if bytes.Contains(wire.body, []byte(rudyTestKey)) {
		f.t.Fatal("API returned the fixture credential")
	}
	return wire
}

func TestPostgresRudyChat(t *testing.T) {
	f := newRudyFixture(t, nil)
	admin := rudyChatFixtureAdmin(f)
	reader := f.login(t, "rudy-reader")
	const turns = rudyChatAdminPath + "/turns"
	const settings = rudyChatAdminPath + "/settings"
	initial := unpack[rudyChatState](t, chatWant(f.fixture, admin, 200, "GET", rudyChatAdminPath, "", nil))
	if initial.Guidance == nil || initial.Guidance.Code != "no_support_model" || initial.Guidance.Action != "support_settings" || initial.Plan.HardLimitTokens != 0 {
		t.Fatalf("no-model guide: %+v", initial)
	}
	target := rudyChatFixtureTarget(f, admin)
	zero, limit := int64(0), int64(2*rudyChatCallLimit)
	question := rudyChatRequest{Question: "為什麼指定目標失敗？", HardLimitTokens: &zero,
		Context: rudyChatContext{Page: "rudy", VerificationWorkID: target.ID}}
	offline := unpack[rudyChatTurn](t, chatWant(f.fixture, admin, 201, "POST", turns, "offline", question))
	if offline.Guidance == nil || offline.Usage.AccountedTokens != 0 || offline.References.Target == nil || offline.References.Target.Status != "failed" {
		t.Fatalf("offline evidence: %+v", offline)
	}
	primary := &rudyChatFixtureProvider{chatFails: true, requests: make(chan string, 8), pause: make(chan struct{}, 8)}
	backup := &rudyChatFixtureProvider{requests: make(chan string, 8)}
	rudyChatRegisterProvider(f.fixture, "support-primary", chatFixtureEndpoint(t, primary))
	backupEndpoint := chatFixtureEndpoint(t, backup)
	rudyChatRegisterProvider(f.fixture, "support-backup", backupEndpoint)
	verify := func(provider string) rudyChatRoute {
		input := map[string]any{"provider_id": provider, "model_id": chatFixtureModel, "hard_limit_tokens": rudyVerificationLimit}
		check := unpack[rudyChatModelCheck](t, chatWant(f.fixture, admin, 201, "POST", settings+"/verifications", provider, input))
		if check.Status != "succeeded" || check.AccountedTokens != 21 {
			t.Fatalf("connection evidence: %+v", check)
		}
		return rudyChatRoute{ProviderModelRef: check.ProviderModelRef, VerificationWorkID: check.ID, DataPolicy: rudyChatWorkspace}
	}
	routes := []rudyChatRoute{verify("support-primary"), verify("support-backup")}
	chatWant(f.fixture, admin, 200, "PUT", settings, "", map[string]any{"expected_version": 0, "routes": routes, "confirmed": true})
	for _, route := range routes {
		f.want(200, "PUT", "/admin/workspaces/ws-notes/provider-grants/"+route.ProviderID, testAdmin, "", map[string]bool{"enabled": true})
	}
	validation := unpack[rudyGatewayState](t, chatWant(f.fixture, admin, 200, "GET", rudyAdminPath, "", nil)).Quota.RemainingTokens
	if validation != rudyValidationDailyTokens-rudyVerificationLimit-42 {
		t.Fatalf("verification reservation is not shared: %d", validation)
	}
	question.HardLimitTokens = &limit
	rejected := question
	rejected.HardLimitTokens = &zero
	chatWant(f.fixture, admin, 409, "POST", turns, "unapproved", rejected)
	rejected = question
	rejected.Question = "Authorization: Bearer " + rudyTestKey
	chatWant(f.fixture, admin, 400, "POST", turns, "credential", rejected)

	primary.pause <- struct{}{}
	answer := unpack[rudyChatTurn](t, chatWant(f.fixture, admin, 201, "POST", turns, "explain-target", question))
	if answer.Status != "answered" || answer.Answer != chatFixtureAnswer || answer.References.Target == nil ||
		answer.References.Target.WorkID != target.ID || answer.References.Target.Status != "failed" || answer.References.Target.ReasonCode != "provider_timeout" ||
		len(answer.Attempts) != 2 || answer.Attempts[0].ReasonCode != "provider_timeout" || answer.Attempts[1].ProviderID != "support-backup" ||
		answer.Usage.Status != "unknown" || answer.Usage.AccountedTokens != rudyChatCallLimit+564 {
		t.Fatalf("fallback receipt: %+v", answer)
	}
	for _, prompt := range []string{<-primary.requests, <-backup.requests} {
		if strings.Contains(prompt, rudyTestKey) || !strings.Contains(prompt, target.ID) || !strings.Contains(prompt, `"status":"failed"`) ||
			strings.Contains(prompt, `"endpoint"`) || !strings.Contains(prompt, question.Question) {
			t.Fatalf("unexpected model context: %s", prompt)
		}
	}
	replay := unpack[rudyChatTurn](t, chatWant(f.fixture, admin, 200, "POST", turns, "explain-target", question))
	if replay.WorkID != answer.WorkID || backup.chats.Load() != 1 || primary.chats.Load() != 1 {
		t.Fatal("same-key replay sent another model call")
	}
	chatWant(f.fixture, admin, 409, "POST", turns, "repeat-unknown", question)
	chatWant(f.fixture, reader, 404, "GET", turns+"/"+answer.WorkID, "", nil)
	chatWant(f.fixture, reader, 404, "GET", rudyChatAdminPath+"?workspace_id=ws-private", "", nil)
	currentTarget := unpack[rudyVerification](t, chatWant(f.fixture, admin, 200, "GET", rudyAdminPath+"/verifications/"+target.ID, "", nil))
	if currentTarget.Status != "failed" || currentTarget.ErrorCode != "provider_timeout" {
		t.Fatalf("support answer changed target evidence: %+v", currentTarget)
	}

	scoped := rudyChatRequest{Scope: Scope{WorkspaceID: "ws-notes", ProjectID: fixturePrNotes}, HardLimitTokens: &limit,
		Question: "這個 Attempt 為何失敗？", Context: rudyChatContext{Page: "tasks", TaskID: "rudy-task", AttemptID: f.attempt}}
	type result struct {
		wire wireResponse
		err  error
	}
	finished := make(chan result, 1)
	go func() {
		wire, err := chatExchange(f.fixture, reader, "POST", turns, "scoped", scoped)
		finished <- result{wire, err}
	}()
	select {
	case prompt := <-primary.requests:
		if !strings.Contains(prompt, f.attempt) || !strings.Contains(prompt, `"policy_version":1`) || strings.Contains(prompt, "private-snapshot") || strings.Contains(prompt, "private-result") {
			t.Fatalf("unexpected scoped metadata: %s", prompt)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("primary did not start")
	}
	accepted := unpack[rudyChatTurn](t, chatWant(f.fixture, reader, 202, "POST", turns, "scoped", scoped))
	f.want(200, "PUT", "/admin/workspaces/ws-notes/provider-grants/support-backup", testAdmin, "", map[string]bool{"enabled": false})
	primary.pause <- struct{}{}
	completed := <-finished
	if completed.err != nil || completed.wire.code != 201 {
		t.Fatalf("scoped turn: %d %s %v", completed.wire.code, completed.wire.body, completed.err)
	}
	guidance := unpack[rudyChatTurn](t, completed.wire)
	if guidance.WorkID != accepted.WorkID || guidance.Status != "guidance" || len(guidance.Attempts) != 2 ||
		guidance.Attempts[1].ReasonCode != "data_policy_denied" || guidance.Usage.AccountedTokens != rudyChatCallLimit || backup.chats.Load() != 1 {
		t.Fatalf("backup did not recheck the revoked grant: %+v", guidance)
	}
	if quota := unpack[rudyGatewayState](t, chatWant(f.fixture, admin, 200, "GET", rudyAdminPath, "", nil)).Quota.RemainingTokens; quota != validation {
		t.Fatalf("chat drew from platform validation quota: %d", quota)
	}
	// Rotation invalidates the proof, even when endpoint and model ID stay constant.
	f.want(200, "PUT", providerAdminPath+"/support-backup", testAdmin, "", map[string]any{
		"kind": providerOpenAI, "name": "Backup", "endpoint": backupEndpoint, "enabled": true, "expected_version": 1, "credential": rudyTestKey,
	})
	f.want(200, "POST", providerAdminPath+"/support-backup/sync", testAdmin, "", nil)
	chatWant(f.fixture, admin, 409, "PUT", settings, "", map[string]any{"expected_version": 1, "routes": routes, "confirmed": true})

	db, err := sql.Open("postgres", f.config.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var ledger, audit, exposed int
	if err := db.QueryRow(`SELECT
		(SELECT count(*) FROM gateway_model_ledger),
		(SELECT count(*) FROM gateway_audit WHERE action='rudy.chat.finish' AND request_id=$1),
		(SELECT count(*) FROM gateway_audit WHERE request_id=$1 AND (reason LIKE $2 OR reason LIKE $3))`,
		answer.WorkID, "%"+question.Question+"%", "%"+chatFixtureAnswer+"%").Scan(&ledger, &audit, &exposed); err != nil || ledger != 0 || audit != 1 || exposed != 0 {
		t.Fatalf("ledger=%d audit=%d private audit rows=%d err=%v", ledger, audit, exposed, err)
	}
	ea3Exec(t, db, `DELETE FROM gateway_rudy_chat_content WHERE work_id=$1`, answer.WorkID)
	chatWant(f.fixture, admin, 404, "GET", turns+"/"+answer.WorkID, "", nil)
	chatWant(f.fixture, admin, 404, "POST", turns, "explain-target", question)
	if err := db.QueryRow(`SELECT count(*) FROM gateway_audit WHERE action='rudy.chat.finish' AND request_id=$1`, answer.WorkID).Scan(&audit); err != nil || audit != 1 {
		t.Fatalf("private deletion lost the audit: %d, %v", audit, err)
	}
	ea3Exec(t, db, `UPDATE gateway_rudy_chat_turns SET accounted_tokens=$2,hard_limit_tokens=$2 WHERE id=$1`, guidance.WorkID, rudyChatDailyTokens)
	question.Question = "配額用盡後可以送出嗎？"
	chatWant(f.fixture, admin, 409, "POST", turns, "exhausted", question)
	if primary.chats.Load() != 2 || backup.chats.Load() != 1 {
		t.Fatal("denied request reached the provider")
	}
}

func TestPostgresRudyChatBrowser(t *testing.T) {
	adminDir, python := os.Getenv("GATEWAY_TEST_RUDY_ADMIN_DIR"), os.Getenv("GATEWAY_TEST_BROWSER_PYTHON")
	if adminDir == "" || python == "" {
		t.Skip("set GATEWAY_TEST_RUDY_ADMIN_DIR and GATEWAY_TEST_BROWSER_PYTHON")
	}
	if _, err := os.Stat(filepath.Join(adminDir, "index.html")); err != nil {
		t.Fatal(err)
	}
	f := newRudyFixture(t, http.FileServer(http.Dir(adminDir)))
	admin := rudyChatFixtureAdmin(f)
	target := rudyChatFixtureTarget(f, admin)
	primary, backup := &rudyChatFixtureProvider{chatFails: true}, &rudyChatFixtureProvider{}
	rudyChatRegisterProvider(f.fixture, "support-primary", chatFixtureEndpoint(t, primary))
	rudyChatRegisterProvider(f.fixture, "support-backup", chatFixtureEndpoint(t, backup))
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, python, "-B", "testdata/rudy_chat_browser.py", f.base+"/", target.ID)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Rudy chat browser: %v\n%s", err, output)
	} else {
		t.Logf("%s", output)
	}
	if primary.chats.Load() != 1 || backup.chats.Load() != 1 || primary.probes.Load() != 1 || backup.probes.Load() != 1 {
		t.Fatalf("browser calls primary=%d backup=%d checks=%d/%d", primary.chats.Load(), backup.chats.Load(), primary.probes.Load(), backup.probes.Load())
	}
}

func TestPostgresRudyChatHistoryIntegration(t *testing.T) {
	f := newRudyFixture(t, nil)
	admin := rudyChatFixtureAdmin(f)
	reader := f.login(t, "rudy-reader")
	upstream := &rudyChatFixtureProvider{requests: make(chan string, 2), pause: make(chan struct{}, 2)}
	rudyChatRegisterProvider(f.fixture, "history-support", chatFixtureEndpoint(t, upstream))
	const settings = rudyChatAdminPath + "/settings"
	const turns = rudyChatAdminPath + "/turns"
	const conversations = "/admin/workspaces/ws-notes/rudy/conversations"
	check := unpack[rudyChatModelCheck](t, chatWant(f.fixture, admin, 201, "POST", settings+"/verifications", "verify-history", map[string]any{
		"provider_id": "history-support", "model_id": chatFixtureModel, "hard_limit_tokens": rudyVerificationLimit,
	}))
	chatWant(f.fixture, admin, 200, "PUT", settings, "", map[string]any{"expected_version": 0, "confirmed": true,
		"routes": []rudyChatRoute{{ProviderModelRef: check.ProviderModelRef, VerificationWorkID: check.ID, DataPolicy: rudyChatWorkspace}},
	})
	f.want(200, "PUT", "/admin/workspaces/ws-notes/provider-grants/history-support", testAdmin, "", map[string]bool{"enabled": true})
	var history struct {
		ID        string `json:"conversation_id"`
		Exchanges []struct {
			WorkID   string `json:"work_id"`
			Question string `json:"question"`
			Answer   string `json:"answer"`
		} `json:"exchanges"`
	}
	const projectQuery = "?project_id=" + fixturePrNotes
	created := chatWant(f.fixture, reader, 201, "POST", conversations+projectQuery, "", map[string]any{})
	if err := json.Unmarshal(created.body, &history); err != nil || history.ID == "" {
		t.Fatalf("created conversation: %s (%v)", created.body, err)
	}
	path := conversations + "/" + history.ID + projectQuery
	limit := int64(rudyChatCallLimit)
	input := rudyChatRequest{Scope: Scope{WorkspaceID: "ws-notes", ProjectID: fixturePrNotes}, ConversationID: history.ID, HardLimitTokens: &limit,
		Question: "Workspace 目前有哪些設定？", Context: rudyChatContext{Page: "workbench"}}
	chatWant(f.fixture, admin, 404, "POST", turns, "foreign-conversation", input)
	wrongProject := input
	wrongProject.Scope.ProjectID = fixturePrOther
	chatWant(f.fixture, reader, 404, "POST", turns, "wrong-project-conversation", wrongProject)
	upstream.pause <- struct{}{}
	answer := unpack[rudyChatTurn](t, chatWant(f.fixture, reader, 201, "POST", turns, "save-exchange", input))
	<-upstream.requests
	chatWant(f.fixture, reader, 200, "POST", turns, "save-exchange", input)
	read := chatWant(f.fixture, reader, 200, "GET", path, "", nil)
	if err := json.Unmarshal(read.body, &history); err != nil || len(history.Exchanges) != 1 ||
		history.Exchanges[0].WorkID != answer.WorkID || history.Exchanges[0].Question != input.Question || history.Exchanges[0].Answer != chatFixtureAnswer {
		t.Fatalf("private history did not contain exactly one actual exchange: %s (%v)", read.body, err)
	}

	input.Question = "還有什麼要檢查？"
	finished := make(chan wireResponse, 1)
	go func() {
		response, _ := chatExchange(f.fixture, reader, "POST", turns, "delete-during-chat", input)
		finished <- response
	}()
	select {
	case <-upstream.requests:
	case <-time.After(5 * time.Second):
		t.Fatal("second question never reached the model")
	}
	second := unpack[rudyChatTurn](t, chatWant(f.fixture, reader, 202, "POST", turns, "delete-during-chat", input))
	chatWant(f.fixture, reader, 204, "DELETE", path, "", nil)
	upstream.pause <- struct{}{}
	if response := <-finished; response.code != http.StatusNotFound {
		t.Fatalf("late reply exposed deleted content: %d %s", response.code, response.body)
	}
	chatWant(f.fixture, reader, 404, "GET", path, "", nil)
	chatWant(f.fixture, reader, 404, "GET", turns+"/"+answer.WorkID, "", nil)
	chatWant(f.fixture, reader, 404, "GET", turns+"/"+second.WorkID, "", nil)
	db, err := sql.Open("postgres", f.config.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var exchanges, replay, receipts, audit int
	if err := db.QueryRow(`SELECT
		(SELECT count(*) FROM gateway_rudy_exchanges WHERE conversation_id=$1),
		(SELECT count(*) FROM gateway_rudy_chat_content WHERE conversation_id=$1),
		(SELECT count(*) FROM gateway_rudy_chat_turns WHERE id IN ($2,$3) AND status='answered' AND accounted_tokens=564),
		(SELECT count(*) FROM gateway_audit WHERE request_id IN ($2,$3) AND action='rudy.chat.finish')`,
		history.ID, answer.WorkID, second.WorkID).Scan(&exchanges, &replay, &receipts, &audit); err != nil || exchanges != 0 || replay != 0 || receipts != 2 || audit != 2 {
		t.Fatalf("conversation deletion exchanges=%d replay=%d receipts=%d audit=%d (%v)", exchanges, replay, receipts, audit, err)
	}
}
