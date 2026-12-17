package integration

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/gateway"
)

type spQuotaFixture struct {
	cfg     gateway.Config
	db      *sql.DB
	parents [2]string
	tokens  [2]string
	client  string
	urls    [2]string
	stop    [2]func()
	now     atomic.Int64
}

func spQuotaSetup(t *testing.T, separateClients bool) *spQuotaFixture {
	t.Helper()
	f := &spQuotaFixture{cfg: governanceTestConfig(t)}
	db, err := sql.Open("postgres", f.cfg.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	f.db = db
	t.Cleanup(func() { db.Close() })
	h := bootstrapHarness(t, f.cfg, workspace)
	defer h.stop()
	a := h.createProject(t, workspace, "testing", "default", []string{modelID}, nil)
	b := h.createProject(t, workspace, "reporting", "default", []string{modelID}, nil)
	f.parents = [2]string{a.id, b.id}
	first := h.admin.issueKey(t, "quota-one", a, b)
	f.client = first.Key.AccessClient
	body := h.admin.keyBody(t, "quota-two", a, b)
	if !separateClients {
		body["accessClient"] = f.client
	}
	second := readJSON[consumerEventKey](t, h.admin.want(t, 201, "POST", workspaceKeys(workspace), body))
	if f.client == "" || second.Key.AccessClient == "" || (second.Key.AccessClient != f.client) != separateClients || first.Key.LineageID == second.Key.LineageID || second.Token == "" {
		t.Fatal("expected two distinct key lineages with the requested client scope")
	}
	f.tokens = [2]string{first.Token, second.Token}
	login, stop := reviewDirectory(t, f.cfg, workspace)
	defer stop()
	admin := login("reviewer")
	for _, parent := range f.parents {
		for i, client := range []string{f.client, second.Key.AccessClient} {
			if i == 1 && !separateClients {
				break
			}
			admin.want(t, 200, "PATCH", projectPath(workspace, parent)+"/subproject-policy", object{
				"revision": i + 1, "accessClient": client, "createSubproject": true,
			})
		}
	}
	f.cfg.BootstrapToken = rand.Text()
	f.now.Store(time.Now().UTC().Truncate(time.Second).Add(time.Second).Unix())
	f.spQuotaStart(t)
	return f
}

func (f *spQuotaFixture) spQuotaStart(t *testing.T) {
	t.Helper()
	for i := range f.urls {
		app, err := gateway.OpenWithClock(t.Context(), f.cfg, gateway.AdminConfig{}, func() time.Time { return time.Unix(f.now.Load(), 0).UTC() })
		if err != nil {
			t.Fatal(err)
		}
		server := httptest.NewServer(app.Handler())
		f.urls[i] = server.URL
		f.stop[i] = sync.OnceFunc(func() { server.Close(); app.Close() })
		t.Cleanup(f.stop[i])
	}
}

type spQuotaRequest struct {
	base, token, parent, key, external, name string
}

func (f *spQuotaFixture) spQuotaNew(instance, parent int, external string) spQuotaRequest {
	return spQuotaRequest{f.urls[instance], f.tokens[instance], f.parents[parent], "create-" + external, external, "結帳流程測試"}
}

type spQuotaResult struct {
	request spQuotaRequest
	status  int
	retry   string
	err     error
	body    struct {
		ID, ParentProjectID, ExternalProjectID, Name string
		Error                                        struct{ Code string }
	}
}

func (r spQuotaRequest) spQuotaPost(ctx context.Context) spQuotaResult {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out := spQuotaResult{request: r}
	body, err := json.Marshal(object{"externalProjectId": r.external, "name": r.name})
	if err != nil {
		out.err = err
		return out
	}
	req, err := http.NewRequestWithContext(ctx, "POST", r.base+"/v1/projects/"+r.parent+"/subprojects", bytes.NewReader(body))
	if err != nil {
		out.err = err
		return out
	}
	req.Header.Set("Authorization", "Bearer "+r.token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", r.key)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		out.err = err
		return out
	}
	defer res.Body.Close()
	out.status = res.StatusCode
	out.retry = res.Header.Get("Retry-After")
	out.err = json.NewDecoder(res.Body).Decode(&out.body)
	return out
}

func (out spQuotaResult) spQuotaCheck(t *testing.T, status int, code string) string {
	t.Helper()
	r, b := out.request, out.body
	if out.err != nil || out.status != status || b.Error.Code != code {
		t.Fatalf("%s: HTTP %d %q (%v), want %d %q", r.external, out.status, b.Error.Code, out.err, status, code)
	}
	if status < 300 && (b.ID == "" || b.ParentProjectID != r.parent || b.ExternalProjectID != r.external || b.Name != r.name) {
		t.Fatalf("%s: unexpected summary %+v", r.external, b)
	}
	return b.ID
}

func spQuotaRace(t *testing.T, a, b spQuotaRequest) (spQuotaResult, spQuotaResult) {
	t.Helper()
	start := make(chan struct{})
	done := make(chan spQuotaResult, 2)
	for _, r := range []spQuotaRequest{a, b} {
		go func() { <-start; done <- r.spQuotaPost(t.Context()) }()
	}
	close(start)
	x, y := <-done, <-done
	if y.status == 201 {
		x, y = y, x
	}
	x.spQuotaCheck(t, 201, "")
	return x, y
}

func (f *spQuotaFixture) spQuotaCount(t *testing.T, total, active int) {
	t.Helper()
	var rows, live int
	if err := f.db.QueryRow(`SELECT count(*),count(*) FILTER (WHERE archived_at IS NULL)
 FROM gateway_subprojects WHERE parent_workspace_id=$1`, workspace).Scan(&rows, &live); err != nil {
		t.Fatal(err)
	}
	expect(t, "persisted children", rows, total)
	expect(t, "unarchived children", live, active)
}

func TestSubprojectAC04Quota(t *testing.T) {
	t.Run("Replay", func(t *testing.T) {
		f := spQuotaSetup(t, false)
		a, b := f.spQuotaNew(0, 0, "WS-001"), f.spQuotaNew(1, 0, "WS-001")
		a.key, b.key = "create-1", "create-1"
		winner, replay := spQuotaRace(t, a, b)
		expect(t, "concurrent replay", replay.spQuotaCheck(t, 200, ""), winner.body.ID)
		b.name = "不同名稱"
		b.spQuotaPost(t.Context()).spQuotaCheck(t, 409, "idempotency_conflict")
		b.key = "new-key"
		b.spQuotaPost(t.Context()).spQuotaCheck(t, 409, "external_project_id_conflict")
		b.name = a.name
		expect(t, "fresh key", b.spQuotaPost(t.Context()).spQuotaCheck(t, 200, ""), winner.body.ID)
		f.spQuotaCount(t, 1, 1)

		lost := f.spQuotaNew(0, 0, "lost")
		proxy := newGatewayProxy(t, lost.base)
		path := "/v1/projects/" + lost.parent + "/subprojects"
		proxy.dropNext(path, 201)
		lost.base = proxy.base
		if out := lost.spQuotaPost(t.Context()); out.err == nil || out.status != 0 {
			t.Fatal("expected a lost HTTP response")
		}
		expect(t, "committed before disconnect", proxy.count(path, 201), 1)
		f.spQuotaCount(t, 2, 2)
		for _, stop := range f.stop {
			stop()
		}
		f.spQuotaStart(t)
		retry := f.spQuotaNew(1, 0, "lost")
		id := retry.spQuotaPost(t.Context()).spQuotaCheck(t, 200, "")
		retry.key = "another-key"
		expect(t, "lost response replay", retry.spQuotaPost(t.Context()).spQuotaCheck(t, 200, ""), id)
		a.base = f.urls[1]
		expect(t, "restarted Gateway", a.spQuotaPost(t.Context()).spQuotaCheck(t, 200, ""), winner.body.ID)
		a.external = "changed-after-restart"
		a.spQuotaPost(t.Context()).spQuotaCheck(t, 409, "idempotency_conflict")
		f.spQuotaCount(t, 2, 2)
	})

	t.Run("RollingMinute", func(t *testing.T) {
		f := spQuotaSetup(t, false)
		// Different idempotency keys must still consume just one slot.
		other := f.spQuotaNew(1, 0, "first")
		other.key = "independent-retry"
		created, duplicate := spQuotaRace(t, f.spQuotaNew(0, 0, "first"), other)
		expect(t, "same external ID", duplicate.spQuotaCheck(t, 200, ""), created.body.ID)
		f.now.Add(10)
		for i := range 8 {
			f.spQuotaNew(i%2, (i/2)%2, fmt.Sprintf("minute-%d", i)).spQuotaPost(t.Context()).spQuotaCheck(t, 201, "")
		}
		tenth, eleventh := spQuotaRace(t, f.spQuotaNew(0, 0, "ten"), f.spQuotaNew(1, 1, "eleven"))
		eleventh.spQuotaCheck(t, 429, "rate_limited")
		expect(t, "oldest expires in seconds", eleventh.retry, "50")
		f.spQuotaCount(t, 10, 10)
		expect(t, "replay at rate limit", created.request.spQuotaPost(t.Context()).spQuotaCheck(t, 200, ""), created.body.ID)
		f.spQuotaArchive(t, tenth.body.ID)
		f.now.Add(49)
		blocked := eleventh.request.spQuotaPost(t.Context())
		blocked.spQuotaCheck(t, 429, "rate_limited")
		expect(t, "second 59", blocked.retry, "1")
		f.now.Add(1)
		eleventh.request.spQuotaPost(t.Context()).spQuotaCheck(t, 201, "")
		f.spQuotaNew(1, 0, "twelfth").spQuotaPost(t.Context()).spQuotaCheck(t, 429, "rate_limited")
		f.spQuotaCount(t, 11, 10)
	})

	t.Run("LastSlot", func(t *testing.T) {
		f := spQuotaSetup(t, true)
		f.spQuotaSeed(t)
		f.spQuotaCount(t, 99, 99)
		winner, loser := spQuotaRace(t, f.spQuotaNew(0, 0, "last-a"), f.spQuotaNew(1, 0, "last-b"))
		loser.spQuotaCheck(t, 409, "subproject_limit_exceeded")
		f.spQuotaCount(t, 100, 100)
		replay := winner.request
		expect(t, "full parent replay", replay.spQuotaPost(t.Context()).spQuotaCheck(t, 200, ""), winner.body.ID)
		replay.key = "fresh"
		expect(t, "full parent lookup", replay.spQuotaPost(t.Context()).spQuotaCheck(t, 200, ""), winner.body.ID)
		f.spQuotaArchive(t, winner.body.ID)
		winner.request.spQuotaPost(t.Context()).spQuotaCheck(t, 409, "invalid_state")
		loser.request.spQuotaPost(t.Context()).spQuotaCheck(t, 201, "")
		f.spQuotaNew(0, 0, "overflow").spQuotaPost(t.Context()).spQuotaCheck(t, 409, "subproject_limit_exceeded")
		f.spQuotaCount(t, 101, 100)
	})
}

// SP1 has no transfer or archive endpoint. Keep each fixture change atomic
// and let the Flyway triggers create the initial epoch and derived access.
func (f *spQuotaFixture) spQuotaChange(t *testing.T, change func(func(int64, string, ...any))) {
	t.Helper()
	tx, err := f.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	change(func(want int64, query string, args ...any) {
		t.Helper()
		result, err := tx.Exec(query, args...)
		if err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		rows, err := result.RowsAffected()
		if err != nil || rows != want {
			t.Fatalf("%s: affected %d, want %d (%v)", query, rows, want, err)
		}
	})
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func (f *spQuotaFixture) spQuotaSeed(t *testing.T) {
	t.Helper()
	f.spQuotaChange(t, func(exec func(int64, string, ...any)) {
		exec(1, `INSERT INTO gateway_workspaces(id,name) VALUES ('destination','Destination')`)
		exec(99, `INSERT INTO gateway_projects(workspace_id,slug,name,background,policy,policy_version,limits,status)
 SELECT workspace_id,'seed-'||n,'Seed '||n,background,policy,policy_version,limits,'suspended'
 FROM gateway_projects CROSS JOIN generate_series(1,99) n WHERE workspace_id=$1 AND id=$2`, workspace, f.parents[0])
		exec(99, `INSERT INTO gateway_subprojects(workspace_id,project_id,parent_workspace_id,parent_project_id,
 external_id,creator_access_client_id,created_at)
 SELECT workspace_id,id,workspace_id,$2,slug,$3,now()-interval '1 day' FROM gateway_projects
 WHERE workspace_id=$1 AND slug LIKE 'seed-%'`, workspace, f.parents[0], f.client)
		exec(1, `INSERT INTO gateway_projects(workspace_id,id,slug,name,background,policy,policy_version,limits,status)
 SELECT 'destination',id,slug,name,background,policy,policy_version,limits,'suspended'
 FROM gateway_projects WHERE workspace_id=$1 AND slug='seed-1'`, workspace)
		exec(1, `UPDATE gateway_subprojects SET workspace_id='destination',epoch=2,revision=revision+1
 WHERE parent_project_id=$1 AND external_id='seed-1'`, f.parents[0])
		exec(1, `UPDATE gateway_subproject_epochs SET ended_at=now() WHERE epoch=1 AND project_id IN
 (SELECT project_id FROM gateway_subprojects WHERE workspace_id='destination')`)
		exec(1, `INSERT INTO gateway_subproject_epochs(project_id,epoch,workspace_id,started_at,actor_id)
 SELECT project_id,epoch,workspace_id,now(),'reviewer' FROM gateway_subprojects WHERE workspace_id='destination'`)
	})
}

func (f *spQuotaFixture) spQuotaArchive(t *testing.T, id string) {
	t.Helper()
	f.spQuotaChange(t, func(exec func(int64, string, ...any)) {
		exec(1, `UPDATE gateway_projects SET status='archived' WHERE workspace_id=$1 AND id=$2`, workspace, id)
		exec(1, `UPDATE gateway_subprojects SET archived_at=$1,revision=revision+1 WHERE project_id=$2`, time.Unix(f.now.Load(), 0), id)
	})
}
