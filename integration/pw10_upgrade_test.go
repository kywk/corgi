package integration

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/lib/pq"
	"github.com/whippet/corgi"
	core "github.com/whippet/corgi/internal/gateway"
	"github.com/whippet/corgi/internal/modelmeter"
)

const (
	pw10Database = "host=/var/run/postgresql user=corgi dbname=corgi password=n6-fixture-postgres sslmode=disable connect_timeout=3"
	pw10Address  = "127.0.0.1:18080"
	pw10Admin    = "pw10-fixture-admin"
	pw10Receipt  = "pw10-synthetic-completion"
)

type pw10Tenant struct {
	ptTenant
	mapping gateway.WorkbenchScopeMapping
	legacy  pw10Job
}

type pw10Job struct {
	request ptTaskRequest
	task    gateway.Task
	work    ptWork
	costs   pw10Costs
}

func TestPW10UpgradeRollback(t *testing.T) {
	if os.Getenv("CORGI_PW10_UPGRADE") != "1" {
		t.Skip("run the isolated PostgreSQL rehearsal with integration/pw10.sh upgrade")
	}
	db, err := sql.Open("postgres", pw10Database)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	var started time.Time
	var fresh bool
	var cluster string
	if err := db.QueryRow(`SELECT clock_timestamp(), NOT EXISTS (
		SELECT 1 FROM pg_catalog.pg_tables WHERE schemaname='public'), system_identifier::text FROM pg_control_system()`).
		Scan(&started, &fresh, &cluster); err != nil {
		t.Fatal(err)
	}
	if !fresh {
		t.Fatal("PW10 requires a fresh PostgreSQL fixture database")
	}
	from := started.UTC().Add(-time.Minute).Truncate(time.Second)
	t.Logf("PostgreSQL cluster=%s database=corgi since=%s", cluster, from.Format(time.RFC3339))

	f := loadPTFixture(t)
	tenants := make([]pw10Tenant, 0, len(f.Tenants))
	var revoked ptTenant
	var upgradedMigrations []int64
	var cutover pw10Job
	if !t.Run("legacy_seed", func(t *testing.T) {
		h, process := startPW10Gateway(t, "legacy")
		defer process.stop(t)
		expect(t, "07b09a9 last migration", slices.Max(pw10MigrationVersions(t, db)), int64(27))
		legacyFixture := f
		legacyFixture.preLineageKeys = true
		for _, config := range f.Tenants {
			p := legacyFixture.provision(t, h, config, gateway.AgentPricing{Kind: "fixed", AmountMinor: priceMinor, Currency: priceCurrency})
			p.discover(t, f)
			p.worker.headers = pw10PriceModel(t, h.admin, p, from)
			request := p.newRequest(f, "pw10-before-upgrade")
			var id string
			if p.Project == f.Upgrade.Project {
				op := p.replaySubmission(t, h, f)
				request, id = op.Request, op.TaskID
				revoked = p
				revoked.issueKey(t, h.admin, legacyFixture)
			} else {
				id = p.submit(t, request)
			}
			mapping := gateway.WorkbenchScopeMapping{
				LegacyScope: gateway.Scope{ProjectID: p.Project, WorkspaceID: f.Workspace},
				Scope:       gateway.Scope{WorkspaceID: p.Project + "-team", ProjectID: p.Project + "-qa"},
				Source:      "synthetic/integration/product-tenants", ConfirmedBy: f.User,
			}
			tenants = append(tenants, pw10Tenant{p, mapping, pw10Complete(t, h.admin, f, p, from, request, id)})
			t.Logf("scope %s/%s => %s/%s source_key=%s", p.Project, f.Workspace, mapping.Scope.WorkspaceID, mapping.Scope.ProjectID, p.keyID)
		}
		expect(t, "pilot with a separate revocation probe", revoked.Project, f.Upgrade.Project)
	}) {
		return
	}

	if !t.Run("candidate_upgrade_and_cutover", func(t *testing.T) {
		h, process := startPW10Gateway(t, "candidate")
		defer process.stop(t)
		upgradedMigrations = pw10MigrationVersions(t, db)
		for version := int64(28); version <= 33; version++ {
			expect(t, fmt.Sprintf("migration %03d applied", version), slices.Contains(upgradedMigrations, version), true)
		}
		var asOf time.Time
		if err := db.QueryRow(`SELECT clock_timestamp()`).Scan(&asOf); err != nil {
			t.Fatal(err)
		}
		pw10BackfillTwice(t, tenants, f, revoked.keyID, asOf.UTC())
		for _, tenant := range tenants {
			p := pw10At(h.admin, tenant.ptTenant)
			p.discover(t, f)
			pw10Replay(t, p, tenant.legacy)
			pw10CheckReads(t, h.admin, tenant, p, from, tenant.legacy)
			for _, other := range tenants {
				if other.Project == p.Project {
					continue
				}
				ptError(t, p.consumer, 404, "not_found", "GET", "/v1/tasks/"+other.legacy.task.ID, nil)
				ptError(t, p.consumer, 404, "not_found", "GET", "/v1/workbench/tasks/"+other.legacy.task.ID, nil)
				ptError(t, p.consumer, 404, "not_found", "POST", "/v1/tasks", other.legacy.request)
			}
			outside := p.newRequest(f, "pw10-outside-workspace")
			outside.Workspace = f.Ungranted
			ptError(t, p.consumer, 404, "not_found", "POST", "/v1/tasks", outside)
			pw10TaskIDs(t, h.admin, f, p, tenant.legacy.task.ID)

			if p.Project != f.Upgrade.Project {
				continue
			}
			request := p.newRequest(f, "pw10-during-cutover")
			cutover = pw10Complete(t, h.admin, f, p, from, request, p.submit(t, request))
			pw10CheckReads(t, h.admin, tenant, p, from, cutover)
			probe := pw10At(h.admin, revoked)
			expect(t, "probe credential could read the legacy task before revocation", probe.task(t, tenant.legacy.task.ID).ID, tenant.legacy.task.ID)
			ptError(t, probe.consumer, 404, "not_found", "GET", "/v1/tasks/"+cutover.task.ID, nil)
			h.admin.want(t, 204, "DELETE", p.projectPath()+"/keys/"+probe.keyID, nil)
			pw10CheckRevoked(t, probe, tenant.legacy)
			t.Logf("revoked on candidate: source_key=%s", probe.keyID)
		}
		expect(t, "cutover task completed", cutover.task.Status, "succeeded")
	}) {
		return
	}

	t.Run("legacy_rollback", func(t *testing.T) {
		h, process := startPW10Gateway(t, "legacy")
		defer process.stop(t)
		pw10Equal(t, "migration ledger after starting 07b09a9 again", pw10MigrationVersions(t, db), upgradedMigrations)
		for _, tenant := range tenants {
			p := pw10At(h.admin, tenant.ptTenant)
			p.discover(t, f)
			pw10Replay(t, p, tenant.legacy)
			pw10Equal(t, "pre-upgrade task after rollback", p.task(t, tenant.legacy.task.ID), tenant.legacy.task)
			pw10Equal(t, "pre-upgrade costs after rollback", pw10TaskCosts(t, h.admin, from, tenant.mapping.LegacyScope, tenant.legacy.task.ID, false), tenant.legacy.costs)
			if p.Project != f.Upgrade.Project {
				pw10TaskIDs(t, h.admin, f, p, tenant.legacy.task.ID)
				ptError(t, p.consumer, 404, "not_found", "GET", "/v1/tasks/"+cutover.task.ID, nil)
				continue
			}
			pw10Replay(t, p, cutover)
			pw10CheckRevoked(t, pw10At(h.admin, revoked), cutover)
			p.finish(t, cutover.work, "succeeded", cutover.task.ResultRef)
			pw10Equal(t, "cutover task after rollback and replay", p.task(t, cutover.task.ID), cutover.task)
			pw10Equal(t, "cutover costs after rollback and replay", pw10TaskCosts(t, h.admin, from, tenant.mapping.LegacyScope, cutover.task.ID, false), cutover.costs)
			expect(t, "cutover settlement in legacy audit", slices.ContainsFunc(h.audit(t, p.Project), func(e auditEvent) bool {
				return e.TaskID == cutover.task.ID && e.AttemptID == cutover.work.AttemptID &&
					e.Action == "model.settle" && e.RequestID == pw10Receipt && e.Outcome == "succeeded"
			}), true)

			request := p.newRequest(f, "pw10-after-rollback")
			resumed := p.submit(t, request)
			expect(t, "new legacy submission replay", p.submit(t, request), resumed)
			h.admin.want(t, 204, "DELETE", p.projectPath()+"/keys/"+p.keyID, nil)
			pw10CheckRevoked(t, p, cutover)
			pw10TaskIDs(t, h.admin, f, p, tenant.legacy.task.ID, cutover.task.ID, resumed)
			t.Logf("rolled back task=%s attempt=%s receipt=%s cost_delta=0 new_task=%s revoked_keys=%s,%s",
				cutover.task.ID, cutover.work.AttemptID, pw10Receipt, resumed, revoked.keyID, p.keyID)
		}
	})
}

