package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	chatDraftEndpoint = "https://draft-gateway.example.invalid/v1"
	chatDraftKey      = "synthetic-q10-gateway-credential"
	chatDraftText     = "Synthetic draft instructions to keep in the resource library."
)

func saveChatGatewayDraft(f fixture, admin *http.Client, version int64) rudyGatewayDraft {
	f.t.Helper()
	input := map[string]any{"provider_id": "draft-provider", "name": "Draft Gateway", "endpoint": chatDraftEndpoint, "expected_version": version}
	if version == 0 {
		input["credential"] = chatDraftKey
	}
	return *unpack[rudyGatewayState](f.t, chatWant(f, admin, 200, "PUT", rudyAdminPath, "", input)).Draft
}

func createChatResourceDraft(f fixture, admin *http.Client, scope Scope, kind string) createdAgentResource {
	f.t.Helper()
	path := "/admin/agent-resources"
	if scope.ProjectID != "" {
		path = "/admin/workspaces/" + scope.WorkspaceID + "/projects/" + scope.ProjectID + "/agent-resources"
	}
	return unpack[createdAgentResource](f.t, chatWant(f, admin, 201, "POST", path, "", map[string]any{
		"kind": kind, "settings": AgentResourceSettings{Slug: "draft-" + kind, Name: "Draft " + kind,
			ContentFormat: "text/plain", TextBody: chatDraftText, RequiredTools: []string{}},
		"change_reason_code": "rudy_fixture", "idempotency_key": "draft-" + kind,
	}))
}

