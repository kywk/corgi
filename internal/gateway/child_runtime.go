package gateway

import (
	"database/sql"
	"slices"
	"strings"

	"github.com/lib/pq"
)

// Child projections only accept explicitly supported transports. In particular,
// the parent grant never authorizes a child registration, lease or workflow.
func (op *operation) childRuntimeRoute(project string) bool {
	if !consumerProjectID.MatchString(project) {
		return false
	}
	path := op.request.URL.Path
	prefix := "/v1/projects/" + project
	if op.ctx.Value(childTaskRoute{}) != nil && strings.HasPrefix(path, prefix+"/requirements/") {
		return true
	}
	switch path {
	case prefix, prefix + "/availability", prefix + "/availability/query", prefix + "/messages:send", prefix + "/messages:stream", prefix + "/mcp", "/artifacts/download":
		return true
	}
	return strings.HasPrefix(path, prefix+"/agents/") || op.ctx.Value(protocolInternal{}) != nil && strings.HasPrefix(path, "/agents/")
}

func (op *operation) createSubprojectMapping(child string) error {
	return op.ensureSubprojectMapping(op.actor.WorkspaceID, op.actor.accessClientID, child)
}

// The grant writer holds the child and access locks. Re-enabling a grant
// must retain its local consumer and therefore its original principals.
func (op *operation) ensureSubprojectMapping(source, client, child string) error {
	var workspace string
	var epoch int64
	var mapped bool
	err := op.row(`SELECT s.workspace_id,s.epoch,EXISTS(SELECT FROM gateway_subproject_mappings m
 WHERE (m.source_workspace_id,m.access_client_id,m.project_id,m.epoch)=($1,$2,s.project_id,s.epoch))
 FROM gateway_subprojects s WHERE s.parent_workspace_id=$1 AND s.project_id=$3
 FOR SHARE`, source, client, child).Scan(&workspace, &epoch, &mapped)
	if err != nil || mapped {
		return err
	}
	local, err := randomID("ac_local_")
	if err != nil {
		return err
	}
	consumer, err := randomID("consumer-")
	if err != nil {
		return err
	}
	_, err = op.exec(`INSERT INTO gateway_access_clients(workspace_id,id,name,enabled,subproject_local)
 VALUES($1,$2,$3,true,true)`, workspace, local, child)
	if err != nil {
		return err
	}
	_, err = op.exec(`INSERT INTO gateway_access_client_projects(workspace_id,access_client_id,project_id,enabled,actions,targets)
 VALUES($1,$2,$3,true,'{discover,invoke,read,resume,cancel}','{*}')`, workspace, local, child)
	if err != nil {
		return err
	}
	_, err = op.exec(`INSERT INTO gateway_consumers(workspace_id,access_client_id,project_id,id,enabled,actions,targets)
 SELECT workspace_id,access_client_id,project_id,$4,true,actions,targets FROM gateway_access_client_projects
 WHERE workspace_id=$1 AND access_client_id=$2 AND project_id=$3`, workspace, local, child, consumer)
	if err != nil {
		return err
	}
	_, err = op.exec(`INSERT INTO gateway_subproject_mappings(source_workspace_id,access_client_id,project_id,epoch,workspace_id,local_access_client_id,consumer_id)
 VALUES($1,$2,$3,$6,$7,$4,$5)`, source, client, child, local, consumer, epoch, workspace)
	return err
}

// Both parent-scoped discovery and direct URLs require a live execution identity
// for the exact source grant and current ownership interval.
const currentSubprojectMapping = ` JOIN gateway_subproject_mappings m ON (m.source_workspace_id,m.access_client_id,m.project_id,m.epoch,m.workspace_id)=
 (a.source_workspace_id,a.access_client_id,s.project_id,s.epoch,s.workspace_id)
 JOIN gateway_access_clients l ON (l.workspace_id,l.id)=(m.workspace_id,m.local_access_client_id) AND l.subproject_local AND l.enabled
 JOIN gateway_access_client_projects lp ON (lp.workspace_id,lp.access_client_id,lp.project_id)=(m.workspace_id,m.local_access_client_id,m.project_id) AND lp.enabled
 JOIN gateway_consumers lc ON lc.id=m.consumer_id AND lc.enabled AND lc.lineage_id IS NULL
`