func startPW10Gateway(t *testing.T, version string) (harness, *process) {
	t.Helper()
	cmd := exec.Command("/pw10/gateway-" + version)
	cmd.Env = []string{
		"GATEWAY_DATABASE_URL=" + pw10Database, "GATEWAY_ADDR=" + pw10Address, "GATEWAY_ADMIN_TOKEN=" + pw10Admin,
		"GATEWAY_ENCRYPTION_KEY=AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
	}
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	p := start(t, cmd)
	// Direct both the host proxy and the admin client to the selected binary.
	dialer := &net.Dialer{}
	transport := &http.Transport{DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return dialer.DialContext(ctx, network, pw10Address)
	}}
	t.Cleanup(transport.CloseIdleConnections)
	admin := api{client: &http.Client{Transport: transport, Timeout: 3 * time.Second}, base: "http://" + pw10Address, token: pw10Admin}
	eventually(t, version+" Gateway readiness", func() bool {
		select {
		case <-p.done:
			t.Fatalf("%s Gateway exited during startup: %v", version, p.err)
		default:
		}
		r, err := admin.request(context.Background(), "GET", "/healthz", nil)
		return err == nil && r.status == http.StatusOK
	})
	return harness{admin: admin, proxy: newGatewayProxy(t, transport)}, p
}

