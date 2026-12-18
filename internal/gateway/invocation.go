package gateway

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"slices"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/lib/pq"
)

// Action auth is supplied only after the adapter verifies the authorization.
type invocationMessage struct {
	ConsumerTools                               []crObject `json:",omitempty"`
	ToolCallID                                  string     `json:",omitempty"`
	Alias, MessageID, ContextID, TaskID, Action string
	Input                                       json.RawMessage
	Name, ManifestHash, Source                  string
	Binding                                     reviewPin
	expectedBinding                             string
}

type invocationPublication struct {
	EffectivePublication
	scope             Scope
	id                string
	pin               reviewPin
	members           []string
	dispatchPolicy    string
	inheritedID       string
	inheritedRevision int64
	epoch             int64
}

func (op *operation) invocationTarget(alias, action string) (invocationPublication, error) {
	a := op.actor
	if a.consumerID == "" || a.principalID == "" || alias == "" {
		return invocationPublication{}, errForbidden
	}
	if err := op.checkPublishedAvailability(alias, action); err != nil {
		return invocationPublication{}, err
	}
	s := Scope{WorkspaceID: a.WorkspaceID, ProjectID: a.ProjectID}
	entries, err := op.effectivePublications(s, alias)
	if err != nil {
		return invocationPublication{}, err
	}
	if len(entries) != 1 {
		return invocationPublication{}, errNotFound
	}
	e := entries[0]
	return invocationPublication{EffectivePublication: e, scope: s, id: publicationBinding{Target: e.Target}.id()}, nil
}

func (op *operation) invokePublished(m invocationMessage) (string, error) {
	permission := "invoke"
	switch m.Action {
	case "send":
		if m.TaskID != "" {
			return "", invalid("New messages cannot specify a task")
		}
	case "input", "auth":
		permission = "resume"
		if !validID(m.TaskID) || !validID(m.ContextID) {
			return "", invalid("Continuation requires task and context")
		}
	default:
		return "", invalid("Invalid message action")
	}
	var err error
	if !validID(m.MessageID) || m.ContextID != "" && !validID(m.ContextID) || !json.Valid(m.Input) {
		return "", invalid("Invalid message")
	}
	m.Input, err = canonicalJSON(m.Input)
	if err != nil {
		return "", err
	}
	a := op.actor
	p, err := op.project(a.WorkspaceID, a.ProjectID)
	if err != nil {
		return "", err
	}
	if p.subproject {
		if a.parentProjectID == "" {
			return "", errForbidden
		}
	} else if err = p.checkCreation(); err != nil {
		return "", err
	}
	op.event.WorkspaceID, op.event.ProjectID, op.event.UserID = p.WorkspaceID, p.ID, a.principalID
	key, _ := json.Marshal([]string{a.WorkspaceID, a.ProjectID, a.consumerID, a.principalID, m.MessageID})
	// Serialize even a missing row. Read the winner in a fresh READ COMMITTED statement.
	if _, err = op.exec("SELECT pg_advisory_xact_lock(hashtextextended($1,0))", string(key)); err != nil {
		return "", err
	}
	id, prior, err := op.priorInvocation(m.MessageID)
	if err != nil {
		return "", err
	}
	pub, err := op.resolveInvocation(m, permission, id)
	if err != nil {
		return "", err
	}
	if !slices.Contains(p.Policy.Capabilities, pub.Contract.capability()) {
		return "", errPolicy
	}
	if m.expectedBinding != "" && m.expectedBinding != pub.pinToken() {
		return "", errBindingRevision
	}
	m.Alias, m.Binding = pub.Alias, pub.pin
	hash := jsonHash(m)
	if id != "" {
		if !bytes.Equal(hash, prior) {
			return "", errConflict
		}
		var selected string
		var admitted time.Time
		if err = op.row("SELECT agent_id,created_at FROM gateway_tasks WHERE id=$1", id).Scan(&selected, &admitted); err != nil {
			return "", err
		}
		if _, err = op.invocationMember(p, pub, selected, pub.Revision, admitted, true); err != nil {
			return "", err
		}
		if err = op.checkTaskResourcePolicyByID(id); err != nil {
			return "", err
		}
		op.event.TaskID = id
		return id, nil
	}
	if m.Action == "send" {
		id, err = op.startInvocation(p, pub, m)
	} else {
		id = m.TaskID
		err = op.resumeInvocation(p, pub, m)
	}
	if err != nil {
		return "", err
	}
	// The new or locked task serializes sequence allocation across different message IDs.
	_, err = op.exec(`INSERT INTO gateway_messages(workspace_id,project_id,consumer_id,principal_id,publication_id,message_id,task_id,seq,action,request_hash,created_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,(SELECT coalesce(max(seq),0)+1 FROM gateway_messages WHERE task_id=$7),$8,$9,$10)`,
		a.WorkspaceID, a.ProjectID, a.consumerID, a.principalID, pub.id, m.MessageID, id, m.Action, hash, op.now)
	if err != nil {
		return "", err
	}
	op.event.TaskID = id
	return id, nil
}

