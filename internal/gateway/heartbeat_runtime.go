package gateway

import (
	"cmp"
	"database/sql"
	"slices"
	"time"

	"github.com/lib/pq"
)

// An observation represents a complete path. Never combine a busy live
// member's heartbeat with spare capacity on a different, unproven path.
type runtimeEvidence struct {
	online      string
	last, until time.Time
	ready       bool
}

// Alternatives are online if any path is live, offline only if all are
// confirmed down. Keep the deadline of the path supporting readiness.
func (e *runtimeEvidence) add(path runtimeEvidence) {
	last := e.last
	if path.last.After(last) {
		last = path.last
	}
	switch {
	case e.online == "":
		*e = path
	case path.online == "online":
		if e.online != "online" || path.ready && !e.ready || path.ready == e.ready && path.until.After(e.until) {
			*e = path
		}
	case e.online == "online":
	case e.online != "offline" || path.online != "offline":
		*e = runtimeEvidence{online: "unknown"}
	case path.until.Before(e.until):
		e.until = path.until
	}
	e.last = last
}

func runtimeDenied(x crObject, code string) {
	problem := regProblem(code)
	if code == "runtime_unavailable" {
		problem["retryable"], problem["actionRequired"] = true, "none"
	}
	x["reason"], x["error"] = code, problem
}

func (op *operation) projectRuntimeStatus(x crObject) error {
	x["allowQueue"] = false
	if x["bindingId"] == nil || x["reason"] != "runtime_unavailable" && x["reason"] != "binding_disabled" {
		return nil
	}
	a := op.actor
	pub := invocationPublication{scope: Scope{WorkspaceID: a.WorkspaceID, ProjectID: a.ProjectID},
		pin: reviewPin{regString(x, "bindingId"), reviewNumber(x, "bindingRevision")}}
	var policy, status, capability string
	// Handshake precedes principal creation. Resolve the reviewed version
	// inside the Client grant, intersecting its members with the live list.
	err := op.row(`SELECT b.dispatch_policy,b.status,p.alias,b.publication_revision,
 CASE WHEN r.agent_id IS NULL THEN 'group' ELSE 'agent' END,coalesce(r.agent_id,r.group_id),
 c.semantics->>'capability',
 ARRAY(SELECT m.agent_id FROM gateway_binding_members m JOIN gateway_publication_members live
 ON (live.workspace_id,live.project_id,live.publication_id,live.revision,live.agent_id)=
 (m.workspace_id,m.project_id,m.publication_id,p.current_revision,m.agent_id)
 WHERE (m.workspace_id,m.project_id,m.access_client_id,m.binding_id,m.binding_revision)=
 (b.workspace_id,b.project_id,b.access_client_id,b.binding_id,b.revision) ORDER BY m.position)
 FROM gateway_binding_revisions b
 JOIN gateway_agent_requirements d ON (d.workspace_id,d.project_id,d.access_client_id,d.id)=
 (b.workspace_id,b.project_id,b.access_client_id,b.requirement_id)
 JOIN gateway_publications p ON (p.workspace_id,p.project_id,p.id)=(b.workspace_id,b.project_id,b.publication_id)
 JOIN gateway_publication_revisions r ON (r.workspace_id,r.project_id,r.publication_id,r.revision)=
 (b.workspace_id,b.project_id,b.publication_id,b.publication_revision)
 JOIN gateway_contract_versions c ON (c.workspace_id,c.project_id,c.contract_id,c.version)=
 (r.workspace_id,r.project_id,r.contract_id,r.contract_version)
 WHERE b.workspace_id=$1 AND b.project_id=$2 AND b.access_client_id=$3 AND b.binding_id=$4 AND b.revision=$5
 AND d.name=$6 AND p.enabled AND b.status IN ('enabled','disabled') FOR SHARE OF b`,
		op.regArgs(pub.pin.ID, pub.pin.Revision, x["name"])...).Scan(&policy, &status, &pub.Alias, &pub.Revision,
		&pub.Target.Type, &pub.Target.ID, &capability, pq.Array(&pub.members))
	if err == sql.ErrNoRows {
		if x["enabled"] == true {
			runtimeDenied(x, "dependency_unavailable")
		}
		return nil
	}
	if err != nil {
		return err
	}
	if !a.allows("invoke", pub.Alias) {
		runtimeDenied(x, "permission_denied")
		return nil
	}
	p, err := op.project(a.WorkspaceID, a.ProjectID)
	if err != nil {
		return err
	}
	if p.Status != projectActive {
		runtimeDenied(x, "project_suspended")
		return nil
	}
	enabled, err := op.dispatchTargetEnabled(pub.scope, pub.Target)
	if err != nil {
		return err
	}
	if !enabled || !slices.Contains(p.Policy.Capabilities, capability) {
		runtimeDenied(x, "dependency_unavailable")
		return nil
	}
	if err := op.checkInvocationResources(pub.pin, false); err != nil {
		if err != errBindingRevision {
			return err
		}
		runtimeDenied(x, "dependency_unavailable")
		return nil
	}
	return op.bindingRuntimeStatus(x, p, pub, policy, status)
}