func pw10MigrationVersions(t *testing.T, db *sql.DB) []int64 {
	t.Helper()
	var versions []int64
	if err := db.QueryRow(`SELECT array_agg(version ORDER BY version) FROM gateway_schema_migrations`).Scan(pq.Array(&versions)); err != nil {
		t.Fatal(err)
	}
	if len(versions) == 0 {
		t.Fatal("empty migration ledger")
	}
	t.Logf("applied migrations=%v", versions)
	return versions
}

func pw10At(admin api, p ptTenant) ptTenant {
	p.consumer.base, p.consumer.client = admin.base, admin.client
	p.worker.base, p.worker.client = admin.base, admin.client
	return p
}

func pw10PriceModel(t *testing.T, admin api, p ptTenant, effective time.Time) map[string]string {
	t.Helper()
	binding := modelmeter.BindingDigest("https://synthetic.invalid/chat/completions", p.Model)
	admin.want(t, 200, "POST", p.projectPath()+"/models/"+p.Model+"/prices", object{
		"model_version": 1, "model_route": "node_direct", "version": 1, "effective_at": effective,
		"currency": "USD", "input_micros_per_token": "20", "output_micros_per_token": "20",
		"input_token_limit": 10, "output_token_limit": 5, "output_limit_field": "max_completion_tokens", "binding_sha256": binding,
	})
	return map[string]string{modelmeter.AccountingHeader: "1", modelmeter.BindingHeader: binding}
}