func (op *operation) priorInvocation(message string) (string, []byte, error) {
	a := op.actor
	var id string
	var hash []byte
	err := op.row(`SELECT task_id,request_hash FROM gateway_messages WHERE workspace_id=$1 AND project_id=$2
 AND consumer_id=$3 AND principal_id=$4 AND message_id=$5`, protocolArgs(a, message)...).Scan(&id, &hash)
	if err == sql.ErrNoRows {
		return "", nil, nil
	}
	return id, hash, err
}

func (op *operation) startInvocation(p Project, pub invocationPublication, m invocationMessage) (string, error) {
	var schema jsonschema.Schema
	if err := json.Unmarshal(pub.Contract.Input, &schema); err != nil {
		return "", err
	}
	resolved, err := schema.Resolve(nil)
	if err != nil {
		return "", err
	}
	var input any
	if json.Unmarshal(m.Input, &input) != nil || resolved.Validate(input) != nil {
		return "", invalid("Input does not match the publication contract")
	}
	a := op.actor
	if m.ContextID == "" {
		m.ContextID, err = randomID("ctx-")
		if err != nil {
			return "", err
		}
		_, err = op.exec(`INSERT INTO gateway_contexts(workspace_id,project_id,consumer_id,principal_id,context_id)
 VALUES($1,$2,$3,$4,$5)`, p.WorkspaceID, p.ID, a.consumerID, a.principalID, m.ContextID)
	} else {
		var compatible bool
		err = op.row(`SELECT EXISTS(SELECT FROM gateway_tasks t JOIN gateway_task_binding_pins b ON b.task_id=t.id
 JOIN gateway_publication_revisions r ON (r.workspace_id,r.project_id,r.publication_id,r.revision)=
 (b.workspace_id,b.project_id,b.publication_id,b.publication_revision)
 WHERE t.workspace_id=$1 AND t.project_id=$2 AND t.consumer_id=$3 AND t.principal_id=$4 AND t.a2a_context_id=$5
 AND b.binding_id=$6 AND r.contract_id=$7 AND r.contract_version=$8)
 FROM gateway_contexts WHERE workspace_id=$1 AND project_id=$2 AND consumer_id=$3 AND principal_id=$4 AND context_id=$5`,
			p.WorkspaceID, p.ID, a.consumerID, a.principalID, m.ContextID, pub.pin.ID, pub.Contract.ID, pub.Contract.Version).Scan(&compatible)
		if err == nil && !compatible {
			return "", errBindingRevision
		}
	}
	if err != nil {
		return "", missing(err)
	}
	member, err := op.invocationMember(p, pub, "", pub.Revision, time.Time{}, false)
	if err != nil {
		return "", err
	}
	if err := op.admitInvocation(p, pub, member); err != nil {
		return "", err
	}
	id, err := randomID("task-")
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(member.Snapshot)
	if err != nil {
		return "", err
	}
	snapshot, remote := member.Snapshot, member.remote
	if len(m.ConsumerTools) > 0 && (remote || pub.inheritedID == "") {
		return "", errConsumerToolDenied
	}
	var model any
	if !remote {
		model = snapshot.managedModelID()
	}
	key, lineage := a.keyID, a.keyLineageID
	var prices any
	if a.parentProjectID != "" {
		key, lineage = "", ""
		prices, err = op.childPrices(member)
		if err != nil {
			return "", err
		}
	}
	_, err = op.exec(`INSERT INTO gateway_tasks(id,workspace_id,project_id,user_id,key_id,key_lineage_id,consumer_id,principal_id,
 publication_id,publication_revision,a2a_context_id,agent_id,agent_snapshot,capability,tools,model_id,model_requests,
 input,background,policy_version,status,created_at,updated_at,
 source_key_id,source_lineage_id,source_consumer_id,parent_project_id,subproject_epoch,subproject_access_revision,subproject_prices,source_workspace_id)
 VALUES($1,$2,$3,$4,NULLIF($5,''),NULLIF($6,''),$7,$4,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,'queued',$20,$20,
 CASE WHEN $25::bigint>0 THEN $21 END,CASE WHEN $25>0 THEN $22 END,NULLIF($23,''),NULLIF($24,''),NULLIF($25,0),NULLIF($26::bigint,0),$27,CASE WHEN $25>0 THEN $28 END)`,
		id, p.WorkspaceID, p.ID, a.principalID, key, lineage, a.consumerID, pub.id, pub.Revision, m.ContextID, snapshot.AgentID, raw,
		snapshot.Capability, pq.Array(snapshot.Tools), model, snapshot.ModelRequests, []byte(m.Input), p.Background, p.PolicyVersion, op.now,
		a.keyID, a.keyLineageID, a.sourceConsumerID, a.parentProjectID, a.subprojectEpoch, a.subprojectAccessRevision, prices, a.sourceWorkspaceID)
	if err != nil {
		return "", err
	}
	source := m.Source
	if source == "" {
		source = "a2a"
	}
	authorization := crObject{"agentId": snapshot.AgentID, "policyRevision": p.PolicyVersion, "tools": snapshot.Tools, "snapshotHash": crHash(string(raw)), "action": "invoke"}
	if a.parentProjectID != "" {
		authorization["inheritedId"], authorization["requirementRevision"] = pub.inheritedID, pub.inheritedRevision
		if len(m.ConsumerTools) > 0 {
			authorization["consumerTools"] = m.ConsumerTools
			authorization["consumerRequirement"] = m.Name
		}
		authorization["alias"], authorization["accessClient"] = pub.Alias, a.accessClientID
	}
	_, err = op.exec(`INSERT INTO gateway_task_binding_pins(workspace_id,project_id,access_client_id,consumer_id,principal_id,publication_id,publication_revision,task_id,binding_id,binding_revision,resolution_source,manifest_hash,authorization_snapshot,created_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,NULLIF($12,''),$13,$14)`, op.invocationArgs(a.consumerID, a.principalID, pub.id, pub.Revision, id, pub.pin.ID, pub.pin.Revision, source, m.ManifestHash, reviewJSON(authorization), op.now)...)
	if err != nil {
		return "", err
	}
	op.event.AgentID, op.event.PolicyVersion = snapshot.AgentID, p.PolicyVersion
	if remote {
		return id, op.reserveRemoteTask(id)
	} else {
		if err := op.checkTaskFee(id, snapshot.Pricing); err != nil {
			return "", err
		}
		if _, err = op.exec(`INSERT INTO gateway_task_model_bindings(task_id,provider_id,model_id) VALUES($1,$2,$3)`, id, snapshot.ProviderID, snapshot.ModelID); err != nil {
			return "", err
		}
		if err = op.recordWorkbenchDispatch(id, pub.scope, member.strategy, member.members, member.workbenchCandidate, member.skipped); err != nil {
			return "", err
		}
		if err = op.pinWorkbenchAttemptResources(id, member.WorkbenchAttemptConfiguration); err != nil {
			return "", err
		}
		if err = op.notifyQueuedTask(p.ID, p.WorkspaceID, snapshot.Capability, snapshot.ModelRoute); err != nil {
			return "", err
		}
	}
	return id, nil
}

