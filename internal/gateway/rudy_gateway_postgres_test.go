package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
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

const (
	rudyAdminPath = "/admin/workbench/rudy/gateway"
	rudyTestKey   = "fixture-only-rudy-upstream-key"
	rudyRotated   = "fixture-only-rudy-rotated-key"
	rudyModelA    = "fixture/model-a"
	rudyModelB    = "fixture/model-b"
)

const (
	rudyReplyOK int32 = iota
	rudyReplyTimeout
	rudyReplyWrongModel
	rudyReplyOverLimit
	rudyReplyEcho
	rudyReplyNoUsage
	rudyReplyFirstTimeout
)

type rudyTestUpstream struct {
	mode  atomic.Int32
	calls atomic.Int32
}

func (s *rudyTestUpstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	secret := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if secret != rudyTestKey && secret != rudyRotated {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/models") {
		fmt.Fprintf(w, `{"data":[{"id":%q},{"id":%q}]}`, rudyModelA, rudyModelB)
		return
	}
	if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/chat/completions") {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	var wire struct {
		Model    string `json:"model"`
		Max      int    `json:"max_tokens"`
		N        int    `json:"n"`
		Stream   bool   `json:"stream"`
		Messages []struct{ Role, Content string }
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if decoder.Decode(&wire) != nil || wire.Model != rudyModelA && wire.Model != rudyModelB ||
		wire.Max != rudyVerificationOutput || wire.N != 1 || wire.Stream || len(wire.Messages) != 1 ||
		wire.Messages[0].Role != "user" || wire.Messages[0].Content != rudyVerificationPrompt {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	call := s.calls.Add(1)
	mode := s.mode.Load()
	if mode == rudyReplyTimeout || mode == rudyReplyFirstTimeout && call == 1 {
		<-r.Context().Done()
		return
	}
	model, content, output := wire.Model, "Synthetic reply", 3
	switch mode {
	case rudyReplyWrongModel:
		model = rudyModelB
	case rudyReplyOverLimit:
		output = rudyVerificationOutput + 1
	case rudyReplyEcho:
		content = "Unexpected echo: Bearer " + secret
	}
	fmt.Fprintf(w, `{"model":%q,"choices":[{"message":{"role":"assistant","content":%q}}]`, model, content)
	if mode != rudyReplyNoUsage {
		fmt.Fprintf(w, `,"usage":{"prompt_tokens":7,"completion_tokens":%d}`, output)
	}
	fmt.Fprint(w, `}`)
}

func rudyFixture(t *testing.T) (fixture, *Gateway, *rudyTestUpstream, string) {
	t.Helper()
	f := newPostgresFixture(t)
	f.config.Identity = nil
	app := openEnterprise(t, f.config, AdminConfig{Identity: func(r *http.Request) (AdminIdentity, error) {
		actor := r.Header.Get("X-Fixture-Rudy-Actor")
		switch actor {
		case "rudy-owner", "rudy-peer":
			return AdminIdentity{Actor: Actor{Kind: "human", ID: actor}, Assignments: []RoleAssignment{{Role: workbenchSuperadmin}}}, nil
		case "rudy-reader":
			return AdminIdentity{Actor: Actor{Kind: "human", ID: actor}, Assignments: []RoleAssignment{{Role: workbenchAudit}}}, nil
		case "rudy-project":
			return AdminIdentity{Actor: Actor{Kind: "human", ID: actor}, Assignments: []RoleAssignment{{Role: workbenchWorkspaceAdmin, Scope: Scope{WorkspaceID: "elsewhere"}}}}, nil
		}
		return AdminIdentity{}, nil
	}})
	app.modelCallTimeout = 750 * time.Millisecond
	upstream := &rudyTestUpstream{}
	provider := httptest.NewServer(upstream)
	server := httptest.NewServer(app.Handler())
	t.Cleanup(provider.Close)
	t.Cleanup(server.Close)
	f.base = server.URL
	return f, app, upstream, provider.URL + "/v1"
}

func rudyExchange(f fixture, method, path, actor, key string, body any) (wireResponse, error) {
	var token string
	if actor == "bootstrap" {
		token = testAdmin
	}
	return f.exchange(method, path, token, "", body, func(r *http.Request) {
		r.Header.Set("X-Fixture-Rudy-Actor", actor)
		if key != "" {
			r.Header.Set("Idempotency-Key", key)
		}
	})
}

func rudyWant(f fixture, code int, method, path, actor, key string, body any) wireResponse {
	f.t.Helper()
	out, err := rudyExchange(f, method, path, actor, key, body)
	if err != nil {
		f.t.Fatal(err)
	}
	if bytes.Contains(out.body, []byte(rudyTestKey)) || bytes.Contains(out.body, []byte(rudyRotated)) {
		f.t.Fatal("response contains an upstream credential")
	}
	if out.code != code {
		f.t.Fatalf("%s %s: got %d want %d (%s)", method, path, out.code, code, out.body)
	}
	return out
}

func rudySave(f fixture, version int64, name, endpoint string, credential *string) rudyGatewayState {
	f.t.Helper()
	body := map[string]any{"provider_id": "fixture-gateway", "name": name, "endpoint": endpoint, "expected_version": version}
	if credential != nil {
		body["credential"] = *credential
	}
	return unpack[rudyGatewayState](f.t, rudyWant(f, 200, "PUT", rudyAdminPath, "rudy-owner", "", body))
}

func rudyDiscover(f fixture, version int64) rudyGatewayState {
	f.t.Helper()
	return unpack[rudyGatewayState](f.t, rudyWant(f, 200, "POST", rudyAdminPath+"/discover", "rudy-owner", "", map[string]int64{"expected_version": version}))
}

func TestPostgresRudyGatewayFirstConnection(t *testing.T) {
	f, app, source, endpoint := rudyFixture(t)
	const owner = "rudy-owner"
	verifications := rudyAdminPath + "/verifications"
	initial := unpack[rudyGatewayState](t, rudyWant(f, 200, "GET", rudyAdminPath, owner, "", nil))
	if initial.Draft != nil || initial.Activation != nil || initial.Quota.Pool != rudyValidationPool || initial.Quota.RemainingTokens != rudyValidationDailyTokens {
		t.Fatalf("unexpected initial state: %+v", initial)
	}
	rudyWant(f, 401, "GET", rudyAdminPath, "", "", nil)
	rudyWant(f, 403, "GET", rudyAdminPath, "rudy-reader", "", nil)
	rudyWant(f, 403, "PUT", rudyAdminPath, "rudy-project", "", map[string]any{})
	state := rudySave(f, 0, "Fixture Gateway", endpoint, nil)
	if state.Draft.CredentialConfigured || state.Draft.Version != 1 {
		t.Fatal("empty draft cannot wait for a credential")
	}
	rudyWant(f, 409, "POST", rudyAdminPath+"/discover", owner, "", map[string]int{"expected_version": 1})
	secret := rudyTestKey
	state = rudySave(f, 1, "Fixture Gateway", endpoint, &secret)
	var cipher []byte
	if err := app.db.QueryRow(`SELECT credential FROM gateway_rudy_gateway_draft`).Scan(&cipher); err != nil || len(cipher) == 0 || bytes.Contains(cipher, []byte(secret)) {
		t.Fatal("draft did not seal its credential", err)
	}
	if !state.Draft.CredentialConfigured {
		t.Fatal("draft does not report credential configuration")
	}
	checkFault(t, rudyWant(f, 400, "PUT", rudyAdminPath, owner, "", map[string]any{
		"provider_id": state.Draft.ProviderID, "name": "Echo " + secret, "endpoint": endpoint, "expected_version": state.Draft.Version,
	}), "invalid_request")
	state = rudyDiscover(f, state.Draft.Version)
	if state.Draft.DiscoveryStatus != "succeeded" || len(state.Draft.Models) != 2 || source.calls.Load() != 0 {
		t.Fatalf("discovery made a model call or did not find the catalog: %+v", state.Draft)
	}
	providers := func() []workbenchProvider {
		return unpack[map[string][]workbenchProvider](t, rudyWant(f, 200, "GET", providerAdminPath, owner, "", nil))["providers"]
	}
	if len(providers()) != 0 {
		t.Fatal("draft was published before confirmation")
	}
	request := rudyVerificationRequest{ModelID: rudyModelA, ConnectionVersion: state.Draft.ConnectionVersion,
		HardLimitTokens: rudyVerificationLimit - 1}
	checkFault(t, rudyWant(f, 409, "POST", verifications, owner, "low-cap", request), errRudyHardLimit.Code)
	request.HardLimitTokens = rudyVerificationLimit
	if source.calls.Load() != 0 {
		t.Fatal("cap rejection reached the provider")
	}

	verify := func(code int, key string, body rudyVerificationRequest) rudyVerification {
		t.Helper()
		return unpack[rudyVerification](t, rudyWant(f, code, "POST", verifications, owner, key, body))
	}
	confirm := func(code int, actor string, version int64, id string, confirmed bool) wireResponse {
		t.Helper()
		return rudyWant(f, code, "POST", rudyAdminPath+"/activate", actor, "", map[string]any{
			"expected_version": version, "work_id": id, "confirmed": confirmed,
		})
	}
	source.mode.Store(rudyReplyTimeout)
	timedOut := verify(201, "timeout-a", request)
	if timedOut.Status != "failed" || timedOut.ErrorCode != "provider_timeout" || timedOut.AccountedTokens != rudyVerificationLimit || timedOut.UsageStatus != "unknown" {
		t.Fatalf("timeout receipt: %+v", timedOut)
	}
	if replay := verify(200, "timeout-a", request); replay.ID != timedOut.ID || source.calls.Load() != 1 {
		t.Fatal("replaying the timeout sent another request")
	}
	rudyWant(f, 403, "GET", verifications+"/"+timedOut.ID, "rudy-reader", "", nil)
	checkFault(t, confirm(409, owner, state.Draft.Version, timedOut.ID, true), errRudyEvidence.Code)
	request.PreviousWorkID = timedOut.ID
	checkFault(t, rudyWant(f, 409, "POST", verifications, owner, "no-ack", request), errRudyUnknownUsage.Code)
	request.AcceptUnknownUsage = true
	source.mode.Store(rudyReplyWrongModel)
	wrongModel := verify(201, "substituted-model", request)
	if wrongModel.Status != "failed" || wrongModel.ErrorCode != "provider_model_mismatch" || wrongModel.ModelID != rudyModelA {
		t.Fatalf("verification accepted another model: %+v", wrongModel)
	}
	checkFault(t, confirm(409, owner, state.Draft.Version, wrongModel.ID, true), errRudyEvidence.Code)
	source.mode.Store(rudyReplyOverLimit)
	request.PreviousWorkID, request.AcceptUnknownUsage = wrongModel.ID, false
	overLimit := verify(201, "over-limit", request)
	if overLimit.Status != "failed" || overLimit.ErrorCode != "provider_usage_limit_exceeded" || overLimit.AccountedTokens != rudyVerificationLimit {
		t.Fatalf("verification passed with over-limit usage: %+v", overLimit)
	}
	source.mode.Store(rudyReplyEcho)
	request.PreviousWorkID, request.AcceptUnknownUsage = overLimit.ID, true
	echo := verify(201, "echo", request)
	if echo.Status != "failed" || echo.ErrorCode != "provider_response_invalid" {
		t.Fatalf("verification accepted a credential echo: %+v", echo)
	}
	source.mode.Store(rudyReplyOK)
	request.PreviousWorkID = echo.ID
	firstPass := verify(201, "pass-a", request)
	if firstPass.Status != "succeeded" || firstPass.UsageStatus != "measured" || firstPass.AccountedTokens != 10 {
		t.Fatalf("passing receipt: %+v", firstPass)
	}
	rotated := rudyRotated
	state = rudySave(f, state.Draft.Version, "Fixture Gateway", endpoint, &rotated)
	checkFault(t, confirm(409, owner, state.Draft.Version, firstPass.ID, true), errRudyEvidence.Code)
	state = rudyDiscover(f, state.Draft.Version)
	request = rudyVerificationRequest{ModelID: rudyModelA, ConnectionVersion: state.Draft.ConnectionVersion, HardLimitTokens: rudyVerificationLimit}
	rotatedPass := verify(201, "rotated-a", request)
	if rotatedPass.Status != "succeeded" {
		t.Fatalf("replacement credential did not pass: %+v", rotatedPass)
	}
	endpoint = strings.TrimSuffix(endpoint, "/v1") + "/replacement/v1"
	state = rudySave(f, state.Draft.Version, "Fixture Gateway", endpoint, nil)
	if state.Draft.CredentialConfigured || len(state.Draft.Models) != 0 || state.Draft.DiscoveryStatus != "pending" {
		t.Fatal("endpoint change kept the prior credential or catalog")
	}
	checkFault(t, confirm(409, owner, state.Draft.Version, rotatedPass.ID, true), errRudyEvidence.Code)
	state = rudySave(f, state.Draft.Version, "Fixture Gateway", endpoint, &rotated)
	state = rudyDiscover(f, state.Draft.Version)
	request.ConnectionVersion = state.Draft.ConnectionVersion
	pass := verify(201, "pass-current-a", request)
	if pass.Status != "succeeded" {
		t.Fatalf("current exact model did not pass: %+v", pass)
	}
	state = rudySave(f, state.Draft.Version, "Renamed Fixture Gateway", endpoint, nil)
	if state.Draft.ConnectionVersion != pass.ConnectionVersion {
		t.Fatal("display name changed the connection version")
	}
	checkFault(t, confirm(409, owner, state.Draft.Version-1, pass.ID, true), errVersion.Code)
	confirm(403, "bootstrap", state.Draft.Version, pass.ID, true)
	confirm(400, owner, state.Draft.Version, pass.ID, false)
	confirmed := unpack[rudyGatewayState](t, confirm(200, owner, state.Draft.Version, pass.ID, true))
	if confirmed.Activation == nil || confirmed.Activation.WorkID != pass.ID || confirmed.Activation.ModelID != rudyModelA || confirmed.Activation.ConfirmedBy != owner {
		t.Fatalf("missing named activation: %+v", confirmed.Activation)
	}
	confirm(200, owner, state.Draft.Version, pass.ID, true)
	if live := providers(); len(live) != 1 || !live[0].Enabled || !live[0].Available || live[0].Name != state.Draft.Name {
		t.Fatalf("activation did not publish the workbench Provider: %+v", live)
	}
	models := unpack[map[string][]workbenchProviderModel](t, rudyWant(f, 200, "GET",
		providerAdminPath+"/fixture-gateway/models", owner, "", nil))["models"]
	if len(models) != 2 || models[0].ModelID != rudyModelA || !models[0].Enabled || models[1].Enabled {
		t.Fatalf("activation enabled an unconfirmed model: %+v", models)
	}
	var count int
	err := app.db.QueryRow(`SELECT count(*) FROM gateway_audit WHERE action='rudy.gateway.activate' AND outcome='ok'
		AND actor_id=$1 AND request_id=$2 AND draft_version=$3`, owner, pass.ID, state.Draft.Version).Scan(&count)
	if err != nil || count != 1 {
		t.Fatalf("expected one correlated named audit event, got %d: %v", count, err)
	}
}

func TestPostgresRudyGatewayQuotaAndReplay(t *testing.T) {
	f, app, source, endpoint := rudyFixture(t)
	const owner = "rudy-owner"
	path := rudyAdminPath + "/verifications"
	secret := rudyTestKey
	state := rudySave(f, 0, "Fixture Gateway", endpoint, &secret)
	state = rudyDiscover(f, state.Draft.Version)
	input := rudyVerificationRequest{ModelID: rudyModelA, ConnectionVersion: state.Draft.ConnectionVersion, HardLimitTokens: rudyVerificationLimit}
	source.mode.Store(rudyReplyNoUsage)
	for i := 1; i < rudyValidationDailyTokens/rudyVerificationLimit; i++ {
		work := unpack[rudyVerification](t, rudyWant(f, 201, "POST", path, owner, fmt.Sprintf("reservation-%d", i), input))
		if work.Status != "failed" || work.UsageStatus != "unknown" || work.AccountedTokens != rudyVerificationLimit {
			t.Fatalf("unknown usage released its reservation: %+v", work)
		}
		input.PreviousWorkID, input.AcceptUnknownUsage = work.ID, true
	}
	source.mode.Store(rudyReplyTimeout)
	type submitted struct {
		wire wireResponse
		err  error
	}
	finished := make(chan submitted, 1)
	go func() {
		wire, err := rudyExchange(f, "POST", path, owner, "last-reservation", input)
		finished <- submitted{wire, err}
	}()
	workID := ""
	for until := time.Now().Add(2 * time.Second); time.Now().Before(until); time.Sleep(20 * time.Millisecond) {
		state = unpack[rudyGatewayState](t, rudyWant(f, 200, "GET", rudyAdminPath, owner, "", nil))
		if work := state.Verifications[0]; work.Status == "running" {
			workID = work.ID
			break
		}
	}
	if workID == "" || state.Quota.RemainingTokens != 0 {
		t.Fatal("the last in-flight reservation was not visible in quota")
	}
	if work := unpack[rudyVerification](t, rudyWant(f, 202, "POST", path, owner, "last-reservation", input)); work.ID != workID {
		t.Fatal("concurrent replay returned a different job")
	}
	other := rudyVerificationRequest{ModelID: rudyModelB, ConnectionVersion: input.ConnectionVersion, HardLimitTokens: input.HardLimitTokens}
	checkFault(t, rudyWant(f, 409, "POST", path, owner, "last-reservation", other), errConflict.Code)
	checkFault(t, rudyWant(f, 409, "POST", path, owner, "different-model", other), errRudyQuota.Code)
	got := <-finished
	if got.err != nil || got.wire.code != 201 || unpack[rudyVerification](t, got.wire).ID != workID {
		t.Fatalf("admitted request did not complete on its original job: %v, %d", got.err, got.wire.code)
	}
	if source.calls.Load() != rudyValidationDailyTokens/rudyVerificationLimit {
		t.Fatal("replay or quota rejection reached the provider")
	}
	var productionReceipts int
	if err := app.db.QueryRow(`SELECT count(*) FROM gateway_model_ledger`).Scan(&productionReceipts); err != nil || productionReceipts != 0 {
		t.Fatalf("validation reached production receipts: %d, %v", productionReceipts, err)
	}
	work := unpack[rudyVerification](t, rudyWant(f, 200, "GET", path+"/"+workID, owner, "", nil))
	if work.Status != "failed" || work.UsageStatus != "unknown" {
		t.Fatalf("reopening missed the terminal result: %+v", work)
	}
}

func TestPostgresRudyGatewayBrowser(t *testing.T) {
	adminDir, python := os.Getenv("GATEWAY_TEST_RUDY_ADMIN_DIR"), os.Getenv("GATEWAY_TEST_BROWSER_PYTHON")
	if adminDir == "" || python == "" {
		t.Skip("set GATEWAY_TEST_RUDY_ADMIN_DIR to the built admin app and GATEWAY_TEST_BROWSER_PYTHON to Playwright Python")
	}
	if _, err := os.Stat(filepath.Join(adminDir, "index.html")); err != nil {
		t.Fatal(err)
	}
	f := newPostgresFixture(t)
	mux := http.NewServeMux()
	server := httptest.NewUnstartedServer(mux)
	t.Cleanup(server.Close)
	f.base = "http://" + server.Listener.Addr().String()
	idp := newEnterpriseOIDCProvider(t, f.base+"/corgi"+oidcCallbackPath)
	app := openEnterprise(t, f.config, AdminConfig{BasePath: "/corgi", OIDC: &OIDCConfig{
		Issuer: idp.issuer.String(), ClientID: testOIDCClient, ClientSecret: testOIDCSecret, RedirectURL: idp.callback,
	}})
	app.modelCallTimeout = 2 * time.Second
	mux.Handle("/corgi/v1/", http.StripPrefix("/corgi", app.Handler()))
	mux.Handle("/corgi/", http.StripPrefix("/corgi", http.FileServer(http.Dir(adminDir))))
	server.Start()
	_, response := enterpriseRequest(t, enterpriseBrowserClient(t), "GET", f.base+"/corgi/", nil, 200)
	if !bytes.Contains(response.body, []byte("<div id=\"root\"")) {
		t.Fatal("built admin app missing")
	}
	plainBase := f.base
	f.base += "/corgi"
	f.want(201, "PUT", "/admin/workbench/role-assignments/rudy-browser-platform", testAdmin, "", map[string]any{
		"group_id": "rudy-browser-admin", "role": "superadmin", "scope": Scope{}, "reason": "Rudy fixture",
	})
	idp.workbenchIdentity("rudy-browser-operator", []string{"rudy-browser-admin"})
	source := &rudyTestUpstream{}
	source.mode.Store(rudyReplyFirstTimeout)
	provider := httptest.NewServer(source)
	t.Cleanup(provider.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, python, "-B", "testdata/rudy_gateway_browser.py", plainBase+"/corgi/", provider.URL+"/v1", rudyTestKey)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Rudy Playwright: %v\n%s", err, output)
	} else {
		t.Logf("%s", output)
	}
	if source.calls.Load() != 2 {
		t.Fatalf("browser sent %d model requests, want one timeout and one explicit retry", source.calls.Load())
	}
}