func pw10Complete(t *testing.T, admin api, f ptFixture, p ptTenant, from time.Time, request ptTaskRequest, id string) pw10Job {
	t.Helper()
	work := p.claim(t, f, id, "claim-"+request.Key, f.BaselineSkill)
	path := p.attemptPath(work) + "/model/"
	digest := sha256.Sum256([]byte(`{"messages":[{"role":"user","content":"Synthetic evidence"}],"max_completion_tokens":5}`))
	payload := object{"lease_version": work.LeaseVersion, "request_id": pw10Receipt, "request_sha256": fmt.Sprintf("%x", digest)}
	type permit struct {
		Dispatch bool   `json:"dispatch"`
		State    string `json:"ledger_state"`
	}
	reserved := readJSON[permit](t, p.worker.want(t, 200, "POST", path+"reserve", payload))
	expect(t, "reserved model receipt", reserved, permit{State: "reserved"})
	payload["route_attempt"] = 1
	started := readJSON[permit](t, p.worker.want(t, 200, "POST", path+"start", payload))
	expect(t, "one model dispatch permitted", started, permit{Dispatch: true, State: "started"})
	expect(t, "model dispatch replay", readJSON[permit](t, p.worker.want(t, 200, "POST", path+"start", payload)), permit{State: "started"})
	for range 2 {
		p.worker.want(t, 200, "POST", path+"settle", object{
			"lease_version": work.LeaseVersion, "request_id": pw10Receipt, "route_attempt": 1, "status": "succeeded",
			"usage": object{"input_tokens": 2, "output_tokens": 1},
		})
	}
	ref := "pt-results/" + work.AttemptID
	for range 2 {
		p.finish(t, work, "succeeded", ref)
	}
	op := ptOperation{Project: p.Project, User: f.User, Request: request, TaskID: id}
	expect(t, "host can read the result reference", (ptHost{consumer: p.consumer, entryEnabled: true}).result(t, op, request.Input.Revision), ref)
	task := p.task(t, id)
	if task.Attempt == nil || task.Attempt.ID != work.AttemptID || task.Attempt.LeaseVersion != work.LeaseVersion {
		t.Fatalf("task %s lost its original attempt or lease", id)
	}
	costs := pw10TaskCosts(t, admin, from, gateway.Scope{ProjectID: p.Project, WorkspaceID: f.Workspace}, id, false)
	if len(costs.Entries) != 2 || len(costs.Totals) != 2 {
		t.Fatalf("task %s should have one success fee and one model receipt: %+v", id, costs)
	}
	fee, receipt := costs.Entries[0], costs.Entries[1] // The successful finish is newer than the reservation.
	pw10Fields(t, fee, object{"source": "task_fee", "task_id": id, "state": "settled", "currency": priceCurrency, "task_fee_minor": "125"})
	pw10Fields(t, receipt, object{
		"source": "managed_model", "task_id": id, "attempt_id": work.AttemptID, "request_id": pw10Receipt,
		"state": "settled", "outcome": "succeeded", "price_version": float64(1), "model_route": "node_direct",
		"currency": "USD", "input_tokens": "2", "output_tokens": "1", "estimated_cost_micros": "60", "held_micros": nil,
	})
	pw10Fields(t, costs.Totals[0], object{"currency": priceCurrency, "successful_task_fees_minor": "125"})
	pw10Fields(t, costs.Totals[1], object{"currency": "USD", "estimated_cost_micros": "60", "unresolved_model_attempts": float64(0)})
	t.Logf("task=%s attempt=%s receipt=%s result=%s TWD_fee_minor=125 USD_model_micros=60 period=%v..%v",
		id, work.AttemptID, pw10Receipt, ref, receipt["period_start"], receipt["period_end"])
	return pw10Job{request, task, work, costs}
}

type pw10Costs struct {
	Scope   gateway.Scope `json:"workbench_scope"`
	Entries []object      `json:"entries"`
	Totals  []object      `json:"totals"`
}