type invocationSelection struct {
	workbenchCandidate
	remote   bool
	strategy string
	members  []string
	skipped  []workbenchSkippedAgent
}

// Continuations check current membership but keep the original revision and never rotate.
func (op *operation) invocationMember(p Project, pub invocationPublication, selected string, revision int64, admitted time.Time, replay bool) (invocationSelection, error) {
	var empty invocationSelection
	_, settings, err := op.workbenchPublishedSettings(pub.scope, pub.Revision)
	if err != nil {
		return empty, err
	}
	members := slices.DeleteFunc(slices.Clone(settings.members(pub.Target)), func(id string) bool { return !slices.Contains(pub.members, id) })
	if selected != "" {
		if !slices.Contains(members, selected) {
			return empty, errNotFound
		}
		members = []string{selected}
		if revision != pub.Revision {
			return empty, errBindingRevision
		}
	} else if pub.Target.Type == "group" {
		members, err = op.workbenchCandidateOrder(pub.scope, revision, workbenchTargetRoute{WorkbenchTaskTarget: pub.Target, Strategy: settings.Groups[pub.Target.ID].Strategy, Agents: members})
		if err != nil {
			return empty, err
		}
	}
	selection := invocationSelection{strategy: settings.Groups[pub.Target.ID].Strategy, members: members, skipped: []workbenchSkippedAgent{}}
	last := error(errNotFound)
	for i, id := range members {
		pin := settings.Agents[id]
		enabled, err := op.dispatchTargetEnabled(pub.scope, WorkbenchTarget{"agent", id})
		if err != nil {
			return empty, err
		}
		var grant int64
		if enabled && pin.Contract != nil {
			grant, err = op.checkPublicationMember(pub.scope, id, pin)
		}
		if err != nil {
			return empty, err
		}
		if grant == 0 {
			err = errNotFound
		} else if pin.RemoteRevision != 0 {
			selection.Snapshot = CompanyAgentSnapshot{AgentID: id, AssignmentRevision: pin.AssignmentRevision, Capability: pin.Contract.capability(), PolicyVersion: p.PolicyVersion, Tools: []string{}}
			err = op.applyBindingSnapshot(pub.scope, op.actor.executionClient(), pub.pin, &selection.Snapshot)
			if err == nil {
				selection.remote = true
				return selection, nil
			}
		} else {
			candidate := workbenchCandidate{index: i}
			candidate.WorkbenchAttemptConfiguration, err = op.workbenchConfiguration(p, pub.scope, settings, revision, pub.Target, id, admitted)
			if err == nil {
				err = op.applyBindingSnapshot(pub.scope, op.actor.executionClient(), pub.pin, &candidate.Snapshot)
			}
			if err == nil {
				candidate.Model, err = (workbenchDispatchOwners{}).binding(op, pub.scope, candidate.Snapshot)
			}
			if err == nil && !replay && !budgetFits(p, candidate.Snapshot.ModelRequests) {
				err = errBudget
			}
			if err == nil {
				selection.workbenchCandidate = candidate
				return selection, nil
			}
		}
		if !workbenchCandidateDenied(err) && err != errBudget {
			return empty, err
		}
		selection.skipped = append(selection.skipped, workbenchSkippedAgent{id, err.Error()})
		last = err
	}
	return empty, last
}

