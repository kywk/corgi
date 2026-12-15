package gateway

import (
	"bytes"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestRudyActionExamples(t *testing.T) {
	for _, file := range []string{"../../examples/rudy-apply/README.md", "../../contracts/http-v1.md"} {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		count := 0
		for _, line := range strings.Split(string(data), "\n") {
			if !strings.HasPrefix(line, `{"action":`) {
				continue
			}
			input, err := parseRudyAction([]byte(line))
			if err != nil {
				t.Fatalf("%s: %v", file, err)
			}
			if b, ok := input.(*rudyBudgetUpdate); ok {
				if err := b.validate(b.Currency); err != nil {
					t.Fatal(err)
				}
			}
			raw, err := json.Marshal(input)
			if err != nil {
				t.Fatal(err)
			}
			saved, err := parseRudyAction(raw)
			if err != nil || !bytes.Equal(jsonHash(input), jsonHash(saved)) {
				t.Fatalf("invalid saved input in %s", file)
			}
			count++
		}
		if count < 2 {
			t.Fatalf("missing action examples in %s", file)
		}
	}
}

func TestRudyActionClosedInputs(t *testing.T) {
	for _, raw := range []string{
		`{"action":"key.issue"}`,
		`{"action":"project.create","workspace_id":"demo","project_id":"alpha","name":"Alpha"}`,
		`{"action":"project.create","url":"https://example.invalid"}`,
		`{"action":"project.create","policy":{}}`,
		`{"action":"budget.update","name":"other"}`,
		`{"action":"budget.update","limit_micros":20}`,
		`{"action":"rudy.chat.reorder","workspace_id":"x"}`,
		`{"action":"rudy.chat.reorder","routes":[{"credential":"secret"}]}`,
	} {
		if _, err := parseRudyAction([]byte(raw)); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	raw := []byte(`{"action":"budget.update","workspace_id":"demo","project_id":"` + fixtureQA + `","period":"day","mode":"hard","currency":"USD","expected_version":0,"warning_micros":"0","limit_micros":"9007199254740993"}`)
	input, err := parseRudyAction(raw)
	if err != nil {
		t.Fatal(err)
	}
	a := input.(*rudyBudgetUpdate)
	if err := a.validate(a.Currency); err != nil || *a.Limit != 9007199254740993 {
		t.Fatalf("micros: %v", err)
	}
	a.Expected = nil
	if a.validate(a.Currency) == nil {
		t.Fatal("missing version")
	}
}

func TestRudyActionPermutation(t *testing.T) {
	a := rudyChatRoute{VerificationWorkID: "one", DataPolicy: rudyChatWorkspace}
	b := rudyChatRoute{VerificationWorkID: "two", DataPolicy: rudyChatPlatformOnly}
	current := []rudyChatRoute{a, b}
	order := rudyChatReorder{Routes: []rudyChatRoute{b, a}}
	if !order.permutation(current) {
		t.Fatal("rejected reorder")
	}
	order.Routes[0].DataPolicy = rudyChatWorkspace
	if order.permutation(current) {
		t.Fatal("accepted policy change")
	}
	order.Routes[0] = a
	if order.permutation(current) {
		t.Fatal("accepted duplicate")
	}
}

const actionPath = "/admin/rudy/actions/previews"

func TestPostgresRudyActions(t *testing.T) {
	f, app, _, _ := rudyFixture(t)
	owner := "rudy-owner"
	call := func(code int, method, path string, body any) wireResponse {
		return rudyWant(f, code, method, path, owner, "", body)
	}
	preview := func(body any) string {
		p := unpack[rudyActionPreview](t, call(201, "POST", actionPath, body))
		if p.Status != "preview" || p.ID == "" || p.Target == "" || p.ProjectID != "" || p.ExpiresAt.IsZero() {
			t.Fatalf("preview: %+v", p)
		}
		return actionPath + "/" + p.ID
	}
	confirm := func(key string) map[string]any { return map[string]any{"confirmed": true, "request_id": key} }
	verify := func(path, key string, version int64) string {
		t.Helper()
		var projectID string
		for i, res := range []wireResponse{call(200, "POST", path+"/apply", confirm(key)), call(200, "POST", path+"/apply", confirm(key)), call(200, "GET", path, nil)} {
			p := unpack[rudyActionPreview](t, res)
			if p.Status != "applied" || p.ResultVersion != version || p.AuditRef != p.ID {
				t.Fatalf("receipt: %+v", p)
			}
			if i == 0 {
				projectID = p.ProjectID
			}
			if p.ProjectID != projectID {
				t.Fatal("receipt project ID changed")
			}
			var n int
			if err := app.db.QueryRow(`SELECT count(*) FROM gateway_audit WHERE request_id=$1 AND action='rudy.action.apply' AND outcome='ok'`, p.ID).Scan(&n); err != nil || n != 1 {
				t.Fatalf("audit %d %v", n, err)
			}
		}
		return projectID
	}
	call(201, "POST", "/admin/workspaces", map[string]string{"id": "demo", "name": "Demo"})
	create := map[string]string{"action": "project.create", "workspace_id": "demo", "slug": "qa-team", "name": "QA"}
	rudyWant(f, 403, "POST", actionPath, "bootstrap", "", create)
	rudyWant(f, 404, "POST", actionPath, "rudy-project", "", create)
	call(400, "POST", actionPath, map[string]string{"action": "project.create", "workspace_id": "demo", "slug": "bad--slug", "name": "QA"})
	path := preview(create)
	second := preview(create)
	rudyWant(f, 404, "GET", path, "rudy-peer", "", nil)
	rudyWant(f, 404, "POST", path+"/apply", "rudy-peer", "", confirm("create"))
	call(400, "POST", path+"/apply", map[string]any{"confirmed": false, "request_id": "cancel"})
	call(400, "POST", path+"/apply", map[string]any{"confirmed": true, "request_id": "change", "project_id": fixtureOther})
	const collection = "/admin/workspaces/demo/projects"
	call(404, "GET", collection+"/"+fixtureQA, nil)
	list := func() []Project {
		return unpack[struct {
			Projects []Project `json:"projects"`
		}](t, call(200, "GET", collection, nil)).Projects
	}
	if len(list()) != 0 {
		t.Fatal("preview created a project")
	}
	issued := verify(path, "create", 1)
	projects := list()
	if len(projects) != 1 || projects[0].Name != "QA" || projects[0].ID != issued ||
		projects[0].Slug == nil || *projects[0].Slug != "qa-team" || !strings.HasPrefix(projects[0].ID, "prj_") {
		t.Fatalf("expected one issued QA project, got %+v", projects)
	}
	id := projects[0].ID
	project := collection + "/" + id
	call(200, "GET", project, nil)
	call(409, "POST", actionPath, create)
	call(409, "POST", second+"/apply", confirm("other"))
	call(409, "POST", path+"/apply", confirm("new-key"))

	withoutSlug := preview(map[string]string{"action": "project.create", "workspace_id": "demo", "name": "No slug"})
	if next := verify(withoutSlug, "no-slug", 1); next == id || !strings.HasPrefix(next, "prj_") {
		t.Fatal("expected another issued ID")
	}

	budget := map[string]any{"period": "month", "mode": "shadow", "warning_micros": "10", "limit_micros": "20", "expected_version": 0}
	input := map[string]any{"action": "budget.update", "workspace_id": "demo", "project_id": id, "currency": "TWD"}
	for k, v := range budget {
		input[k] = v
	}
	path = preview(input)
	put := project + "/cost-budgets/TWD"
	call(200, "PUT", put, budget)
	call(409, "PUT", put, budget)
	checkFault(t, call(409, "POST", path+"/apply", confirm("stale")), errVersion.Code)
	input["expected_version"] = 1
	input["mode"] = "hard"
	path = preview(input)
	checkFault(t, call(409, "POST", path+"/apply", confirm("create")), errConflict.Code)
	verify(path, "budget", 2)
	budget["expected_version"] = 1
	call(409, "PUT", put, budget)
	page := unpack[costPage](t, call(200, "GET", "/admin/costs?workspace_id=demo&project_id="+id, nil))
	if len(page.Budgets) != 1 || page.Budgets[0].Version != 2 || page.Budgets[0].Mode != "hard" {
		t.Fatal("missing budget update")
	}
	input["expected_version"] = 2
	expired := preview(input)
	ea3Exec(t, app.db, `UPDATE gateway_rudy_action_previews SET expires_at=now()-interval '1 minute' WHERE id=$1`, expired[len(actionPath)+1:])
	if unpack[rudyActionPreview](t, call(200, "GET", expired, nil)).Status != "expired" {
		t.Fatal("expired preview still active")
	}
	call(409, "POST", expired+"/apply", confirm("expired"))

	// Independent previews of version 2 compete for the same currency.
	results := make(chan int, 2)
	for _, candidate := range []string{preview(input), preview(input)} {
		go func() {
			res, err := rudyExchange(f, "POST", candidate+"/apply", owner, "", confirm(candidate[len(actionPath)+1:]))
			if err != nil {
				t.Error(err)
			}
			results <- res.code
		}()
	}
	codes := []int{<-results, <-results}
	slices.Sort(codes)
	if !slices.Equal(codes, []int{200, 409}) {
		t.Fatalf("concurrent approvals: %v", codes)
	}
	input["expected_version"] = 3
	pending := preview(input)
	f.revokeFixtureAction(app.db, owner, "cost.read", Scope{WorkspaceID: "demo", ProjectID: id})
	call(403, "GET", path, nil)
	call(403, "POST", pending+"/apply", confirm("revoked"))
	call(403, "POST", path+"/apply", confirm("budget"))
}

func TestPostgresRudyActionReorder(t *testing.T) {
	f := newRudyFixture(t, nil)
	admin := rudyChatFixtureAdmin(f)
	const settings = rudyChatAdminPath + "/settings"
	call := func(code int, method, path string, body any) wireResponse {
		return chatWant(f.fixture, admin, code, method, path, "", body)
	}
	var routes []rudyChatRoute
	for _, provider := range []string{"first", "second"} {
		rudyChatRegisterProvider(f.fixture, provider, chatFixtureEndpoint(t, &rudyChatFixtureProvider{}))
		input := map[string]any{"provider_id": provider, "model_id": chatFixtureModel, "hard_limit_tokens": rudyVerificationLimit}
		check := unpack[rudyChatModelCheck](t, chatWant(f.fixture, admin, 201, "POST", settings+"/verifications", provider, input))
		routes = append(routes, rudyChatRoute{ProviderModelRef: check.ProviderModelRef, VerificationWorkID: check.ID, DataPolicy: rudyChatPlatformOnly})
	}
	call(200, "PUT", settings, map[string]any{"expected_version": 0, "routes": routes, "confirmed": true})
	slices.Reverse(routes)
	order := map[string]any{"action": "rudy.chat.reorder", "expected_version": 1, "routes": routes}
	routes[0].DataPolicy = rudyChatWorkspace
	call(400, "POST", actionPath, order)
	routes[0].DataPolicy = rudyChatPlatformOnly
	p := unpack[rudyActionPreview](t, call(201, "POST", actionPath, order))
	path := actionPath + "/" + p.ID
	for range 2 {
		call(200, "POST", path+"/apply", map[string]any{"confirmed": true, "request_id": "sort"})
	}
	receipt := unpack[rudyActionPreview](t, call(200, "GET", path, nil))
	var before rudyChatRouting
	current := unpack[rudyChatSettings](t, call(200, "GET", settings, nil))
	if json.Unmarshal(receipt.Before, &before) != nil || before.Version != 1 || current.Version != 2 || !slices.Equal(current.Routes, routes) {
		t.Fatal("incorrect routing receipt or stored order")
	}
	call(409, "POST", actionPath, order)
}