func pw10TaskCosts(t *testing.T, admin api, from time.Time, scope gateway.Scope, taskID string, canonical bool) pw10Costs {
	t.Helper()
	q := url.Values{"task_id": {taskID}, "from": {from.Format(time.RFC3339)}}
	if canonical {
		q.Set("workbench_project_id", scope.ProjectID)
		q.Set("workbench_workspace_id", scope.WorkspaceID)
	} else {
		q.Set("project_id", scope.ProjectID)
		q.Set("workspace_id", scope.WorkspaceID)
	}
	page := readJSON[pw10Costs](t, admin.want(t, 200, "GET", "/v1/admin/costs?"+q.Encode(), nil))
	// Compare every baseline ledger field across binaries. The candidate adds
	// display dimensions and links a successful task fee to its final attempt.
	for _, entry := range page.Entries {
		for _, field := range []string{
			"workbench_scope", "target", "effective_agent_id", "provider_id", "provider_model_id",
			"execution_kind", "input_micros_per_token", "output_micros_per_token", "key_id", "key_lineage_id",
		} {
			delete(entry, field)
		}
		if entry["source"] == "task_fee" {
			delete(entry, "attempt_id")
		}
	}
	return page
}

func pw10CheckReads(t *testing.T, admin api, tenant pw10Tenant, p ptTenant, from time.Time, job pw10Job) {
	t.Helper()
	id := job.task.ID
	pw10Equal(t, "v1 task", p.task(t, id), job.task)
	path := "/v1/workbench/tasks/" + id
	view := readJSON[struct{ Task gateway.Task }](t, p.consumer.want(t, 200, "GET", path, nil))
	want := job.task
	want.ProjectID, want.WorkspaceID = tenant.mapping.Scope.ProjectID, tenant.mapping.Scope.WorkspaceID
	pw10Equal(t, "workbench task", view.Task, want)
	otherUser := p.consumer
	otherUser.user = "pw10-other-user"
	ptError(t, otherUser, 404, "not_found", "GET", "/v1/tasks/"+id, nil)
	ptError(t, otherUser, 404, "not_found", "GET", path, nil)
	pw10Equal(t, "v1 costs", pw10TaskCosts(t, admin, from, tenant.mapping.LegacyScope, id, false), job.costs)
	wantCosts := job.costs
	wantCosts.Scope = tenant.mapping.Scope
	pw10Equal(t, "workbench costs", pw10TaskCosts(t, admin, from, tenant.mapping.Scope, id, true), wantCosts)
}

func pw10Replay(t *testing.T, p ptTenant, job pw10Job) {
	t.Helper()
	expect(t, "v1 submission replay", p.submit(t, job.request), job.task.ID)
	changed := job.request
	changed.Input.Revision++
	ptError(t, p.consumer, 409, "idempotency_conflict", "POST", "/v1/tasks", changed)
}

func pw10CheckRevoked(t *testing.T, p ptTenant, job pw10Job) {
	t.Helper()
	ptError(t, p.consumer, 401, "unauthenticated", "GET", "/v1/agents?workspace_id="+job.request.Workspace, nil)
	ptError(t, p.consumer, 401, "unauthenticated", "GET", "/v1/tasks/"+job.task.ID, nil)
	ptError(t, p.consumer, 401, "unauthenticated", "POST", "/v1/tasks", job.request)
}

func pw10TaskIDs(t *testing.T, admin api, f ptFixture, p ptTenant, want ...string) {
	t.Helper()
	page := readJSON[struct{ Tasks []gateway.Task }](t, admin.want(t, 200, "GET",
		"/v1/admin/tasks?project_id="+p.Project+"&workspace_id="+f.Workspace, nil))
	var ids []string
	for _, task := range page.Tasks {
		ids = append(ids, task.ID)
	}
	slices.Sort(ids)
	slices.Sort(want)
	pw10Equal(t, p.Project+" task IDs", ids, want)
}

