package gateway

import (
	"database/sql"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/lib/pq"
	"github.com/whippet/corgi/internal/testdb"
)

// Some scheduling tests start with a model and snapshot only. Supply missing
// catalog rows without replacing an existing grant or project configuration.
func prepareSeedAgent(t *testing.T, g *Gateway, a principal, s CompanyAgentSnapshot) CompanyAgentSnapshot {
	t.Helper()
	if s.AgentRevision == 0 {
		releaseExec(t, g.db, `INSERT INTO gateway_company_agents(id,name,enabled,capability,provider_id,model_id,model_route,model_requests,tools,harness,skills,pricing_kind,price_amount_minor,price_currency)
 VALUES ($1,$1,true,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) ON CONFLICT DO NOTHING`, s.AgentID, s.Capability, s.ProviderID, s.ModelID, s.ModelRoute, s.ModelRequests, pq.Array(s.Tools), s.Harness, pq.Array(append([]string{}, s.Skills...)), s.Pricing.Kind, s.Pricing.AmountMinor, s.Pricing.Currency)
	}
	var assigned bool
	if err := g.db.QueryRow(`SELECT EXISTS(SELECT FROM gateway_project_agents WHERE workspace_id=$1 AND project_id=$2 AND agent_id=$3)`, a.WorkspaceID, a.ProjectID, s.AgentID).Scan(&assigned); err != nil {
		t.Fatal(err)
	}
	if !assigned {
		seedConsumerAgent(t, g.db, Scope{WorkspaceID: a.WorkspaceID, ProjectID: a.ProjectID}, s.AgentID)
	}
	// A new catalog revision needs its own project assignment before approval.
	releaseExec(t, g.db, `UPDATE gateway_project_agents a SET company_revision=r.latest
 FROM (SELECT max(revision) AS latest FROM gateway_release_revisions WHERE catalog_agent_id=$3) r
 WHERE a.workspace_id=$1 AND a.project_id=$2 AND a.agent_id=$3 AND a.company_revision<r.latest`, a.WorkspaceID, a.ProjectID, s.AgentID)
	if err := g.evaluationTx(t.Context(), func(op *operation) error {
		assignment, err := op.workspaceAgent(a.ProjectID, a.WorkspaceID, s.AgentID)
		if err != nil {
			return err
		}
		s.AgentRevision, s.AssignmentRevision = assignment.Agent.Revision, assignment.Revision
		p, err := op.project(a.WorkspaceID, a.ProjectID)
		if err != nil {
			return err
		}
		s, err = fixtureResourceSnapshot(op, p, s)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	target := WorkbenchTarget{"agent", s.AgentID}
	approveTaskRoute(t, g, a, workbenchTargetRoute{WorkbenchTaskTarget: target, Strategy: "ordered", Agents: []string{s.AgentID}}, s.AssignmentRevision, map[string]CompanyAgentSnapshot{s.AgentID: s})
	return s
}

func prepareDispatchBinding(t *testing.T, g *Gateway, token string, request WorkbenchTaskSubmission) {
	t.Helper()
	var a principal
	var route workbenchTargetRoute
	var revision int64
	members := map[string]CompanyAgentSnapshot{}
	err := g.evaluationTx(t.Context(), func(op *operation) error {
		var err error
		a, err = fixtureConsumer(op, token)
		if err != nil {
			return err
		}
		op.actor = a
		scope := Scope{WorkspaceID: a.WorkspaceID, ProjectID: a.ProjectID}
		if _, _, err = op.taskSubmission(scope, request.IdempotencyKey); err == nil {
			return nil
		} else if err != sql.ErrNoRows {
			return err
		}
		revision, route, err = op.currentWorkbenchRoute(scope, request.Target)
		if err != nil {
			return err
		}
		var approved bool
		err = op.row(`SELECT EXISTS(SELECT FROM gateway_binding_revisions WHERE `+regScope+`
 AND publication_id=$4 AND publication_revision=$5 AND is_default
 AND policy_snapshot->'policyRevision'=(SELECT to_jsonb(policy_version) FROM gateway_projects WHERE workspace_id=$1 AND id=$2))`, op.regArgs(publicationBinding{Target: request.Target}.id(), revision)...).Scan(&approved)
		if err != nil || approved {
			return err
		}
		for _, id := range route.Agents {
			cfg, err := g.workbenchDispatch.resolve(op, scope, request.Target, id, 0, time.Time{})
			if err != nil {
				return err
			}
			members[id] = cfg.Snapshot
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(members) > 0 {
		approveTaskRoute(t, g, a, route, revision, members)
	}
}

// The dispatch doubles supply routes instead of a workbench release. Materialize
// their publication slots in routing order, then approve the exact snapshots.
func approveTaskRoute(t *testing.T, g *Gateway, a principal, route workbenchTargetRoute, revision int64, members map[string]CompanyAgentSnapshot) {
	t.Helper()
	first := members[route.Agents[0]]
	pub := publicationBinding{Target: route.WorkbenchTaskTarget}.id()
	name := "fixture-" + crHash(pub)[7:23]
	alias := name
	var approved bool
	err := g.evaluationTx(t.Context(), func(op *operation) error {
		op.actor = a
		args := []any{a.WorkspaceID, a.ProjectID, pub}
		var current int64
		err := op.row(`SELECT alias,current_revision FROM gateway_publications WHERE workspace_id=$1 AND project_id=$2 AND id=$3`, args...).Scan(&alias, &current)
		if err != nil && err != sql.ErrNoRows {
			return err
		}
		if current != revision {
			if alias != name || current > revision {
				return errVersion
			}
			if err := publishFixtureRoute(op, args, alias, route, revision, members); err != nil {
				return err
			}
		}
		// Moving the default for new work leaves prior runs on their original pin.
		_, err = op.exec(`UPDATE gateway_binding_revisions SET is_default=false WHERE `+regScope+` AND publication_id=$4 AND is_default
 AND (publication_revision<>$5 OR policy_snapshot->'policyRevision'<>to_jsonb($6::bigint))`, op.regArgs(pub, revision, first.PolicyVersion)...)
		if err != nil {
			return err
		}
		return op.row(`SELECT EXISTS(SELECT FROM gateway_binding_revisions WHERE `+regScope+` AND publication_id=$4 AND is_default)`, op.regArgs(pub)...).Scan(&approved)
	})
	if err != nil {
		t.Fatal(err)
	}
	if approved {
		return
	}
	testdb.ApproveBinding(t, g.db, testdb.BindingTarget{
		WorkspaceID: a.WorkspaceID, ProjectID: a.ProjectID, LineageID: a.keyLineageID,
		Alias: alias, Name: fmt.Sprintf("%s-v%d-p%d", name, revision, first.PolicyVersion), RequiredTools: first.Tools,
		ManagedSnapshot: func(_ *sql.Tx, publication string, rev int64, id string) (any, error) {
			s, ok := members[id]
			if !ok || publication != pub || rev != revision || !subset(first.Tools, s.Tools) {
				return nil, errPolicy
			}
			if s.Resources != nil {
				for _, entry := range s.Resources.Entries {
					if !subset(entry.RequiredTools, first.Tools) {
						return nil, errPolicy
					}
				}
			}
			return s, nil
		},
	})
}

func publishFixtureRoute(op *operation, args []any, alias string, route workbenchTargetRoute, revision int64, members map[string]CompanyAgentSnapshot) error {
	first := members[route.Agents[0]]
	exec := func(q string, more ...any) error {
		_, err := op.exec(q, append(args, more...)...)
		return err
	}
	if err := exec(`INSERT INTO gateway_contracts VALUES($1,$2,$3) ON CONFLICT DO NOTHING`); err != nil {
		return err
	}
	if err := exec(`INSERT INTO gateway_contract_versions VALUES
 ($1,$2,$3,1,'{"type":"object"}','{"type":"object"}',jsonb_build_object('capability',$4::text),
 '{"cancel":true,"input_required":true,"streaming":false,"multi_turn":true}','none','required',60,'{"mode":"metadata_only"}') ON CONFLICT DO NOTHING`, first.Capability); err != nil {
		return err
	}
	if err := exec(`INSERT INTO gateway_publications VALUES($1,$2,$3,$4,$4,false,NULL) ON CONFLICT DO NOTHING`, alias); err != nil {
		return err
	}
	var agent, group any
	if route.Type == "agent" {
		agent = route.ID
		route.Strategy = "ordered"
	} else {
		group = route.ID
	}
	if err := exec(`INSERT INTO gateway_publication_revisions(workspace_id,project_id,publication_id,revision,contract_id,contract_version,agent_id,group_id,strategy,member_count)
 VALUES($1,$2,$3,$4,$3,1,$5,$6,$7,$8)`, revision, agent, group, route.Strategy, len(route.Agents)); err != nil {
		return err
	}
	for i, id := range route.Agents {
		s := members[id]
		if err := exec(`INSERT INTO gateway_publication_members VALUES($1,$2,$3,$4,$5,$6,'managed',$7,$8,NULL)`, revision, id, i+1, s.AssignmentRevision, s.AgentRevision); err != nil {
			return err
		}
	}
	return exec(`UPDATE gateway_publications SET enabled=true,current_revision=$4 WHERE workspace_id=$1 AND project_id=$2 AND id=$3`, revision)
}

func assertTaskBindingVersions(t *testing.T, db *sql.DB, taskID string, publication, policy int64) {
	t.Helper()
	var gotPublication, gotPolicy int64
	err := db.QueryRow(`SELECT b.publication_revision, b.policy_snapshot->>'policyRevision'
 FROM gateway_run_binding_pins p
 JOIN gateway_binding_revisions b USING (workspace_id, project_id, access_client_id, binding_id)
 WHERE p.task_id=$1 AND b.revision=p.binding_revision`, taskID).Scan(&gotPublication, &gotPolicy)
	if err != nil {
		t.Fatal(err)
	}
	if gotPublication != publication || gotPolicy != policy {
		t.Fatalf("task %s pinned publication/policy %d/%d, want %d/%d", taskID, gotPublication, gotPolicy, publication, policy)
	}
}

// Internal queue tasks use the same immutable run pin as a linear target.
// Keep the task and its authorization in one transaction, including retries.
func bindFixtureTask(op *operation, id string, target WorkbenchTarget, revision int64) error {
	a := op.actor
	var existing bool
	if err := op.row(`SELECT EXISTS(SELECT FROM gateway_run_binding_pins WHERE task_id=$1)`, id).Scan(&existing); err != nil {
		return err
	}
	task, err := op.task(id)
	if err != nil {
		return err
	}
	if existing {
		return op.checkExecutionBinding(id, task.AgentID, false)
	}
	pin, err := op.runBinding("linear", "", "invoke", runTarget{node: "work", target: target, publication: revision})
	if err != nil {
		return err
	}
	scope := Scope{WorkspaceID: a.WorkspaceID, ProjectID: a.ProjectID}
	if task.AgentSnapshot == nil || !slices.Contains(pin.members, task.AgentID) {
		return errPolicy
	}
	if err := op.applyRunBinding(scope, pin, task.AgentSnapshot); err != nil {
		return err
	}
	graph := linearGraph{Limit: &task.AgentSnapshot.ModelRequests, Nodes: []linearNode{
		{ID: "start", Kind: "start", Output: "json"},
		{ID: "work", Kind: "target", Target: &target, Publication: pin.publication, Input: "json", Output: "result_ref", Timeout: 60},
		{ID: "end", Kind: "end", Input: "result_ref"},
	}, Edges: []linearEdge{{"start", "work"}, {"work", "end"}}}
	def := linearDefinition{Scope: scope, ID: pin.ID, Revision: 1, Published: 1, Graph: graph}
	if _, err = op.exec(`INSERT INTO gateway_linear_definitions VALUES($1,$2,$3,1,$4,'{}') ON CONFLICT DO NOTHING`, a.WorkspaceID, a.ProjectID, def.ID, reviewJSON(def)); err != nil {
		return err
	}
	run := linearRun{ID: "run-" + id, Definition: def.ID, Version: 1, Status: "running", Node: "work", Task: id}
	if _, err = op.exec(`INSERT INTO gateway_linear_runs(id,workspace_id,project_id,definition_id,version,user_id,consumer_id,start_key,start_hash,input,state)
 SELECT $2,workspace_id,project_id,$3,1,user_id,$4,id,request_hash,input,$5 FROM gateway_tasks WHERE id=$1`, id, run.ID, def.ID, a.consumerID, reviewJSON(run)); err != nil {
		return err
	}
	if err = op.saveRunBinding("linear", run.ID, "work", id, pin); err != nil {
		return err
	}
	return op.checkExecutionBinding(id, task.AgentID, false)
}