// An independent grant uses the lineage ceiling as a whole. A derived
// grant can only narrow that same ceiling through the current parent grant.
// Source grant, local mapping, epoch and both project switches stay locked
// until the operation commits. Suspension does not revoke historical reads.
func (op *operation) resolveSubprojectConsumer(p principal, child string) (principal, error) {
	if !consumerProjectID.MatchString(child) || p.keyLineageID == "" || p.keyID == "" {
		return principal{}, errProjectInaccessible
	}
	var archived bool
	p.sourceWorkspaceID = p.WorkspaceID
	err := op.row(`SELECT c.id,c.project_id,
 CASE WHEN a.independent THEN c.actions ELSE `+effectiveActions+` END,
 CASE WHEN a.independent THEN c.targets ELSE `+effectiveTargets+` END,
 parent.status='archived' OR child.status='archived' OR s.archived_at IS NOT NULL,
 m.consumer_id,m.local_access_client_id,m.epoch,a.revision,s.workspace_id,parent.status<>'active',s.activated
 FROM gateway_consumers c
 JOIN gateway_access_client_projects cp ON (cp.workspace_id,cp.access_client_id,cp.project_id)=
 (c.workspace_id,c.access_client_id,c.project_id)
 JOIN gateway_projects parent ON (parent.workspace_id,parent.id)=(c.workspace_id,c.project_id)
 JOIN gateway_subprojects s ON (s.parent_workspace_id,s.parent_project_id)=(c.workspace_id,c.project_id)
 JOIN gateway_projects child ON (child.workspace_id,child.id)=(s.workspace_id,s.project_id)
 JOIN gateway_subproject_epochs e ON (e.project_id,e.epoch,e.workspace_id)=(s.project_id,s.epoch,s.workspace_id) AND e.ended_at IS NULL
 JOIN gateway_subproject_access a ON (a.source_workspace_id,a.access_client_id,a.project_id)=(c.workspace_id,c.access_client_id,s.project_id)
 `+currentSubprojectMapping+` WHERE c.workspace_id=$1 AND c.lineage_id=$2 AND c.access_client_id=$3 AND c.enabled
 AND s.project_id=$4 AND child.is_subproject AND NOT a.denied
 AND (a.independent OR (a.derived AND cp.enabled AND s.creator_access_client_id=c.access_client_id))
 FOR SHARE`, p.sourceWorkspaceID, p.keyLineageID, p.accessClientID, child).Scan(&p.sourceConsumerID, &p.parentProjectID, pq.Array(&p.consumerActions), pq.Array(&p.consumerTargets), &archived, &p.consumerID, &p.localAccessClientID, &p.subprojectEpoch, &p.subprojectAccessRevision, &p.WorkspaceID, &p.parentSuspended, &p.childActivated)
	if err == sql.ErrNoRows {
		return principal{}, errProjectInaccessible
	}
	if err != nil {
		return principal{}, err
	}
	p.ProjectID = child
	p.consumerActions = slices.DeleteFunc(p.consumerActions, registrationAction)
	if archived {
		// Only protocol task reads, artifact delivery and an existing SSE poll
		// can consume historical data. Never grant discovery or continuation.
		path := op.request.URL.Path
		if !p.hasConsumerAction("read") || !(op.ctx.Value(childTaskRoute{}) == "read" || path == "/artifacts/download" || strings.HasSuffix(path, "/mcp") ||
			strings.Contains(path, "/agents/") || strings.HasSuffix(path, "/messages:stream") && op.ctx.Value(childStreamPoll{}) != nil) {
			return principal{}, errProjectInaccessible
		}
		p.consumerActions = []string{"read"}
	}
	if len(p.consumerActions) == 0 || len(p.consumerTargets) == 0 {
		return principal{}, errForbidden
	}
	return p, nil
}

func (a principal) executionClient() string {
	if a.parentProjectID != "" {
		return a.localAccessClientID
	}
	return a.accessClientID
}

func (op *operation) invocationArgs(extra ...any) []any {
	a := op.actor
	return append([]any{a.WorkspaceID, a.ProjectID, a.executionClient()}, extra...)
}

var errChildUnconfigured = &apiError{409, "agent_not_configured", "Agent not configured"}

// Native requests carry a reviewed name and pin. A2A and MCP can only
// select the unique default. Neither path may use an ordinary publication
// unless it still belongs to the inherited, approved set.
func (op *operation) childBinding(m invocationMessage, action string) (subprojectBinding, error) {
	a := op.actor
	var empty subprojectBinding
	if !a.hasConsumerAction(action) || m.ManifestHash != "" {
		return empty, errForbidden
	}
	if a.parentSuspended {
		return empty, errRegistrationSuspended
	}
	if m.Alias != "" && !a.allowsTarget(m.Alias) {
		return empty, errTargetInaccessible
	}
	items, err := op.subprojectBindings(a.WorkspaceID, a.ProjectID, a.accessClientID, a.consumerTargets)
	if err != nil {
		return empty, err
	}
	return a.selectChildBinding(items, m, action)
}

func (a principal) selectChildBinding(items []subprojectBinding, m invocationMessage, action string) (subprojectBinding, error) {
	var empty, found subprojectBinding
	for _, b := range items {
		if m.Name != "" && b.Name != m.Name || m.Name == "" && (m.Alias == "" || m.Alias != b.Alias) {
			continue
		}
		if b.Pin.ID == "" || !a.childActivated {
			return empty, errChildUnconfigured
		}
		if !a.allows(action, b.Alias) || b.LocalClient != a.localAccessClientID {
			return empty, errForbidden
		}
		if !b.Enabled {
			if b.Reason == "target_disabled" {
				return empty, &apiError{403, "target_disabled", "Published target unavailable"}
			}
			return empty, errChildUnconfigured
		}
		if m.Binding.ID != "" && m.Binding != b.Pin {
			return empty, errChildUnconfigured
		}
		if found.Pin.ID != "" {
			return empty, errConflict
		}
		found = b
	}
	if found.Pin.ID == "" {
		return empty, errChildUnconfigured
	}
	return found, nil
}
