package gateway

import (
	"database/sql"
	"errors"
	"time"

	"github.com/lib/pq"
)

// An empty run ID selects the administrator's default. Once a run exists,
// even an idempotent start must resolve its original slot, never today's default.
type runTarget struct {
	node        string
	target      WorkbenchTarget
	publication int64
	task        string
}

type runBinding struct {
	reviewPin
	publication    int64
	target         WorkbenchTarget
	dispatchPolicy string
	members        []string
}

func (op *operation) runBinding(kind, run, action string, t runTarget) (runBinding, error) {
	pin := runBinding{target: t.target}
	var alias string
	a := op.actor
	// V10 enforces one default per Client and publication. Its immutable ID
	// distinguishes a direct Agent from a Group with the same name.
	err := op.row(`SELECT b.binding_id,b.revision,p.current_revision,p.alias,b.dispatch_policy,
 ARRAY(SELECT m.agent_id FROM gateway_binding_members m
 JOIN gateway_agent_grants g USING(workspace_id,agent_id)
 JOIN gateway_company_agents ca ON ca.id=m.agent_id
 JOIN gateway_project_agents pa USING(workspace_id,project_id,agent_id)
 JOIN gateway_publication_members pm ON (pm.workspace_id,pm.project_id,pm.publication_id,pm.revision,pm.agent_id)=
 (m.workspace_id,m.project_id,m.publication_id,m.publication_revision,m.agent_id)
 WHERE (m.workspace_id,m.project_id,m.access_client_id,m.binding_id,m.binding_revision)=
 (b.workspace_id,b.project_id,b.access_client_id,b.binding_id,b.revision)
 AND (pr.agent_id IS NULL OR pr.agent_id=m.agent_id)
 AND pm.kind='managed'  AND pa.company_revision=pm.company_revision AND ca.enabled AND ca.deleted_at IS NULL
 AND g.enabled AND b.policy_snapshot->'grants'->m.agent_id=to_jsonb(g.revision)
 AND NOT EXISTS (SELECT FROM gateway_target_availability sw WHERE
 (sw.workspace_id,sw.project_id,sw.target_kind,sw.target_id)=(m.workspace_id,m.project_id,'agent',m.agent_id) AND NOT sw.enabled)
 ORDER BY m.position)
 FROM gateway_binding_revisions b
 JOIN gateway_publications p ON (p.workspace_id,p.project_id,p.id,p.current_revision)=
 (b.workspace_id,b.project_id,b.publication_id,b.publication_revision)
 JOIN gateway_projects j ON (j.workspace_id,j.id)=(p.workspace_id,p.project_id)
 JOIN gateway_publication_revisions pr ON (pr.workspace_id,pr.project_id,pr.publication_id,pr.revision)=
 (p.workspace_id,p.project_id,p.id,p.current_revision)
 WHERE b.workspace_id=$1 AND b.project_id=$2 AND b.access_client_id=$3
 AND p.id=$4 AND ($5::bigint=0 OR p.current_revision=$5)
 AND CASE WHEN pr.agent_id IS NULL THEN 'group:'||pr.group_id ELSE 'agent:'||pr.agent_id END=p.id
 AND (b.status='enabled' OR ($11<>'' AND b.status='retired')) AND p.enabled AND j.status='active'
 AND b.policy_snapshot->'policyRevision'=to_jsonb(j.policy_version)
 AND CASE WHEN $6='' THEN b.is_default AND NOT EXISTS(
 SELECT FROM gateway_binding_revisions other WHERE other.workspace_id=$1 AND other.project_id=$2
 AND other.access_client_id=$3 AND other.publication_id=$4 AND other.is_default
 AND (other.binding_id,other.revision)<>(b.binding_id,b.revision)) ELSE EXISTS(
 SELECT FROM gateway_run_binding_pins r WHERE r.run_id=$6 AND r.run_kind=$7 AND r.node_id=$8
 AND r.consumer_id=$9 AND r.principal_id=$10 AND coalesce(r.task_id,'')=$11
 AND (r.workspace_id,r.project_id,r.access_client_id,r.binding_id,r.binding_revision)=
 (b.workspace_id,b.project_id,b.access_client_id,b.binding_id,b.revision)) END
 AND NOT EXISTS (SELECT FROM gateway_binding_resources br
 LEFT JOIN gateway_registration_resource_revisions rr ON (rr.workspace_id,rr.project_id,rr.resource_id,rr.revision)=
 (br.workspace_id,br.project_id,br.project_resource_id,br.resource_revision)
 LEFT JOIN gateway_platform_resource_grants pg ON (pg.workspace_id,pg.project_id,pg.access_client_id,pg.resource_id,pg.resource_revision)=
 (br.workspace_id,br.project_id,br.access_client_id,br.platform_resource_id,br.resource_revision)
 WHERE (br.workspace_id,br.project_id,br.access_client_id,br.binding_id,br.binding_revision)=
 (b.workspace_id,b.project_id,b.access_client_id,b.binding_id,b.revision)
 AND CASE WHEN br.source='platform' THEN pg.resource_id IS NULL OR pg.revoked_at IS NOT NULL
 ELSE rr.status IS NULL OR (rr.status<>'enabled' AND ($11='' OR rr.status<>'retired')) END)
 FOR SHARE OF b,p`, op.regArgs(publicationBinding{Target: t.target}.id(), t.publication, run, kind, t.node, a.consumerID, a.principalID, t.task)...).Scan(&pin.ID, &pin.Revision, &pin.publication, &alias, &pin.dispatchPolicy, pq.Array(&pin.members))
	if errors.Is(err, sql.ErrNoRows) {
		return pin, errVersion
	}
	if err != nil {
		return pin, err
	}
	if run != "" && !a.allowsTarget(alias) {
		return pin, errNotFound
	}
	if !a.allows(action, alias) {
		return pin, errForbidden
	}
	if len(pin.members) == 0 {
		return pin, errVersion
	}
	if err := op.checkPublishedAvailability(alias, action); err != nil {
		var fault *apiError
		if errors.As(err, &fault) {
			return pin, errVersion
		}
		return pin, err
	}
	return pin, nil
}