func TestPostgresRudyChatDraftContexts(t *testing.T) {
	f := newRudyFixture(t, nil)
	admin := rudyChatFixtureAdmin(f)
	reader := f.login(t, "rudy-reader")
	gateway := saveChatGatewayDraft(f.fixture, admin, 0)
	project := Scope{WorkspaceID: "ws-notes", ProjectID: fixturePrNotes}
	skill := createChatResourceDraft(f.fixture, admin, project, "skill")
	harness := createChatResourceDraft(f.fixture, admin, Scope{}, "harness")

	const settings = rudyChatAdminPath + "/settings"
	const turns = rudyChatAdminPath + "/turns"
	provider := &rudyChatFixtureProvider{requests: make(chan string, 4)}
	rudyChatRegisterProvider(f.fixture, "draft-support", chatFixtureEndpoint(t, provider))
	check := unpack[rudyChatModelCheck](t, chatWant(f.fixture, admin, 201, "POST", settings+"/verifications", "check-draft-support", map[string]any{
		"provider_id": "draft-support", "model_id": chatFixtureModel, "hard_limit_tokens": rudyVerificationLimit,
	}))
	chatWant(f.fixture, admin, 200, "PUT", settings, "", map[string]any{"expected_version": 0, "confirmed": true,
		"routes": []rudyChatRoute{{ProviderModelRef: check.ProviderModelRef, VerificationWorkID: check.ID, DataPolicy: rudyChatWorkspace}},
	})
	f.want(200, "PUT", "/admin/workspaces/ws-notes/provider-grants/draft-support", testAdmin, "", map[string]bool{"enabled": true})

	limit := int64(rudyChatCallLimit)
	question := rudyChatRequest{Question: "如何驗證這份草稿？", HardLimitTokens: &limit}
	gatewayQuestion := question
	gatewayQuestion.Context = rudyChatContext{Page: "rudy", GatewayDraftID: gateway.ID, DraftVersion: gateway.Version}
	projectQuestion := question
	projectQuestion.Scope = project
	projectQuestion.Context = rudyChatContext{Page: "agent-resources", ResourceID: skill.Resource.ResourceID, DraftVersion: skill.Draft.DraftVersion}
	companyQuestion := question
	companyQuestion.Context = rudyChatContext{Page: "agent-resources", ResourceID: harness.Resource.ResourceID, DraftVersion: harness.Draft.DraftVersion}

	chatWant(f.fixture, reader, 403, "POST", turns, "read-only-draft", projectQuestion)
	wrongScope := projectQuestion
	wrongScope.Scope = Scope{WorkspaceID: "ws-records", ProjectID: project.ProjectID}
	chatWant(f.fixture, admin, 404, "POST", turns, "other-project-draft", wrongScope)
	wrongScope = gatewayQuestion
	wrongScope.Scope = projectQuestion.Scope
	chatWant(f.fixture, admin, 404, "POST", turns, "workspace-gateway-draft", wrongScope)
	mixed := gatewayQuestion
	mixed.Context.ResourceID = skill.Resource.ResourceID
	chatWant(f.fixture, admin, 400, "POST", turns, "mixed-drafts", mixed)

	assignment := "/admin/role-assignments/q10-draft-manager"
	f.want(201, "PUT", assignment, testAdmin, "", map[string]any{"subject": "rudy-reader", "role": workbenchWorkspaceManager,
		"scope": Scope{WorkspaceID: "ws-notes"}, "reason": "Draft context fixture"})
	answer := func(actor *http.Client, key string, q rudyChatRequest, expected rudyChatDraftEvidence) rudyChatTurn {
		t.Helper()
		wire := chatWant(f.fixture, actor, 201, "POST", turns, key, q)
		out := unpack[rudyChatTurn](t, wire)
		if out.Status != "answered" || out.References.Draft == nil || *out.References.Draft != expected || out.References.Target != nil {
			t.Fatalf("incorrect draft reference: %+v", out)
		}
		prompt := <-provider.requests
		var sent struct {
			References struct{ Draft json.RawMessage }
		}
		want, err := json.Marshal(expected)
		if err != nil || json.Unmarshal([]byte(prompt), &sent) != nil || string(sent.References.Draft) != string(want) {
			t.Fatal("upstream did not receive exactly the checked draft metadata")
		}
		for _, hidden := range []string{chatDraftEndpoint, chatDraftKey, chatDraftText} {
			if strings.Contains(prompt, hidden) || strings.Contains(string(wire.body), hidden) {
				t.Fatal("private draft data reached a prompt or chat receipt")
			}
		}
		return out
	}
	gatewayTurn := answer(admin, "gateway-draft", gatewayQuestion, rudyChatDraftEvidence{"gateway", gateway.ID, gateway.Version})
	projectTurn := answer(reader, "project-skill-draft", projectQuestion, rudyChatDraftEvidence{"skill", skill.Resource.ResourceID, skill.Draft.DraftVersion})
	answer(admin, "company-harness-draft", companyQuestion, rudyChatDraftEvidence{"harness", harness.Resource.ResourceID, harness.Draft.DraftVersion})

	saveChatGatewayDraft(f.fixture, admin, gateway.Version)
	checkFault(t, chatWant(f.fixture, admin, 409, "POST", turns, "stale-gateway-draft", gatewayQuestion), errRudyChatDraftChanged.Code)
	stored := unpack[rudyChatTurn](t, chatWant(f.fixture, admin, 200, "GET", turns+"/"+gatewayTurn.WorkID, "", nil))
	if stored.References.Draft == nil || stored.References.Draft.DraftVersion != gateway.Version {
		t.Fatalf("original receipt lost its draft version: %+v", stored)
	}
	f.want(204, "POST", assignment+"/revoke", testAdmin, "", map[string]string{"reason": "Draft context fixture"})
	chatWant(f.fixture, reader, 403, "GET", turns+"/"+projectTurn.WorkID, "", nil)
	if provider.chats.Load() != 3 {
		t.Fatal("a denied or stale reference reached the upstream")
	}
}

func TestPostgresRudyChatDraftBrowser(t *testing.T) {
	adminDir, python := os.Getenv("GATEWAY_TEST_RUDY_ADMIN_DIR"), os.Getenv("GATEWAY_TEST_BROWSER_PYTHON")
	if adminDir == "" || python == "" {
		t.Skip("set GATEWAY_TEST_RUDY_ADMIN_DIR and GATEWAY_TEST_BROWSER_PYTHON")
	}
	if _, err := os.Stat(filepath.Join(adminDir, "index.html")); err != nil {
		t.Fatal(err)
	}
	f := newRudyFixture(t, http.FileServer(http.Dir(adminDir)))
	admin := rudyChatFixtureAdmin(f)
	gateway := saveChatGatewayDraft(f.fixture, admin, 0)
	skill := createChatResourceDraft(f.fixture, admin, Scope{WorkspaceID: "ws-notes", ProjectID: fixturePrNotes}, "skill")
	harness := createChatResourceDraft(f.fixture, admin, Scope{}, "harness")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, python, "-B", "testdata/rudy_chat_draft_browser.py", f.base, gateway.ID, skill.Resource.ResourceID, harness.Resource.ResourceID, fixturePrNotes)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Rudy draft context browser: %v\n%s", err, output)
	}
}
