package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	sdk "github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2asrv"
	"github.com/coder/websocket"
	corgi "github.com/kywk/corgi/sdks/go"
	"github.com/whippet/corgi/internal/artifact"
	"github.com/whippet/corgi/internal/billing"
	"github.com/whippet/corgi/internal/catalog"
	"github.com/whippet/corgi/internal/dataplane/a2a"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/platform/config"
	"github.com/whippet/corgi/internal/platform/crypto"
	"github.com/whippet/corgi/internal/platform/database"
	"github.com/whippet/corgi/internal/platform/httpkit"
	"github.com/whippet/corgi/internal/platform/redis"
	"github.com/whippet/corgi/internal/scheduler"
	"github.com/whippet/corgi/internal/scheduler/dispatch"
	"github.com/whippet/corgi/internal/scheduler/outbound"
	"github.com/whippet/corgi/internal/testdb"
)

func TestGatewaySeam2And3E2E(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	if os.Getenv("CORGI_TEST_RECOVERY_CHILD") != "" {
		recoverAfterRestart(t)
		return
	}
	dsn := testdb.New(t)
	db, err := database.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rdb := openTestRedis(t)

	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ids := identity.New(db)
	must(ids.PutWorkspace(ctx, identity.Workspace{ID: "w", Name: "Workspace", Enabled: true}))
	cat := catalog.Store{Pool: db}
	must(cat.CreateProject(ctx, catalog.Project{Scope: catalog.Scope{WorkspaceID: "w", ProjectID: "proj-1"}, Slug: "proj-1", Name: "Proj 1", Enabled: true}))
	must(ids.PutClient(ctx, identity.AccessClient{WorkspaceID: "w", ClientID: "c1", Name: "Consumer", Enabled: true}))
	must(ids.ReplaceGrants(ctx, identity.ClientRef{WorkspaceID: "w", ClientID: "c1"}, []string{"proj-1"}))
	apiKey, err := ids.IssueKey(ctx, identity.APIKey{ClientRef: identity.ClientRef{WorkspaceID: "w", ClientID: "c1"}, KeyID: "k1", Projects: []string{"proj-1"}})
	must(err)

	for _, actor := range []string{"publisher", "reviewer"} {
		must(ids.CreateAdmin(ctx, identity.AdminUser{ID: actor, Login: actor, Enabled: true}))
		must(ids.SetRole(ctx, actor, identity.Assignment{Scope: identity.Scope{WorkspaceID: "w"}, Role: "workspace admin"}))
	}

	_, signKey, err := ed25519.GenerateKey(nil)
	must(err)
	kr, err := crypto.NewKeyRing(2, map[int][]byte{
		1: []byte("11111111111111111111111111111111"),
		2: []byte("22222222222222222222222222222222"),
	})
	must(err)
	allow, err := httpkit.ParseUpstreamAllowlist("127.0.0.1")
	must(err)
	bills, err := billing.New(db, kr.ActiveKey())
	must(err)
	objs, err := artifact.OpenLocal(t.TempDir())
	must(err)
	defer objs.Close()

	engine := &scheduler.Engine{DB: db, Sessions: redis.Sessions{Client: rdb}, Key: signKey, KeyID: "gw-k1", TaskTimeout: time.Hour}
	hub, err := outbound.NewHub(outbound.HubConfig{
		Redis: rdb, Engine: engine, Catalog: cat, Billing: bills, Objects: objs, DB: db,
		AckTimeout: 2 * time.Second, PollTimeout: 5 * time.Second,
	})
	must(err)
	dStore := dispatch.NewStore(db)
	dSvc, err := dispatch.NewService(dispatch.Config{
		Store: dStore, Engine: engine, Outbound: hub, Billing: bills,
		Direct: newDirectRunner(kr, allow, 0), Redis: rdb, TaskTimeout: time.Hour,
	})
	must(err)
	hub.OnDispatchRoster = dSvc.HandleRoster
	hub.OnManagerRequest = dSvc.HandleManagerRequest

	hubDone := make(chan error, 1)
	go func() { hubDone <- hub.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-hubDone })

	srv := httptest.NewUnstartedServer(nil)
	g := gateway{
		cfg:  config.Config{Admin: config.Admin{User: "publisher", Token: "pub-tok"}},
		pool: db, redis: rdb, ids: ids, catalog: cat, engine: engine, billing: bills,
		objects: objs, secrets: kr.ActiveKey(), keyRing: kr, allowlist: allow,
		hub: hub, dispatchSvc: dSvc, public: "http://" + srv.Listener.Addr().String(),
	}
	h, err := g.handler(config.All)
	must(err)
	srv.Config.Handler = checked(t, h)
	srv.Start()
	defer srv.Close()

	reqLogin, _ := http.NewRequestWithContext(ctx, "POST", srv.URL+"/v1/admin/session", strings.NewReader(`{"adminToken":"pub-tok"}`))
	reqLogin.Header.Set("Origin", g.public)
	reqLogin.Header.Set("Content-Type", "application/json")
	respLogin, err := srv.Client().Do(reqLogin)
	must(err)
	respLogin.Body.Close()
	if respLogin.StatusCode != 200 {
		t.Fatalf("admin login: %d", respLogin.StatusCode)
	}
	pubCookie, pubCSRF := respLogin.Cookies()[0], respLogin.Header.Get("X-CSRF-Token")
	revSess, revTok, err := ids.StartSession(ctx, "reviewer")
	must(err)
	revCookie, revCSRF := &http.Cookie{Name: identity.SessionCookie, Value: revTok, Path: "/v1/admin"}, revSess.CSRF

	adminCall := func(ck *http.Cookie, csrf, method, path, body string, want int) map[string]any {
		t.Helper()
		return doAdminJSON(t, srv, g.public, ck, csrf, method, path, body, want)
	}

	directUp := &e2eDirectUpstream{}
	var upSrvURL string
	upSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.well-known/agent-card.json" {
			if r.Header.Get("X-API-Key") != "direct-secret" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"name":"Direct Worker","version":"1.0.0","capabilities":{"streaming":true},"supportedInterfaces":[{"url":"` + upSrvURL + `","protocolBinding":"HTTP+JSON","protocolVersion":"1.0"}]}`))
			return
		}
		directUp.lastHeader = r.Header.Get("X-API-Key")
		if directUp.lastHeader != "direct-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		a2asrv.NewRESTHandler(directUp).ServeHTTP(w, r)
	}))
	defer upSrv.Close()
	upSrvURL = upSrv.URL

	const agBase = "/v1/admin/workspaces/w/projects/proj-1/upstream-agents"
	probe := adminCall(pubCookie, pubCSRF, "POST", agBase+"/probe", `{"cardUrl":"`+upSrv.URL+`/.well-known/agent-card.json","authType":"api_key_header","authConfig":{"headerName":"X-API-Key"},"credential":"direct-secret"}`, 200)
	if probe["valid"] != true {
		t.Fatalf("probe failed: %+v", probe)
	}
	dirAg := adminCall(pubCookie, pubCSRF, "POST", agBase, `{"alias":"direct-w","name":"Direct W","connectionMode":"direct","role":"worker","cardUrl":"`+upSrv.URL+`/.well-known/agent-card.json","authType":"api_key_header","authConfig":{"headerName":"X-API-Key"},"credential":"direct-secret"}`, 201)
	mgrAg := adminCall(pubCookie, pubCSRF, "POST", agBase, `{"alias":"mgr","name":"Manager","connectionMode":"outbound","role":"manager","capacity":2}`, 201)
	wrkAg := adminCall(pubCookie, pubCSRF, "POST", agBase, `{"alias":"wrk","name":"Worker","connectionMode":"outbound","role":"worker","capacity":2}`, 201)

	mgrID, wrkID := mgrAg["id"].(string), wrkAg["id"].(string)
	mgrCred := adminCall(pubCookie, pubCSRF, "POST", agBase+"/"+mgrID+"/credentials", `{}`, 201)
	mgrToken := mgrCred["token"].(string)
	wrkCred1 := adminCall(pubCookie, pubCSRF, "POST", agBase+"/"+wrkID+"/credentials", `{}`, 201)
	wrkCredID := wrkCred1["credential"].(map[string]any)["credentialId"].(string)
	wrkCred2 := adminCall(pubCookie, pubCSRF, "POST", agBase+"/"+wrkID+"/credentials/"+wrkCredID+"/rotate", `{}`, 200)
	wrkToken := wrkCred2["token"].(string)

	for _, targetID := range []string{dirAg["id"].(string), mgrID, wrkID} {
		rev := adminCall(pubCookie, pubCSRF, "POST", "/v1/admin/workspaces/w/projects/proj-1/reviews",
			`{"targetType":"upstreamAgent","targetId":"`+targetID+`","revision":1,"action":"publish","reason":"go"}`, 201)
		adminCall(revCookie, revCSRF, "POST", "/v1/admin/workspaces/w/projects/proj-1/reviews/"+rev["reviewId"].(string)+"/approve", `{"reason":"approved"}`, 200)
	}

	client := corgi.NewClient(srv.URL, apiKey)
	discReq, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/v1/projects/proj-1/agents", nil)
	discReq.Header.Set("Authorization", "Bearer "+apiKey)
	discResp, err := srv.Client().Do(discReq)
	must(err)
	defer discResp.Body.Close()
	var discOut struct {
		Items []struct{ Alias, Kind, Status string }
	}
	must(json.NewDecoder(discResp.Body).Decode(&discOut))
	kinds := map[string]string{}
	for _, it := range discOut.Items {
		kinds[it.Alias] = it.Kind
	}
	if kinds["direct-w"] != "remote" || kinds["mgr"] != "managed" || kinds["wrk"] != "managed" {
		t.Fatalf("unexpected discovery kind mapping: %+v", kinds)
	}

	keys, err := client.FetchJWKS(ctx)
	must(err)
	dTarget, err := client.GetAgent(ctx, "proj-1", "direct-w")
	must(err)
	dRes, err := client.SendMessage(ctx, dTarget, corgi.Object{
		"message": corgi.Object{"messageId": "dm-1", "role": "ROLE_USER", "parts": []corgi.Object{{"text": "hi direct"}}},
	})
	must(err)
	dTask := dRes["task"].(map[string]any)
	dTaskID := dTask["id"].(string)
	dArtData, _ := json.Marshal(dTask["artifacts"].([]any)[0].(map[string]any)["parts"].([]any)[0].(map[string]any)["data"])
	dRcpt := dTask["metadata"].(map[string]any)[a2a.ReceiptURI].(map[string]any)
	if directUp.lastHeader != "direct-secret" || !corgi.VerifyReceipt(dRcpt, keys, dTaskID, dArtData) {
		t.Fatalf("Seam 3 Direct Agent receipt/auth failed: header=%q task=%+v", directUp.lastHeader, dTask)
	}

	sseReq, _ := http.NewRequestWithContext(ctx, "POST", srv.URL+"/v1/projects/proj-1/agents/direct-w/http/v1/message:stream",
		strings.NewReader(`{"message":{"messageId":"dm-sse","role":"ROLE_USER","parts":[{"text":"stream"}]}}`))
	sseReq.Header.Set("Authorization", "Bearer "+apiKey)
	sseReq.Header.Set("Content-Type", "application/a2a+json")
	sseResp, err := srv.Client().Do(sseReq)
	must(err)
	sseBody, _ := io.ReadAll(sseResp.Body)
	sseResp.Body.Close()
	if sseResp.StatusCode != 200 || !strings.Contains(string(sseBody), "TASK_STATE_COMPLETED") {
		t.Fatalf("Seam 3 SSE failed: %d %s", sseResp.StatusCode, sseBody)
	}

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/v1/upstream/outbound/connect"
	mgrWS, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": []string{"Bearer " + mgrToken}}})
	must(err)
	defer mgrWS.CloseNow()

	sendWS := func(f outbound.Frame) {
		b, _ := json.Marshal(f)
		must(mgrWS.Write(ctx, websocket.MessageText, b))
	}
	readWS := func() outbound.Frame {
		_, data, err := mgrWS.Read(ctx)
		must(err)
		var f outbound.Frame
		must(json.Unmarshal(data, &f))
		return f
	}
	mgrCard, _ := json.Marshal(map[string]any{
		"name": "mgr", "version": "1.0.0",
		"capabilities": map[string]any{"extensions": []map[string]any{{
			"uri":    outbound.AgentRuntimeExtURI,
			"params": map[string]any{"role": "manager", "modelProfile": "opus", "maxSlots": 1, "availableSlots": 1},
		}}},
	})
	sendWS(outbound.Frame{FrameType: outbound.FrameRegister, CorrelationID: "reg-m", Payload: mgrCard})
	if ack := readWS(); ack.FrameType != outbound.FrameAck {
		t.Fatalf("mgr register ack: %+v", ack)
	}

	lpPost := func(path string, f *outbound.Frame) *http.Response {
		var body io.Reader
		if f != nil {
			b, _ := json.Marshal(f)
			body = bytes.NewReader(b)
		}
		req, _ := http.NewRequestWithContext(ctx, "POST", srv.URL+"/v1/upstream/outbound"+path, body)
		req.Header.Set("Authorization", "Bearer "+wrkToken)
		if f != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := srv.Client().Do(req)
		must(err)
		return resp
	}
	wrkCard, _ := json.Marshal(map[string]any{
		"name": "wrk", "version": "1.0.0",
		"capabilities": map[string]any{"extensions": []map[string]any{{
			"uri":    outbound.AgentRuntimeExtURI,
			"params": map[string]any{"role": "worker", "modelProfile": "sonnet", "skills": []string{"sql"}, "maxSlots": 2, "availableSlots": 2},
		}}},
	})
	regResp := lpPost("/send", &outbound.Frame{FrameType: outbound.FrameRegister, CorrelationID: "reg-w", Payload: wrkCard})
	regResp.Body.Close()
	if regResp.StatusCode != 202 {
		t.Fatalf("worker register: %d", regResp.StatusCode)
	}

	agList := adminCall(pubCookie, pubCSRF, "GET", agBase, "", 200)
	if len(agList["items"].([]any)) != 3 {
		t.Fatalf("expected 3 agents in list: %+v", agList)
	}

	mgrTarget, err := client.GetAgent(ctx, "proj-1", "mgr")
	must(err)
	f := restartFixture{Agent: mgrTarget, DSN: dsn, APIKey: apiKey, Key: signKey}
	f.Agent.CardURL = strings.TrimPrefix(f.Agent.CardURL, srv.URL)
	var accepted string
	if os.Getenv("GATEWAY_TEST_REDIS_ADDR") != "" {
		_, err = db.Exec(ctx, "UPDATE catalog_projects SET max_concurrency=1 WHERE workspace_id='w' AND project_id='proj-1'")
		must(err)
		accepted = checkLostReply(t, f, client, mgrTarget)
	}
	mRes, err := client.SendMessage(ctx, mgrTarget, managerInput("query"))
	must(err)
	mTask := mRes["task"].(map[string]any)
	mTaskID, mCtxID := mTask["id"].(string), mTask["contextId"].(string)

	if accepted != "" && accepted != mTaskID {
		t.Fatal("replay created a second task")
	}
	reqFrame := readWS()
	var mReq outbound.A2ARequestPayload
	must(json.Unmarshal(reqFrame.Payload, &mReq))

	rosterReq, _ := json.Marshal(outbound.RosterQueryPayload{ParentTaskID: mReq.TaskID, RequiredSkills: []string{"sql"}})
	sendWS(outbound.Frame{FrameType: outbound.FrameDispatchRoster, CorrelationID: "ros-1", Payload: rosterReq})
	rosterFrame := readWS()
	var rosterResp outbound.RosterResponsePayload
	must(json.Unmarshal(rosterFrame.Payload, &rosterResp))
	if len(rosterResp.Workers) != 1 || rosterResp.Workers[0].AgentID != wrkID {
		t.Fatalf("unexpected roster: %+v", rosterResp)
	}

	wrkDone := make(chan struct{})
	go func() {
		defer close(wrkDone)
		pr := lpPost("/poll", nil)
		defer pr.Body.Close()
		if pr.StatusCode != 200 {
			t.Errorf("worker poll status %d", pr.StatusCode)
			return
		}
		var wf outbound.Frame
		_ = json.NewDecoder(pr.Body).Decode(&wf)
		var wp outbound.A2ARequestPayload
		_ = json.Unmarshal(wf.Payload, &wp)
		ev, _ := json.Marshal(outbound.A2AEventPayload{
			TaskID: wp.TaskID, AttemptID: wp.AttemptID,
			Status:    &outbound.EventStatus{State: "completed"},
			Artifacts: []*sdk.Artifact{{ID: "c-art", Parts: sdk.ContentParts{sdk.NewDataPart(map[string]any{"rows": 5})}}},
			Metadata:  map[string]any{billing.UsageExtURI: map[string]any{"modelProfile": "sonnet", "inputTokens": 50, "outputTokens": 20, "estimatedCost": "0.01", "currency": "USD"}},
		})
		sr := lpPost("/send", &outbound.Frame{FrameType: outbound.FrameA2AEvent, CorrelationID: wp.AttemptID, Payload: ev})
		sr.Body.Close()
	}()

	delPayload, _ := json.Marshal(outbound.A2ARequestPayload{
		Operation: "send", ParentTaskID: mReq.TaskID, Input: json.RawMessage(`{"sql":"select 1"}`),
		Metadata: map[string]any{dispatch.ManagerDispatchExtURI: map[string]any{"parentTaskId": mReq.TaskID, "requiredSkills": []string{"sql"}}},
	})
	sendWS(outbound.Frame{FrameType: outbound.FrameA2ARequest, CorrelationID: "del-1", Payload: delPayload})
	delResp := readWS()
	<-wrkDone
	if delResp.FrameType != outbound.FrameA2AResponse || !strings.Contains(string(delResp.Payload), `"rows":5`) {
		t.Fatalf("unexpected delegation response: %+v", delResp)
	}

	evIR, _ := json.Marshal(outbound.A2AEventPayload{
		TaskID: mReq.TaskID, AttemptID: mReq.AttemptID,
		Status: &outbound.EventStatus{State: "input-required"}, Output: json.RawMessage(`{"ask":"confirm"}`),
	})
	sendWS(outbound.Frame{FrameType: outbound.FrameA2AEvent, CorrelationID: mReq.AttemptID, Payload: evIR})
	if ack := readWS(); ack.FrameType != outbound.FrameAck {
		t.Fatalf("expected ack for input-required: %+v", ack)
	}

	_, err = client.SendMessage(ctx, mgrTarget, corgi.Object{
		"configuration": corgi.Object{"returnImmediately": true},
		"message":       corgi.Object{"messageId": "mm-2", "taskId": mTaskID, "contextId": mCtxID, "role": "ROLE_USER", "parts": []corgi.Object{{"data": corgi.Object{"confirm": true}}}},
	})
	must(err)

	reqFrame2 := readWS()
	var mReq2 outbound.A2ARequestPayload
	must(json.Unmarshal(reqFrame2.Payload, &mReq2))
	evFinal, _ := json.Marshal(outbound.A2AEventPayload{
		TaskID: mReq2.TaskID, AttemptID: mReq2.AttemptID,
		Status:    &outbound.EventStatus{State: "completed"},
		Artifacts: []*sdk.Artifact{{ID: "m-art", Parts: sdk.ContentParts{sdk.NewDataPart(map[string]any{"final": "ok"})}}},
		Metadata:  map[string]any{billing.UsageExtURI: map[string]any{"modelProfile": "opus", "inputTokens": 30, "outputTokens": 15, "estimatedCost": "0.02", "currency": "USD"}},
	})
	sendWS(outbound.Frame{FrameType: outbound.FrameA2AEvent, CorrelationID: mReq2.AttemptID, Payload: evFinal})
	if ack := readWS(); ack.FrameType != outbound.FrameAck {
		t.Fatalf("expected ack for final complete: %+v", ack)
	}

	getReq, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/v1/projects/proj-1/agents/mgr/http/v1/tasks/"+mTaskID, nil)
	getReq.Header.Set("Authorization", "Bearer "+apiKey)
	getReq.Header.Set("A2A-Extensions", a2a.ReceiptURI)
	getResp, err := srv.Client().Do(getReq)
	must(err)
	defer getResp.Body.Close()
	var finalTask map[string]any
	must(json.NewDecoder(getResp.Body).Decode(&finalTask))
	finalData, _ := json.Marshal(finalTask["artifacts"].([]any)[0].(map[string]any)["parts"].([]any)[0].(map[string]any)["data"])
	finalRcpt := finalTask["metadata"].(map[string]any)[a2a.ReceiptURI].(map[string]any)
	if !corgi.VerifyReceipt(finalRcpt, keys, mTaskID, finalData) {
		t.Fatalf("Seam 2 manager receipt verification failed: %+v", finalTask)
	}

	checkRecoveryExamples(t, srv.URL, apiKey, recoveredExecution{task: mTaskID, message: "mm-1"})

	costs := adminCall(pubCookie, pubCSRF, "GET", "/v1/admin/costs?workspaceId=w&projectId=proj-1", "", 200)
	if len(costs["entries"].([]any)) != 3 {
		t.Fatalf("expected 3 cost ledger entries (direct+worker+manager), got %+v", costs)
	}
	auth := stopAuth{
		hub: hub, engine: engine, credential: mgrCred["credential"].(map[string]any)["credentialId"].(string),
		reconnect: func(token string) {
			conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": []string{"Bearer " + token}}})
			must(err)
			t.Cleanup(func() { _ = conn.CloseNow() })
			mgrWS = conn
			sendWS(outbound.Frame{FrameType: outbound.FrameRegister, Payload: mgrCard})
			if readWS().FrameType != outbound.FrameAck {
				t.Fatal("replacement registration failed")
			}
		},
	}
	fixture := stopFixture{client, mgrTarget, mgrID, sendWS, readWS, lpPost, auth}
	execution := fixture.check(t)
	checkRecoveryExamples(t, srv.URL, apiKey, execution)
	t.Run("supervised", func(t *testing.T) { fixture.supervised(t, srv.URL) })
	srv.Close()
	f.TaskID = mTaskID
	f.run(t)
}