// Run admission checks every pinned target without reserving future slots.
// Recheck the dispatched node after replay detection, in the insert transaction.
func (op *operation) admitRunBinding(p Project, pin runBinding) error {
	return op.admitBinding(p, invocationPublication{
		EffectivePublication: EffectivePublication{Target: pin.target, Revision: pin.publication},
		scope:                Scope{WorkspaceID: p.WorkspaceID, ProjectID: p.ID},
		pin:                  pin.reviewPin,
		members:              pin.members,
		dispatchPolicy:       pin.dispatchPolicy,
	})
}

func (op *operation) saveRunBinding(kind, run, node, task string, pin runBinding) error {
	a := op.actor
	_, err := op.exec(`INSERT INTO gateway_run_binding_pins(workspace_id,project_id,access_client_id,consumer_id,
 principal_id,lineage_id,run_kind,run_id,node_id,binding_id,binding_revision,task_id)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,NULLIF($12,''))`, op.regArgs(a.consumerID, a.principalID, a.keyLineageID, kind, run, node, pin.ID, pin.Revision, task)...)
	return err
}

func (op *operation) attachRunTask(kind, run, node, task string) error {
	var id string
	err := op.row(`UPDATE gateway_run_binding_pins SET task_id=$7 WHERE `+regScope+`
 AND run_kind=$4 AND run_id=$5 AND node_id=$6 AND task_id IS NULL RETURNING task_id`, op.regArgs(kind, run, node, task)...).Scan(&id)
	if err == sql.ErrNoRows {
		return errVersion
	}
	return err
}

func (op *operation) applyRunBinding(s Scope, pin runBinding, snapshot *CompanyAgentSnapshot) error {
	err := op.applyBindingSnapshot(s, op.actor.accessClientID, pin.reviewPin, snapshot)
	var fault *apiError
	if errors.As(err, &fault) {
		return errVersion
	}
	return err
}

func (op *operation) workflowBindings(id, action string, agents, tasks [3]string) ([3]runBinding, error) {
	var pins [3]runBinding
	for i, agent := range agents {
		t := runTarget{node: workflowNodes[i], target: WorkbenchTarget{"agent", agent}, task: tasks[i]}
		pin, err := op.runBinding("workflow", id, action, t)
		if err != nil {
			return pins, err
		}
		pins[i] = pin
	}
	return pins, nil
}

var workflowNodes = [3]string{"parent", "1", "2"}

func (op *operation) checkWorkflowBindings(r *storedWorkflow, action string) error {
	v := r.view
	var err error
	r.bindings, err = op.workflowBindings(v.ID, action, [3]string{r.parentAgentID, v.Steps[0].AgentID, v.Steps[1].AgentID}, [3]string{v.ParentTaskID, v.Steps[0].TaskID, v.Steps[1].TaskID})
	return err
}