type invocationTask struct {
	taskState
	contextID                    string
	revision                     int64
	pending, reconciling, remote bool
	attemptID, nodeID            string
}

func (op *operation) lockInvocation(pub invocationPublication, id string) (invocationTask, error) {
	a := op.actor
	var t invocationTask
	var raw []byte
	err := op.row(`SELECT t.id,t.workspace_id,t.project_id,t.user_id,t.agent_id,t.capability,t.policy_version,t.created_at,
 t.status,t.a2a_context_id,t.publication_revision,t.cancel_requested_at IS NOT NULL,t.reconciliation_pending,
 t.model_id IS NULL,coalesce(t.attempt_id,''),coalesce(a.node_id,''),t.result_ref,t.agent_snapshot
 FROM gateway_tasks t LEFT JOIN gateway_attempts a ON a.id=t.attempt_id
 WHERE t.workspace_id=$1 AND t.project_id=$2 AND t.consumer_id=$3 AND t.principal_id=$4
 AND t.publication_id=$5 AND t.id=$6 FOR UPDATE OF t`, a.WorkspaceID, a.ProjectID, a.consumerID, a.principalID, pub.id, id).
		Scan(&t.ID, &t.WorkspaceID, &t.ProjectID, &t.UserID, &t.AgentID, &t.Capability, &t.PolicyVersion, &t.CreatedAt,
			&t.Status, &t.contextID, &t.revision, &t.pending, &t.reconciling, &t.remote, &t.attemptID, &t.nodeID, &t.ResultRef, &raw)
	if err != nil {
		return t, missing(err)
	}
	var snapshot CompanyAgentSnapshot
	if err = json.Unmarshal(raw, &snapshot); err != nil {
		return t, err
	}
	t.setAgentSnapshot(&snapshot)
	op.setTaskScope(t.taskState)
	op.event.AttemptID, op.event.NodeID = t.attemptID, t.nodeID
	return t, nil
}

