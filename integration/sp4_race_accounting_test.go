package integration

import (
	"strconv"
	"testing"
)

// Count the entire isolated database, including any accidental parent fallback.
type sp4Counts struct {
	Tasks, Messages, Contexts, Dispatches, Attempts, Issued, Members int
	Reserved, Live, Finished, Charges, Minor, Ledger, Remote         int
}

func sp4Effects(t *testing.T, f *spExecutionFixture) sp4Counts {
	t.Helper()
	var c sp4Counts
	err := f.db.QueryRowContext(t.Context(), `SELECT
 (SELECT count(*) FROM gateway_tasks),
 (SELECT count(*) FROM gateway_messages),
 (SELECT count(*) FROM gateway_contexts),
 (SELECT count(*) FROM gateway_dispatches),
 (SELECT count(*) FROM gateway_attempts),
 (SELECT count(*) FROM gateway_dispatch_attempts),
 (SELECT count(*) FROM gateway_task_binding_members),
 (SELECT sum(model_reserved) FROM gateway_projects),
 (SELECT count(*) FROM gateway_attempts WHERE reclaimed_at IS NULL),
 (SELECT count(*) FROM gateway_attempts WHERE reclaimed_at IS NOT NULL AND finish_response IS NOT NULL),
 (SELECT count(*) FROM gateway_task_charges),
 (SELECT coalesce(sum(amount_minor),0) FROM gateway_task_charges),
 (SELECT count(*) FROM gateway_model_ledger),
 (SELECT count(*) FROM gateway_remote_costs)`).Scan(&c.Tasks, &c.Messages, &c.Contexts, &c.Dispatches,
		&c.Attempts, &c.Issued, &c.Members, &c.Reserved, &c.Live,
		&c.Finished, &c.Charges, &c.Minor, &c.Ledger, &c.Remote)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func sp4Totals(t *testing.T, f *spExecutionFixture, tasks, attempts, live, charges, minor int) {
	t.Helper()
	got := sp4Effects(t, f)
	t.Logf("database %+v", got)
	expect(t, "execution totals", got, sp4Counts{
		Tasks: tasks, Messages: tasks, Contexts: tasks, Dispatches: tasks,
		Attempts: attempts, Issued: attempts, Members: attempts,
		Reserved: live, Live: live, Finished: attempts - live, Charges: charges, Minor: minor,
	})
}

func (j sp4Job) check(t *testing.T, f *spExecutionFixture, p project, status string) {
	t.Helper()
	var state, outcome, attempt string
	var reserved, fee, price int
	var scope, issued bool
	err := f.db.QueryRowContext(t.Context(), `SELECT t.status,coalesce(da.outcome,''),coalesce(a.id,''),
 pr.model_reserved,coalesce(c.amount_minor,0),(t.agent_snapshot#>>'{pricing,amount_minor}')::int,
 t.source_workspace_id=$5 AND t.parent_project_id=$6 AND t.source_lineage_id=$7 AND t.key_id IS NULL
 AND pin.binding_id=$8 AND pin.binding_revision=$9 AND d.provider_id=$10
 AND t.agent_snapshot#>>'{pricing,currency}'=$11
 AND (c.task_id IS NULL OR (c.currency=$11 AND c.key_id=t.source_key_id AND c.key_lineage_id=t.source_lineage_id)),
 a.id IS NOT NULL AND a.node_id=$12 AND a.model_reserved=1 AND a.claimed_at IS NOT NULL
 AND da.agent_snapshot=t.agent_snapshot AND da.provider_id=d.provider_id AND member.agent_id=t.agent_id
 AND (a.reclaimed_at IS NOT NULL)=(a.finish_response IS NOT NULL)
 AND (a.reclaimed_at IS NULL)=(t.status IN ('running','cancelling'))
 FROM gateway_tasks t
 JOIN gateway_projects pr ON (pr.workspace_id,pr.id)=(t.workspace_id,t.project_id)
 JOIN gateway_subproject_epochs e ON (e.workspace_id,e.project_id,e.epoch)=(t.workspace_id,t.project_id,t.subproject_epoch)
 JOIN gateway_keys k ON (k.workspace_id,k.id,k.lineage_id)=(t.source_workspace_id,t.source_key_id,t.source_lineage_id)
 JOIN gateway_consumers src ON (src.workspace_id,src.project_id,src.id,src.lineage_id)=(t.source_workspace_id,t.parent_project_id,t.source_consumer_id,t.source_lineage_id)
 JOIN gateway_subproject_mappings m ON (m.workspace_id,m.project_id,m.epoch,m.consumer_id)=(t.workspace_id,t.project_id,t.subproject_epoch,t.consumer_id)
 AND m.source_workspace_id=t.source_workspace_id AND m.access_client_id=src.access_client_id AND src.access_client_id=$13
 JOIN gateway_task_binding_pins pin ON pin.task_id=t.id AND pin.access_client_id=m.local_access_client_id
 JOIN gateway_dispatches d ON (d.task_id,d.workspace_id,d.project_id)=(t.id,t.workspace_id,t.project_id)
 LEFT JOIN gateway_attempts a ON a.task_id=t.id AND a.id=t.attempt_id
 LEFT JOIN gateway_dispatch_attempts da ON da.task_id=t.id AND da.attempt_id=a.id
 LEFT JOIN gateway_task_binding_members member ON member.task_id=t.id AND member.attempt_id=a.id
 LEFT JOIN gateway_task_charges c ON c.task_id=t.id
 WHERE t.id=$1 AND t.workspace_id=$2 AND t.project_id=$3 AND t.subproject_epoch=$4`,
		j.id, j.w, p.id, j.epoch, workspace, f.parent.id, f.lineage,
		j.pin.BindingID, j.pin.BindingRevision, gatewayProviderID, priceCurrency, sp4Worker(p, j.epoch), spSource).
		Scan(&state, &outcome, &attempt, &reserved, &fee, &price, &scope, &issued)
	if err != nil {
		t.Fatalf("task=%s epoch=%d %s: %v", j.id, j.epoch, status, err)
	}
	t.Logf("workspace=%s epoch=%d task=%s binding=%s/%d status=%s attempt=%s outcome=%s reserved=%d price=%d charged=%d %s", j.w, j.epoch, j.id, j.pin.BindingID, j.pin.BindingRevision, state, attempt, outcome, reserved, price, fee, priceCurrency)
	expect(t, "source and local scope", scope, true)
	expect(t, "task state", state, status)
	expect(t, "price snapshot", price, j.price)
	expect(t, "charged", fee, j.fee(status))
	expect(t, "issued to original worker", issued, status != "queued")
	wantReserved, wantOutcome := 0, status
	switch status {
	case "queued":
		wantOutcome = ""
	case "running", "cancelling":
		wantReserved, wantOutcome = 1, "running"
	}
	expect(t, "dispatch outcome", outcome, wantOutcome)
	expect(t, "project reservation", reserved, wantReserved)
}

func sp4RaceHistory(t *testing.T, f *spExecutionFixture, p project) {
	t.Helper()
	rows, err := f.db.QueryContext(t.Context(), `SELECT e.epoch,e.workspace_id,e.ended_at IS NULL,
 count(t.id),count(c.task_id),coalesce(sum(c.amount_minor),0)
 FROM gateway_subproject_epochs e
 JOIN gateway_subproject_mappings m USING (project_id,epoch,workspace_id)
 LEFT JOIN gateway_tasks t ON t.consumer_id=m.consumer_id AND t.project_id=e.project_id AND t.subproject_epoch=e.epoch AND t.workspace_id=e.workspace_id
 LEFT JOIN gateway_task_charges c ON c.task_id=t.id
 WHERE e.project_id=$1 AND m.source_workspace_id=$2 AND m.access_client_id=$3
 GROUP BY e.epoch,e.workspace_id,e.ended_at ORDER BY e.epoch`, p.id, workspace, spSource)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	type detail struct {
		Epoch                 int
		Workspace             string
		Current               bool
		Tasks, Charges, Minor int
	}
	for _, want := range []detail{{1, workspace, false, 1, 1, 1000}, {2, otherWorkspace, false, 3, 1, 500}, {3, workspace, true, 0, 0, 0}} {
		var got detail
		if !rows.Next() {
			t.Fatalf("missing epoch %d: %v", want.Epoch, rows.Err())
		}
		if err := rows.Scan(&got.Epoch, &got.Workspace, &got.Current, &got.Tasks, &got.Charges, &got.Minor); err != nil {
			t.Fatal(err)
		}
		t.Logf("after return %+v", got)
		expect(t, "ownership and costs", got, want)
	}
	if rows.Next() || rows.Err() != nil {
		t.Fatalf("unexpected epoch or error: %v", rows.Err())
	}
}

func (j sp4Job) cost(t *testing.T, f *spExecutionFixture, p project) {
	t.Helper()
	path := "/v1/admin/costs?source=task_fee&task_id=" + j.id
	entries := readJSON[struct{ Entries []object }](t, f.h.admin.want(t, 200, "GET", path, nil)).Entries
	expect(t, "cost entries", len(entries), 1)
	spCheckFields(t, entries[0], object{
		"workspace_id": j.w, "project_id": p.id, "task_id": j.id,
		"task_fee_minor": strconv.Itoa(j.price), "currency": priceCurrency,
	})
	t.Logf("cost detail after return workspace=%s epoch=%d task=%s fee=%d %s", j.w, j.epoch, j.id, j.price, priceCurrency)
}