// Verify the reviewed standalone member before inheriting mandatory controls.
// The parent digest is part of the derived policy, never the approved hash.
func (op *operation) workflowSnapshot(p Project, id string, pin runBinding, parent *CompanyAgentSnapshot) (CompanyAgentSnapshot, error) {
	s := Scope{WorkspaceID: p.WorkspaceID, ProjectID: p.ID}
	rev, settings, err := op.workbenchPublishedSettings(s, 0)
	if err != nil {
		return CompanyAgentSnapshot{}, err
	}
	if rev != pin.publication {
		return CompanyAgentSnapshot{}, errVersion
	}
	cfg, err := op.workbenchConfiguration(p, s, settings, rev, WorkbenchTarget{"agent", id}, id, time.Time{})
	if err != nil {
		return CompanyAgentSnapshot{}, err
	}
	snapshot := cfg.Snapshot
	if snapshot.Resources == nil || snapshot.ResourcePolicy == nil {
		return snapshot, errPolicy
	}
	base := len(snapshot.Resources.Entries)
	if err := op.applyRunBinding(s, pin, &snapshot); err != nil {
		return snapshot, err
	}
	assignment, err := op.authorizedCompanyAgent(p, s.WorkspaceID, id)
	if err != nil {
		return snapshot, err
	}
	if assignment.Agent.Revision != snapshot.AgentRevision || assignment.Revision != snapshot.AssignmentRevision {
		return snapshot, errVersion
	}
	if parent == nil {
		return snapshot, nil
	}
	policy, err := op.loadResourcePolicyResolution(s, assignment.Agent)
	if err != nil {
		return snapshot, err
	}
	mounts := workbenchRouteMounts{agent: settings.Agents[id].Resources}
	var overlay *workbenchRouteMounts
	if !mounts.empty() {
		overlay = &mounts
	}
	child, err := op.resolveResourceConfigurationWithMounts(p, assignment, policy, parent, overlay)
	if err != nil {
		return snapshot, err
	}
	if !subset(snapshot.Tools, child.tools) || len(snapshot.Resources.Entries) < base {
		return snapshot, errPolicy
	}
	for _, entry := range child.manifest.Entries {
		if !subset(entry.RequiredTools, snapshot.Tools) {
			return snapshot, errPolicy
		}
	}
	if len(snapshot.ResourcePolicy.Resolution.InstructionLayers) != 2 || len(child.policy.Resolution.InstructionLayers) != 2 {
		return snapshot, errPolicy
	}
	// Preserve project resources appended by the binding, in approved order.
	extra := snapshot.Resources.Entries[base:]
	standard := snapshot.ResourcePolicy.Resolution.InstructionLayers[1].Entries
	if len(standard) < len(extra) {
		return snapshot, errPolicy
	}
	for _, entry := range extra {
		child.manifest.Entries = append(child.manifest.Entries, entry)
		child.manifest.ResolvedTextSizeBytes += entry.TextSizeBytes
	}
	layer := &child.policy.Resolution.InstructionLayers[1]
	layer.Entries = append(layer.Entries, standard[len(standard)-len(extra):]...)
	child.manifest.ManifestSHA256 = child.manifest.Hash()
	child.policy.Resolution.ResolvedTextSizeBytes = child.manifest.ResolvedTextSizeBytes
	child.policy.Resolution.ToolAllowlist = snapshot.Tools
	child.policy.PolicySnapshotDigest, err = child.policy.Hash()
	if err != nil {
		return snapshot, err
	}
	snapshot.Resources, snapshot.ResourcePolicy = child.manifest, child.policy
	manifest, err := child.policy.WorkerManifest(child.manifest)
	if err != nil || !manifest.VerifyText() {
		return snapshot, errPolicy
	}
	return snapshot, nil
}

// Approval is an admin operation. Re-evaluate the owner's current grants in
// a separate principal without changing the reviewer or the audit actor.
func (op *operation) runOwner(s Scope, kind, run, node string) (*operation, error) {
	owner := *op
	a := principal{}
	a.WorkspaceID, a.ProjectID = s.WorkspaceID, s.ProjectID
	err := op.row(`SELECT c.id,c.access_client_id,u.principal_id,`+effectiveActions+`,`+effectiveTargets+`
 FROM gateway_consumers c `+activeClientJoin+`
 JOIN gateway_run_binding_pins u ON (u.workspace_id,u.project_id,u.consumer_id)=(c.workspace_id,c.project_id,c.id)
 JOIN gateway_key_lineages l ON (l.workspace_id,l.lineage_id)=(c.workspace_id,c.lineage_id)
 WHERE u.workspace_id=$1 AND u.project_id=$2 AND u.run_kind=$3 AND u.run_id=$4 AND u.node_id=$5 AND c.enabled
 AND l.revoked_at IS NULL AND l.suspended_at IS NULL FOR SHARE`, s.WorkspaceID, s.ProjectID, kind, run, node).Scan(&a.consumerID, &a.accessClientID, &a.principalID, pq.Array(&a.consumerActions), pq.Array(&a.consumerTargets))
	if err == sql.ErrNoRows {
		return nil, errVersion
	}
	if err != nil {
		return nil, err
	}
	owner.actor = a
	return &owner, nil
}