// bindingRuntimeStatus expects the caller to have checked the project,
// pinned publication, action and resource grants. It never reserves slots.
func (op *operation) bindingRuntimeStatus(x crObject, p Project, pub invocationPublication, policy, status string) error {
	x["available"], x["ready"], x["allowQueue"] = false, false, false
	a := op.actor
	view := schedulingProject{project: p}
	key := schedulingKeyLimit{lineageID: a.keyLineageID}
	var queued int
	// There is no separate queue setting. Bound waiting work to one
	// Project concurrency window, independently of occupied running slots.
	err := op.row(`SELECT coalesce((SELECT max_concurrency FROM gateway_key_lineages WHERE workspace_id=$4 AND lineage_id=$3),0),
 (SELECT count(*) FROM gateway_tasks WHERE workspace_id=$1 AND project_id=$2 AND status='queued' AND cancel_requested_at IS NULL)`,
		a.WorkspaceID, a.ProjectID, a.keyLineageID, cmp.Or(a.sourceWorkspaceID, a.WorkspaceID)).Scan(&key.limit, &queued)
	if err != nil {
		return err
	}
	var evidence runtimeEvidence
	for _, id := range pub.members {
		// A selected member bypasses dispatch ordering and its mutable cursor.
		member, err := op.invocationMember(p, pub, id, pub.Revision, time.Time{}, false)
		if workbenchCandidateDenied(err) || err == errBudget {
			continue
		}
		if err != nil {
			return err
		}
		var path runtimeEvidence
		if member.remote {
			path, err = op.remoteRuntimeEvidence(p, id)
		} else {
			path, err = op.managedRuntime(&view, key, member.Snapshot)
		}
		if err != nil {
			return err
		}
		evidence.add(path)
	}
	if evidence.online == "" {
		runtimeDenied(x, "dependency_unavailable")
		return nil
	}
	x["online"] = evidence.online
	if !evidence.last.IsZero() {
		x["lastOnlineAt"] = evidence.last.UTC()
	}
	if !evidence.until.IsZero() {
		x["onlineValidUntil"] = evidence.until.UTC()
	}
	if status != "enabled" || x["enabled"] != true {
		x["enabled"] = false
		runtimeDenied(x, "binding_disabled")
		return nil
	}
	room := queued < p.Policy.MaxConcurrency
	x["allowQueue"] = policy == "allow-queue" && room
	if !room || evidence.online != "online" && x["allowQueue"] != true {
		runtimeDenied(x, "runtime_unavailable")
		if !room {
			x["error"].(crObject)["reasons"] = []string{"runtime_unavailable", "queue_full"}
		}
		return nil
	}
	delete(x, "error")
	delete(x, "reason")
	x["available"], x["ready"] = true, evidence.ready
	if !evidence.ready && evidence.online == "online" {
		x["reason"] = "capacity_busy"
	}
	return nil
}