func pw10BackfillTwice(t *testing.T, tenants []pw10Tenant, f ptFixture, probeKeyID string, asOf time.Time) {
	t.Helper()
	var mappings []gateway.WorkbenchScopeMapping
	for _, tenant := range tenants {
		mappings = append(mappings, tenant.mapping)
	}
	manifest, err := json.Marshal(object{"mappings": mappings})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "ownership.json")
	if err := os.WriteFile(path, manifest, 0600); err != nil {
		t.Fatal(err)
	}
	var reports [2][]byte
	for i := range reports {
		cmd := exec.Command("/pw10/workbench-backfill", "-manifest", path, "-as-of", asOf.Format(time.RFC3339Nano))
		cmd.Env = []string{"GATEWAY_DATABASE_URL=" + pw10Database}
		cmd.Stderr = os.Stderr
		reports[i], err = cmd.Output()
		if err != nil {
			t.Fatalf("backfill %d: %v", i+1, err)
		}
		t.Logf("backfill #%d report_sha256=%x", i+1, sha256.Sum256(reports[i]))
	}
	if !bytes.Equal(reports[0], reports[1]) {
		t.Fatal("replayed backfill changed the reconciliation report")
	}
	report := readJSON[core.WorkbenchBackfillReport](t, response{body: reports[0]})
	var grants []core.WorkbenchKeyGrant
	var exceptions []core.WorkbenchBackfillException
	for _, tenant := range tenants {
		m := tenant.mapping
		grants = append(grants, core.WorkbenchKeyGrant{SourceKeyID: tenant.keyID, Scope: m.Scope})
		keyCount := int64(1)
		if tenant.Project == f.Upgrade.Project {
			grants = append(grants, core.WorkbenchKeyGrant{SourceKeyID: probeKeyID, Scope: m.Scope})
			keyCount++
		}
		exceptions = append(exceptions, core.WorkbenchBackfillException{
			Reason: "unclaimed_scope", LegacyScope: gateway.Scope{ProjectID: tenant.Project, WorkspaceID: f.Ungranted},
		})
		i := slices.IndexFunc(report.Scopes, func(s core.WorkbenchScopeReconciliation) bool { return s.LegacyScope == m.LegacyScope })
		if i < 0 || report.Scopes[i].Mapping == nil {
			t.Fatalf("missing mapping for %v", m.LegacyScope)
		}
		scope := report.Scopes[i]
		expect(t, "confirmed mapping", *scope.Mapping, m)
		pw10Equal(t, "source and projected inventory", scope.Before, scope.Projected)
		expect(t, "mapped scope retained counts", len(scope.Retained.Counts), 0)
		for name, count := range map[string]int64{"workspace_pairs": 1, "assignments": 1, "tasks": 1, "attempts": 1, "task_fees": 1, "model_receipts": 1, "key_grants": keyCount} {
			expect(t, tenant.Project+" "+name, scope.Projected.Counts[name], count)
		}
		pw10Equal(t, "discoverable Agent", scope.Projected.DiscoverableAgents, []string{tenant.Agent})
		expect(t, "projected balances by currency", len(scope.Projected.Balances), 2)
		fee, model := scope.Projected.Balances[0], scope.Projected.Balances[1]
		twd, usd, taskFee, estimate := priceCurrency, "USD", "125", "60"
		pw10Equal(t, "projected success fee currency", fee.Currency, &twd)
		pw10Equal(t, "projected model receipt currency", model.Currency, &usd)
		pw10Equal(t, "projected success fee", fee.TaskFeeMinor, &taskFee)
		pw10Equal(t, "projected model estimate", model.EstimatedCostMicros, &estimate)
		expect(t, "projected unsettled model receipts", model.PendingModelReceipts, int64(0))
	}
	compareKeys := func(a, b core.WorkbenchKeyGrant) int { return cmp.Compare(a.SourceKeyID, b.SourceKeyID) }
	slices.SortFunc(grants, compareKeys)
	slices.SortFunc(report.KeyGrants, compareKeys)
	slices.SortFunc(exceptions, func(a, b core.WorkbenchBackfillException) int {
		return cmp.Compare(a.LegacyScope.ProjectID, b.LegacyScope.ProjectID)
	})
	pw10Equal(t, "key grants", report.KeyGrants, grants)
	pw10Equal(t, "unmapped Workspace exceptions", report.Exceptions, exceptions)
}

func pw10Fields(t *testing.T, got, want object) {
	t.Helper()
	for name, expected := range want {
		if actual, ok := got[name]; !ok || !reflect.DeepEqual(actual, expected) {
			t.Fatalf("cost field %s: got %v, want %v (%v)", name, actual, expected, got)
		}
	}
}

func pw10Equal(t *testing.T, label string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s: got %+v, want %+v", label, got, want)
	}
}
