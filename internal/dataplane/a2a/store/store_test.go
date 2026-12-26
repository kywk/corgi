package store

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"testing"
	"time"

	sdk "github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/whippet/corgi/internal/catalog"
	"github.com/whippet/corgi/internal/dataplane/a2a"
	"github.com/whippet/corgi/internal/governance"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/platform/database"
	"github.com/whippet/corgi/internal/protocol"
	"github.com/whippet/corgi/internal/testdb"
)

func TestEncodeAndDecodeMultimodalParts(t *testing.T) {
	dataPart := sdk.NewDataPart(map[string]any{"z": 1e3, "big": json.Number("9007199254740993"), "a": true})
	kind, media, body, sha, err := encodePart(dataPart)
	if err != nil || kind != "data" || media != "application/json" || string(body) != `{"a":true,"big":9007199254740993,"z":1000}` {
		t.Fatalf("data encode mismatch: kind=%s media=%s body=%s err=%v", kind, media, body, err)
	}
	out, err := decodeInlinePart(kind, body, sha, media)
	if err != nil || out.Kind != "data" || string(out.Body) != string(body) {
		t.Fatalf("data decode mismatch: %+v err=%v", out, err)
	}

	txtPart := sdk.NewTextPart("hello world")
	kind, media, body, sha, err = encodePart(txtPart)
	if err != nil || kind != "text" || media != "text/plain" {
		t.Fatalf("text encode mismatch: kind=%s media=%s err=%v", kind, media, err)
	}
	out, err = decodeInlinePart(kind, body, sha, media)
	if err != nil || out.Kind != "text" || string(out.Body) != "hello world" {
		t.Fatalf("text decode mismatch: %+v err=%v", out, err)
	}

	urlPart := sdk.NewFileURLPart("https://files.invalid/out.pdf", "application/pdf")
	kind, media, body, sha, err = encodePart(urlPart)
	if err != nil || kind != "file" || media != "application/pdf" {
		t.Fatalf("url encode mismatch: kind=%s media=%s err=%v", kind, media, err)
	}
	out, err = decodeInlinePart(kind, body, sha, media)
	if err != nil || out.Kind != "file" || out.URL != "https://files.invalid/out.pdf" {
		t.Fatalf("url decode mismatch: %+v err=%v", out, err)
	}

	rawPart := sdk.NewRawPart([]byte("binary-payload"))
	rawPart.MediaType = "application/octet-stream"
	kind, media, body, sha, err = encodePart(rawPart)
	if err != nil || kind != "file" || media != "application/octet-stream" {
		t.Fatalf("raw encode mismatch: kind=%s media=%s err=%v", kind, media, err)
	}
	out, err = decodeInlinePart(kind, body, sha, media)
	if err != nil || out.Kind != "file" || string(out.Body) != "binary-payload" {
		t.Fatalf("raw decode mismatch: %+v err=%v", out, err)
	}
}

