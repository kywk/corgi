package gateway

import "time"

const workbenchCostEntries = `WITH scoped_tasks AS (
	SELECT id,project_id,workspace_id,agent_id,model_id,agent_snapshot,created_at,attempt_id,status FROM gateway_tasks
` + costEntries

const workbenchCounts = workbenchCostEntries + `
SELECT id AS project_id,'' AS workspace_id,'legacy_projects' AS kind,1::bigint FROM gateway_projects
UNION ALL SELECT project_id,id,'workspace_pairs',1 FROM gateway_workspaces
UNION ALL SELECT project_id,'','legacy_keys',count(*) FROM gateway_keys GROUP BY 1
UNION ALL SELECT project_id,'','policy_versions',count(*) FROM gateway_policy_versions GROUP BY 1
UNION ALL SELECT project_id,'','model_price_versions',count(*) FROM gateway_model_prices GROUP BY 1
UNION ALL SELECT COALESCE(r.project_id,''),'','resource_versions',count(*)
	FROM gateway_agent_resource_versions v JOIN gateway_agent_resources r ON r.id=v.resource_id GROUP BY 1
UNION ALL SELECT project_id,workspace_id,'release_revisions',count(*) FROM gateway_release_revisions GROUP BY 1,2
UNION ALL SELECT project_id,workspace_id,'assignments',count(*) FROM gateway_workspace_agents GROUP BY 1,2
UNION ALL SELECT project_id,workspace_id,'tasks',count(*) FROM gateway_tasks GROUP BY 1,2
UNION ALL SELECT t.project_id,t.workspace_id,'attempts',count(*)
	FROM gateway_attempts a JOIN gateway_tasks t ON t.id=a.task_id GROUP BY 1,2
UNION ALL SELECT project_id,workspace_id,'resource_leases',count(*) FROM gateway_resource_leases GROUP BY 1,2
UNION ALL SELECT project_id,workspace_id,'task_fees',count(*) FROM entries WHERE source='task_fee' GROUP BY 1,2
UNION ALL SELECT project_id,workspace_id,'model_receipts',count(*)
	FROM entries WHERE source IN ('managed_model','legacy_model') GROUP BY 1,2
UNION ALL SELECT project_id,workspace_id,'audit_events',count(*) FROM gateway_audit GROUP BY 1,2`

func (op *operation) readWorkbenchCounts(getScope func(Scope) *WorkbenchScopeReconciliation) error {
	rows, err := op.rows(workbenchCounts)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var legacy Scope
		var kind string
		var count int64
		if err := rows.Scan(&legacy.ProjectID, &legacy.WorkspaceID, &kind, &count); err != nil {
			return err
		}
		s := getScope(legacy)
		s.Before.Counts[kind] = count
		if s.Mapping == nil {
			s.Retained.Counts[kind] = count
		} else {
			s.Projected.Counts[kind] = count
		}
	}
	return rows.Err()
}

const workbenchBalances = workbenchCostEntries + `
SELECT project_id,workspace_id,currency,
	CASE WHEN source='task_fee' THEN date_trunc('month',at AT TIME ZONE 'UTC') AT TIME ZONE 'UTC' ELSE period_start END,
	CASE WHEN source='task_fee' THEN (date_trunc('month',at AT TIME ZONE 'UTC')+interval '1 month') AT TIME ZONE 'UTC' ELSE period_end END,
	sum(task_fee)::text,sum(estimate)::text,sum(hold)::text,
	(sum(hold) FILTER (WHERE state='reserved'))::text,
	(sum(hold) FILTER (WHERE state='pending'))::text,
	count(*) FILTER (WHERE state IN ('reserved','started','pending'))
FROM entries WHERE source<>'external'
GROUP BY 1,2,3,4,5 ORDER BY 1,2,3,4,5`

func (op *operation) readWorkbenchBalances(getScope func(Scope) *WorkbenchScopeReconciliation) error {
	rows, err := op.rows(workbenchBalances)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var legacy Scope
		var b WorkbenchBalance
		if err := rows.Scan(&legacy.ProjectID, &legacy.WorkspaceID, &b.Currency,
			&b.PeriodStart, &b.PeriodEnd, &b.TaskFeeMinor, &b.EstimatedCostMicros, &b.HeldMicros,
			&b.ReservedHeldMicros, &b.PendingHeldMicros, &b.PendingModelReceipts); err != nil {
			return err
		}
		if b.PeriodStart != nil {
			asUTC(b.PeriodStart)
			asUTC(b.PeriodEnd)
		}
		s := getScope(legacy)
		s.Before.Balances = append(s.Before.Balances, b)
		if s.Mapping == nil {
			s.Retained.Balances = append(s.Retained.Balances, b)
		} else {
			s.Projected.Balances = append(s.Projected.Balances, b)
		}
	}
	return rows.Err()
}

const workbenchKeyGrants = `WITH members AS (
	SELECT DISTINCT k.id,k.project_id,COALESCE(member.id,'') AS workspace_id
	FROM gateway_keys k LEFT JOIN LATERAL unnest(k.workspace_ids) AS member(id) ON true
	WHERE k.role='project' AND k.revoked_at IS NULL AND (k.expires_at IS NULL OR k.expires_at>$1)
)
SELECT k.id,k.project_id,k.workspace_id, m.project_id IS NOT NULL,
	COALESCE(s.project_id,''),COALESCE(s.workspace_id,'')
FROM members k LEFT JOIN gateway_workbench_scope_mappings m
	ON m.legacy_project_id=k.project_id AND m.legacy_workspace_id=k.workspace_id
LEFT JOIN gateway_workbench_consumer_key_sources s
	ON s.key_id=k.id AND s.legacy_project_id=k.project_id AND s.legacy_workspace_id=k.workspace_id
ORDER BY k.id,k.workspace_id`

func (op *operation) readWorkbenchGrants(getScope func(Scope) *WorkbenchScopeReconciliation, report *WorkbenchBackfillReport, asOf time.Time) error {
	rows, err := op.rows(workbenchKeyGrants, asOf)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var legacy Scope
		var grant WorkbenchKeyGrant
		var hasMapping bool
		if err := rows.Scan(&grant.SourceKeyID, &legacy.ProjectID, &legacy.WorkspaceID, &hasMapping,
			&grant.Scope.ProjectID, &grant.Scope.WorkspaceID); err != nil {
			return err
		}
		if !hasMapping {
			report.Exceptions = append(report.Exceptions, WorkbenchBackfillException{
				Reason: "key_retained_in_v1", LegacyScope: legacy, SourceKeyID: grant.SourceKeyID,
			})
		}
		if legacy.WorkspaceID == "" {
			continue
		}
		s := getScope(legacy)
		s.Before.Counts["key_grants"]++
		if grant.Scope.ProjectID == "" {
			s.Retained.Counts["key_grants"]++
		} else {
			s.Projected.Counts["key_grants"]++
			report.KeyGrants = append(report.KeyGrants, grant)
		}
	}
	return rows.Err()
}
