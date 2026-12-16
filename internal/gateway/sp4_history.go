package gateway

// resolveSubprojectConsumer already locked the current grant and applied the
// key's action and target limits. For reads only, match the immutable source
// and the service principal belonging to each task's own local mapping.
// Old clients are disabled at transfer and must never authorize new work.
const childTaskFrom = ` FROM gateway_tasks t
 JOIN gateway_publications p ON (p.workspace_id,p.project_id,p.id)=(t.workspace_id,t.project_id,t.publication_id)
 JOIN gateway_subproject_mappings m ON (m.workspace_id,m.project_id,m.epoch,m.consumer_id)=
 (t.workspace_id,t.project_id,t.subproject_epoch,t.consumer_id)
 JOIN gateway_consumers source ON (source.workspace_id,source.project_id,source.id,source.access_client_id)=
 (m.source_workspace_id,t.parent_project_id,t.source_consumer_id,m.access_client_id)
 JOIN gateway_principals original ON (original.workspace_id,original.project_id,original.consumer_id,original.id)=
 (t.workspace_id,t.project_id,t.consumer_id,t.principal_id)
 WHERE t.source_workspace_id=$1 AND t.project_id=$2 AND t.source_consumer_id=$3 AND t.source_lineage_id=$4
 AND ($5='' OR p.alias=$5) AND m.source_workspace_id=$1
 AND original.kind='service' AND original.issuer='subproject' AND original.subject=t.source_consumer_id`

func (p principal) taskQuery(alias, action string) (string, []any) {
	if p.parentProjectID == "" || action != "read" {
		return protocolTaskFrom, protocolArgs(p, alias)
	}
	return childTaskFrom, []any{p.sourceWorkspaceID, p.ProjectID, p.sourceConsumerID, p.keyLineageID, alias}
}

// Return a read-only copy so a subsequent resume, cancel or tool call cannot
// inherit the principal of a closed ownership interval.
func (op *operation) taskReader(p principal, alias, id string) (principal, error) {
	if p.parentProjectID == "" {
		return p, nil
	}
	var target string
	from, args := p.taskQuery(alias, "read")
	err := op.row("SELECT t.workspace_id,t.consumer_id,t.principal_id,t.subproject_epoch,m.local_access_client_id,p.alias"+from+" AND t.id=$6", append(args, id)...).Scan(&p.WorkspaceID, &p.consumerID, &p.principalID, &p.subprojectEpoch, &p.localAccessClientID, &target)
	if err != nil {
		return principal{}, missing(err)
	}
	if !p.allows("read", target) {
		return principal{}, errNotFound
	}
	p.UserID, p.Actor.ID = p.principalID, p.consumerID
	p.consumerActions = []string{"read"}
	return p, nil
}