func TestStoreDirectGroupReceiptAndLimitsDB(t *testing.T) {
	ctx := t.Context()
	db, err := database.Open(ctx, testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	ids := identity.New(db)
	if err := ids.PutWorkspace(ctx, identity.Workspace{ID: "w", Name: "W", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	cat := catalog.Store{Pool: db}
	scope := catalog.Scope{WorkspaceID: "w", ProjectID: "p"}
	if err := cat.CreateProject(ctx, catalog.Project{Scope: scope, Slug: "proj", Name: "P", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := ids.PutClient(ctx, identity.AccessClient{WorkspaceID: "w", ClientID: "c", Name: "C", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := ids.ReplaceGrants(ctx, identity.ClientRef{WorkspaceID: "w", ClientID: "c"}, []string{"p"}); err != nil {
		t.Fatal(err)
	}
	if _, err := ids.IssueKey(ctx, identity.APIKey{ClientRef: identity.ClientRef{WorkspaceID: "w", ClientID: "c"}, KeyID: "k1", Projects: []string{"p"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `UPDATE catalog_projects SET max_concurrency=1 WHERE workspace_id='w' AND project_id='p'`); err != nil {
		t.Fatal(err)
	}

	card := json.RawMessage(`{"name":"D1","version":"1","capabilities":{"streaming":true},"supportedInterfaces":[{"url":"https://d1.invalid/a2a","protocolBinding":"HTTP+JSON","protocolVersion":"1.0"}]}`)
	if err := cat.CreateUpstreamAgent(ctx, catalog.UpstreamAgent{
		Agent: catalog.Agent{Scope: scope, AgentID: "d1", Name: "D1"}, Alias: "d1",
		ConnectionMode: "direct", Role: "worker", Endpoint: "https://d1.invalid/a2a",
		AuthType: "bearer", CredentialRef: "v1:sealed", AgentCard: card,
	}); err != nil {
		t.Fatal(err)
	}
	if err := cat.CreateUpstreamAgent(ctx, catalog.UpstreamAgent{
		Agent: catalog.Agent{Scope: scope, AgentID: "o1", Name: "O1"}, Alias: "o1",
		ConnectionMode: "outbound", Role: "worker",
	}); err != nil {
		t.Fatal(err)
	}
	if err := cat.CreateGroup(ctx, catalog.AgentGroup{
		Scope: scope, GroupID: "grp", Name: "Group", Priorities: map[string]int{"d1": 2, "o1": 1},
	}); err != nil {
		t.Fatal(err)
	}
	for _, actor := range []string{"pub", "rev"} {
		if err := ids.CreateAdmin(ctx, identity.AdminUser{ID: actor, Login: actor, Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	pubCard := json.RawMessage(`{"amount":"1.50","currency":"USD","businessContractSchema":{"type":"object"}}`)
	if err := cat.CreateTarget(ctx, catalog.PublishedTarget{Scope: scope, Alias: "d1", AgentID: "d1", Card: pubCard}); err != nil {
		t.Fatal(err)
	}
	gov := governance.Store{Pool: db}
	for _, alias := range []string{"d1", "grp"} {
		target := governance.Target{WorkspaceID: "w", ProjectID: "p", Alias: alias, Revision: 1}
		if err := gov.Submit(ctx, target, "r-"+alias, "pub"); err != nil {
			t.Fatal(err)
		}
		if err := gov.Review(ctx, target, governance.Decision{ID: "r-" + alias, Actor: "rev", Approve: true}); err != nil {
			t.Fatal(err)
		}
	}

	pub, key, _ := ed25519.GenerateKey(nil)
	s := Tasks{
		Pool: db, Caller: a2a.Caller{ProjectGrant: identity.ProjectGrant{WorkspaceID: "w", ProjectID: "p", ClientID: "c"}, KeyID: "k1"},
		ReceiptKey: pub, ReceiptSigner: key, KeyID: "kid",
	}

	// Lookup direct agent even with Amount set.
	route, err := s.Lookup(ctx, protocol.Target{Alias: "d1", Action: "invoke"})
	if err != nil || route.Amount != "1.50" || route.Remote == nil || route.RemoteMember == nil || route.RemoteMember.CredentialRef != "v1:sealed" || !route.RemoteMember.Streaming {
		t.Fatalf("unexpected direct route: %+v err=%v", route, err)
	}

	// Lookup group loads members in priority ASC order (o1=1 before d1=2).
	grpRoute, err := s.Lookup(ctx, protocol.Target{Alias: "grp", Action: "invoke"})
	if err != nil || len(grpRoute.Members) != 2 || grpRoute.Members[0].AgentID != "o1" || grpRoute.Members[1].AgentID != "d1" {
		t.Fatalf("unexpected group route: %+v err=%v", grpRoute, err)
	}

	// RecordRemoteAttempt working -> CheckSendLimit(true) blocks 2nd new task, allows resume.
	msg := protocol.Message{Alias: "d1", MessageID: "m1", Input: json.RawMessage(`{}`)}
	workingTask, _, err := s.RecordRemoteAttempt(ctx, route, msg, &sdk.Task{ID: "up-1", ContextID: "up-ctx", Status: sdk.TaskStatus{State: sdk.TaskStateWorking}})
	if err != nil || workingTask.Status != "running" {
		t.Fatalf("working record failed: %+v err=%v", workingTask, err)
	}
	var rl *a2a.RateLimitError
	if err := s.CheckSendLimit(ctx, s.Caller, true); !errors.As(err, &rl) {
		t.Fatalf("expected RateLimitError on max_concurrency=1, got %v", err)
	}
	if err := s.CheckSendLimit(ctx, s.Caller, false); err != nil {
		t.Fatalf("expected resume to bypass max_concurrency, got %v", err)
	}

	// Complete with multimodal artifacts + verify signed receipt/v1.
	msg.TaskID = workingTask.ID
	msg.ContextID = workingTask.ContextID
	doneTask, _, err := s.RecordRemoteAttempt(ctx, route, msg, &sdk.Task{
		ID: "up-1", ContextID: "up-ctx", Status: sdk.TaskStatus{State: sdk.TaskStateCompleted},
		Artifacts: []*sdk.Artifact{{
			ID: "a1",
			Parts: sdk.ContentParts{
				sdk.NewDataPart(map[string]any{"z": 1, "a": 2}),
				sdk.NewTextPart("done"),
				sdk.NewFileURLPart("https://files.invalid/r.txt", "text/plain"),
			},
		}},
	})
	if err != nil || doneTask.Status != "succeeded" || len(doneTask.Artifacts) != 3 {
		t.Fatalf("completed record failed: %+v err=%v", doneTask, err)
	}
	rcpt, _, err := s.Evidence(ctx, doneTask)
	if err != nil || rcpt == nil {
		t.Fatalf("evidence failed: %v", err)
	}
	if err := rcpt.Verify(pub, "kid", doneTask.Artifacts[0].Parts[0].Body); err != nil {
		t.Fatalf("receipt verification failed: %v", err)
	}
	// After completion, active task count is 0, so new tasks are permitted again.
	ctx2, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if err := s.CheckSendLimit(ctx2, s.Caller, true); err != nil {
		t.Fatalf("expected limit reset after completion, got %v", err)
	}
}

func openDirectStoreTest(t *testing.T) (*pgxpool.Pool, Tasks, a2a.Route) {
	t.Helper()
	ctx := t.Context()
	db, err := database.Open(ctx, testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)

	ids := identity.New(db)
	if err := ids.PutWorkspace(ctx, identity.Workspace{ID: "w", Name: "W", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	cat := catalog.Store{Pool: db}
	scope := catalog.Scope{WorkspaceID: "w", ProjectID: "p"}
	if err := cat.CreateProject(ctx, catalog.Project{Scope: scope, Slug: "proj", Name: "P", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := ids.PutClient(ctx, identity.AccessClient{WorkspaceID: "w", ClientID: "c", Name: "C", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := ids.ReplaceGrants(ctx, identity.ClientRef{WorkspaceID: "w", ClientID: "c"}, []string{"p"}); err != nil {
		t.Fatal(err)
	}
	if _, err := ids.IssueKey(ctx, identity.APIKey{ClientRef: identity.ClientRef{WorkspaceID: "w", ClientID: "c"}, KeyID: "k1", Projects: []string{"p"}}); err != nil {
		t.Fatal(err)
	}
	card := json.RawMessage(`{"name":"D1","version":"1","capabilities":{"streaming":true},"supportedInterfaces":[{"url":"https://d1.invalid/a2a","protocolBinding":"HTTP+JSON","protocolVersion":"1.0"}]}`)
	if err := cat.CreateUpstreamAgent(ctx, catalog.UpstreamAgent{
		Agent: catalog.Agent{Scope: scope, AgentID: "d1", Name: "D1"}, Alias: "d1",
		ConnectionMode: "direct", Role: "worker", Endpoint: "https://d1.invalid/a2a",
		AuthType: "bearer", CredentialRef: "v1:sealed", AgentCard: card,
	}); err != nil {
		t.Fatal(err)
	}
	for _, actor := range []string{"pub", "rev"} {
		if err := ids.CreateAdmin(ctx, identity.AdminUser{ID: actor, Login: actor, Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	if err := cat.CreateTarget(ctx, catalog.PublishedTarget{Scope: scope, Alias: "d1", AgentID: "d1", Card: json.RawMessage(`{"businessContractSchema":{"type":"object"}}`)}); err != nil {
		t.Fatal(err)
	}
	gov := governance.Store{Pool: db}
	target := governance.Target{WorkspaceID: "w", ProjectID: "p", Alias: "d1", Revision: 1}
	if err := gov.Submit(ctx, target, "r-d1", "pub"); err != nil {
		t.Fatal(err)
	}
	if err := gov.Review(ctx, target, governance.Decision{ID: "r-d1", Actor: "rev", Approve: true}); err != nil {
		t.Fatal(err)
	}
	s := Tasks{Pool: db, Caller: a2a.Caller{ProjectGrant: identity.ProjectGrant{WorkspaceID: "w", ProjectID: "p", ClientID: "c"}, KeyID: "k1"}}
	route, err := s.Lookup(ctx, protocol.Target{Alias: "d1", Action: "invoke"})
	if err != nil {
		t.Fatal(err)
	}
	return db, s, route
}

func TestRecordRemoteResumeWorkingFromInterruptedDB(t *testing.T) {
	ctx := t.Context()
	db, s, route := openDirectStoreTest(t)

	for _, tc := range []struct {
		name         string
		initialState sdk.TaskState
		wantInitial  string
		wantAttempts int
	}{
		{name: "input-required", initialState: sdk.TaskStateInputRequired, wantInitial: "waiting_input", wantAttempts: 2},
		{name: "auth-required", initialState: sdk.TaskStateAuthRequired, wantInitial: "waiting_auth", wantAttempts: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sent := time.Now().UTC().Add(-time.Second).Truncate(time.Microsecond)
			route.RemoteDispatch = &sent
			upID := sdk.TaskID("up-" + tc.name)
			msg := protocol.Message{Alias: "d1", MessageID: "m-" + tc.name, Input: json.RawMessage(`{}`)}
			interrupted, err := s.RecordRemote(ctx, route, msg, &sdk.Task{
				ID: upID, ContextID: "up-ctx", Status: sdk.TaskStatus{State: tc.initialState},
			})
			if err != nil || interrupted.Status != tc.wantInitial {
				t.Fatalf("initial RecordRemote failed: task=%+v err=%v", interrupted, err)
			}

			route.RemoteDispatch = nil
			resumeMsg := protocol.Message{Alias: "d1", TaskID: interrupted.ID, ContextID: interrupted.ContextID, MessageID: "m-resume-" + tc.name, Input: json.RawMessage(`{"answer":"ok"}`)}
			resumed, err := s.RecordRemote(ctx, route, resumeMsg, &sdk.Task{
				ID: upID, ContextID: "up-ctx", Status: sdk.TaskStatus{State: sdk.TaskStateWorking},
			})
			if err != nil || resumed.Status != "running" || resumed.Version != interrupted.Version+1 {
				t.Fatalf("resume to working failed: resumed=%+v interrupted=%+v err=%v", resumed, interrupted, err)
			}

			var dbStatus string
			var openAttempts int
			if err := db.QueryRow(ctx, `SELECT status FROM scheduler_tasks WHERE task_id=$1`, interrupted.ID).Scan(&dbStatus); err != nil {
				t.Fatal(err)
			}
			if err := db.QueryRow(ctx, `SELECT count(*) FROM scheduler_task_attempts WHERE task_id=$1 AND finished_at IS NULL`, interrupted.ID).Scan(&openAttempts); err != nil {
				t.Fatal(err)
			}
			if dbStatus != "working" || openAttempts != 1 {
				t.Fatalf("unexpected DB state after resume: status=%q openAttempts=%d", dbStatus, openAttempts)
			}

			// Reconciling while already working must stay working without bumping version.
			reconciled, err := s.RecordRemote(ctx, route, resumeMsg, &sdk.Task{
				ID: upID, ContextID: "up-ctx", Status: sdk.TaskStatus{State: sdk.TaskStateWorking},
			})
			if err != nil || reconciled.Status != "running" || reconciled.Version != resumed.Version {
				t.Fatalf("working->working reconcile failed: reconciled=%+v resumed=%+v err=%v", reconciled, resumed, err)
			}

			done, err := s.RecordRemote(ctx, route, resumeMsg, &sdk.Task{
				ID: upID, ContextID: "up-ctx", Status: sdk.TaskStatus{State: sdk.TaskStateCompleted},
			})
			if err != nil || done.Status != "succeeded" {
				t.Fatalf("complete after resume failed: done=%+v err=%v", done, err)
			}

			var transitions, attempts int
			var accepted time.Time
			err = db.QueryRow(ctx, `SELECT count(*),count(DISTINCT attempt_id),max(accepted_at)
 FROM monitoring_events WHERE task_id=$1`, interrupted.ID).Scan(&transitions, &attempts, &accepted)
			if err != nil || transitions != 3 || attempts != tc.wantAttempts || !accepted.Equal(sent) {
				t.Fatal(transitions, attempts, accepted, err)
			}
			if _, err := s.RecordRemote(ctx, route, resumeMsg, &sdk.Task{
				ID: upID, ContextID: "up-ctx", Status: sdk.TaskStatus{State: sdk.TaskStateWorking},
			}); !errors.Is(err, protocol.ErrState) {
				t.Fatalf("expected ErrState transitioning completed->working, got %v", err)
			}
		})
	}
}