func (op *operation) resumeInvocation(p Project, pub invocationPublication, m invocationMessage) error {
	t, err := op.lockInvocation(pub, m.TaskID)
	if err != nil {
		return err
	}
	if t.contextID != m.ContextID {
		return errNotFound
	}
	if t.pending || t.reconciling || t.Status != "waiting_"+m.Action {
		return errState
	}
	if op.actor.parentProjectID != "" {
		call, err := op.childToolCall(t.ID)
		if err != nil {
			return err
		}
		if regString(call, "toolCallId") != m.ToolCallID {
			return errConsumerToolConflict
		}
	}
	// A matching node-requested tool turn is separate from arbitrary user input.
	if m.Action == "input" && m.ToolCallID == "" && !pub.Contract.Capabilities["input_required"] {
		return errPolicy
	}
	if !slices.Contains(p.Policy.Capabilities, t.Capability) {
		return errPolicy
	}
	member, err := op.invocationMember(p, pub, t.AgentID, t.revision, t.CreatedAt, false)
	if err != nil {
		return err
	}
	pub.members = []string{t.AgentID}
	if err := op.admitInvocation(p, pub, member); err != nil {
		return err
	}
	if member.remote != t.remote {
		return errPolicy
	}
	if !t.remote {
		d, err := op.workbenchDispatchState(t.ID)
		if err != nil {
			return err
		}
		if d.Revision != t.revision || d.Target != pub.Target || !matchesWorkbenchCandidate(t.taskState, d, member.workbenchCandidate) {
			return errPolicy
		}
	}
	if err = op.checkTaskResourcePolicyByID(t.ID); err != nil {
		return err
	}
	if err = op.checkTaskResultReference(t.taskState); err != nil {
		return err
	}
	if t.attemptID != "" {
		if _, err = op.exec(`UPDATE gateway_attempts SET continuation_at=coalesce(continuation_at,$2) WHERE id=$1`, t.attemptID, op.now); err != nil {
			return err
		}
	}
	_, err = op.exec(`UPDATE gateway_tasks SET status='queued',reason_code='',prior_result_ref=result_ref,
 result_ref='',resume_input=$2,queue_order=nextval('gateway_queue_order'),updated_at=$3,
 queue_observed_at=NULL,queue_observed_reason=NULL WHERE id=$1`, t.ID, []byte(m.Input), op.now)
	if err != nil || t.remote {
		return err
	}
	return op.notifyQueuedTask(p.ID, p.WorkspaceID, t.Capability, t.ModelRoute)
}

// Existing tasks retain their admitted contract even when a target is switched off.
func (op *operation) acceptedPublication(alias, id, action string) (invocationPublication, error) {
	a := op.actor
	var pub invocationPublication
	if !a.allows(action, alias) {
		return pub, errNotFound
	}
	var raw []byte
	err := op.row(`SELECT t.publication_id,t.publication_revision,to_jsonb(c)-'workspace_id'-'project_id'
 FROM gateway_tasks t
 JOIN gateway_publications p ON (p.workspace_id,p.project_id,p.id)=(t.workspace_id,t.project_id,t.publication_id)
 JOIN gateway_publication_revisions r ON (r.workspace_id,r.project_id,r.publication_id,r.revision)=
 (t.workspace_id,t.project_id,t.publication_id,t.publication_revision)
 JOIN gateway_contract_versions c ON (c.workspace_id,c.project_id,c.contract_id,c.version)=
 (r.workspace_id,r.project_id,r.contract_id,r.contract_version)
 WHERE t.workspace_id=$1 AND t.project_id=$2 AND t.consumer_id=$3 AND t.principal_id=$4 AND p.alias=$5 AND t.id=$6`,
		append(protocolArgs(a, alias), id)...).Scan(&pub.id, &pub.Revision, &raw)
	if err != nil {
		return pub, missing(err)
	}
	pub.Alias = alias
	return pub, json.Unmarshal(raw, &pub.Contract)
}

func (op *operation) cancelPublished(alias, id string) error {
	pub, err := op.acceptedPublication(alias, id, "cancel")
	if err != nil {
		return err
	}
	t, err := op.lockInvocation(pub, id)
	if err != nil {
		return err
	}
	if !pub.Contract.Capabilities["cancel"] {
		return errState
	}
	switch t.Status {
	case "cancelled", "cancelling":
		return nil
	case "queued", "running", "waiting_input", "waiting_auth":
	default:
		return errState
	}
	if t.pending {
		return nil
	}
	// A remote task can still be waiting upstream between dispatches.
	needsConfirmation := t.Status == "running" || t.reconciling ||
		(t.remote && (t.attemptID != "" || t.Status != "queued"))
	if !needsConfirmation {
		_, err = op.exec(`UPDATE gateway_tasks SET status='cancelled',reason_code='cancelled',result_ref='',
 cancel_requested_at=$2,updated_at=$2 WHERE id=$1`, id, op.now)
		return err
	}
	if !t.remote && t.attemptID != "" {
		_, err = op.exec(`UPDATE gateway_tasks SET status='cancelling',reason_code='cancelled',cancel_requested_at=$2,updated_at=$2 WHERE id=$1`, id, op.now)
	} else {
		_, err = op.exec(`UPDATE gateway_tasks SET cancel_requested_at=$2,updated_at=$2 WHERE id=$1`, id, op.now)
	}
	if err != nil || t.remote || t.attemptID == "" {
		return err
	}
	if err = op.interruptManagedModels(t.attemptID); err != nil {
		return err
	}
	return op.notifyNode(t.nodeID, WakeLease)
}
