package gateway

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/lib/pq"
)

const (
	defaultTaskPageLimit = 50
	maxTaskPageLimit     = 200
)

type adminTaskPage struct {
	Tasks      []adminTask `json:"tasks"`
	NextCursor string      `json:"next_cursor,omitempty"`
}

type taskCursor struct {
	createdAt time.Time
	id        string
}

func encodeTaskCursor(t Task) string {
	return encodeCreatedCursor(t.CreatedAt, t.ID)
}

func encodeCreatedCursor(createdAt time.Time, id string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(createdAt.UTC().Format(time.RFC3339Nano) + "|" + id))
}

func decodeTaskCursor(raw string) (*taskCursor, error) {
	if len(raw) > 256 {
		return nil, invalid("Invalid task cursor")
	}
	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return nil, invalid("Invalid task cursor")
	}
	stamp, id, ok := strings.Cut(string(decoded), "|")
	createdAt, err := time.Parse(time.RFC3339Nano, stamp)
	if !ok || err != nil || !validID(id) {
		return nil, invalid("Invalid task cursor")
	}
	return &taskCursor{createdAt: createdAt, id: id}, nil
}

type adminTaskQuery struct {
	operationsTaskFilter
	providerID          string
	agentID             *string
	from, before        *time.Time
	status              string
	keyword             string
	canMatchQueueReason bool
	reasonCode          string
	queuedReason        bool
	limit               int
	position            *taskCursor
}

var adminQueueReasons = []string{
	reasonProjectConcurrency, reasonModelBudget, reasonNoNode, reasonModelNotReady, reasonCapacity, reasonAgentResourcesNotReady, errCostRoute.Code,
	reasonResourcePolicyHostNotReady,
}

func queryAgentID(query url.Values) (*string, error) {
	if !query.Has("agent_id") {
		return nil, nil
	}
	id := query.Get("agent_id")
	if id != "" && !validID(id) {
		return nil, invalid("Invalid agent_id")
	}
	return &id, nil
}

func queryTime(query url.Values, name string) (*time.Time, error) {
	if !query.Has(name) {
		return nil, nil
	}
	at, err := time.Parse(time.RFC3339Nano, query.Get(name))
	if err != nil {
		return nil, invalid("Invalid " + name)
	}
	at = at.UTC()
	if at.Year() < 1 || at.Year() > 9999 {
		return nil, invalid("Invalid " + name)
	}
	return &at, nil
}

func parseAdminTaskQuery(query url.Values) (opts adminTaskQuery, err error) {
	if opts.operationsTaskFilter, err = parseOperationsTaskFilter(query); err != nil {
		return opts, err
	}
	opts.providerID = query.Get("provider_id")
	if query.Has("provider_id") && !validID(opts.providerID) {
		return opts, invalid("Invalid provider_id")
	}
	if query.Get("view") == "statistics" && opts.executionKind == "" {
		opts.executionKind = "production"
	}
	if !query.Has("limit") && !query.Has("cursor") && !query.Has("status") && !query.Has("q") && !query.Has("reason_code") &&
		!query.Has("agent_id") && !query.Has("from") && !query.Has("before") && query.Get("view") != "statistics" &&
		!query.Has("workbench_workspace_id") && !query.Has("workbench_project_id") && opts.operationsTaskFilter == (operationsTaskFilter{}) && opts.providerID == "" {
		return opts, nil
	}
	if opts.agentID, err = queryAgentID(query); err != nil {
		return opts, err
	}
	if opts.from, err = queryTime(query, "from"); err != nil {
		return opts, err
	}
	if opts.before, err = queryTime(query, "before"); err != nil {
		return opts, err
	}
	if opts.from != nil && opts.before != nil && !opts.from.Before(*opts.before) {
		return opts, invalid("from must precede the end of the task interval")
	}
	opts.limit = defaultTaskPageLimit
	if query.Has("limit") {
		opts.limit, err = strconv.Atoi(query.Get("limit"))
		if err != nil || opts.limit < 1 || opts.limit > maxTaskPageLimit {
			return opts, invalid("Invalid task limit")
		}
	}
	if raw := query.Get("cursor"); raw != "" {
		opts.position, err = decodeTaskCursor(raw)
		if err != nil {
			return opts, err
		}
	}
	opts.status = query.Get("status")
	switch opts.status {
	case "", "queued", "running", "waiting_input", "cancelling", "succeeded", "failed", "cancelled":
	default:
		return opts, invalid("Invalid task status")
	}
	opts.reasonCode = query.Get("reason_code")
	opts.queuedReason = slices.Contains(adminQueueReasons, opts.reasonCode)
	if !opts.queuedReason {
		switch opts.reasonCode {
		case "", "cancelled", "policy_revoked", "lease_expired", "execution_failed", "input_required":
		default:
			return opts, invalid("Invalid task reason_code")
		}
	}
	keyword := query.Get("q")
	if !utf8.ValidString(keyword) || strings.ContainsRune(keyword, 0) {
		return opts, invalid("Invalid task search")
	}
	// Match JavaScript's trim and preserve dotted I's combining dot when lowercasing.
	keyword = strings.TrimFunc(keyword, func(r rune) bool {
		return (unicode.IsSpace(r) && r != '\u0085') || r == '\uFEFF'
	})
	opts.keyword = strings.ToLower(strings.ReplaceAll(keyword, "\u0130", "i\u0307"))
	if opts.keyword != "" && (opts.status == "" || opts.status == "queued") {
		for _, reason := range adminQueueReasons {
			if strings.Contains(reason, opts.keyword) {
				opts.canMatchQueueReason = true
				break
			}
		}
	}
	return opts, nil
}

// Pull only the public Task fields and the data needed to explain a queued task.
const adminTaskBaseSelect = `SELECT t.id,t.project_id,t.workspace_id,t.user_id,t.agent_id,t.capability,t.status,
	t.policy_version,t.created_at,t.updated_at,t.reason_code,a.id AS attempt_id,a.node_id,a.lease_version,a.expires_at,
	t.model_id,t.model_requests,COALESCE(t.agent_snapshot->>'model_route',''),
	CASE WHEN t.status='queued' THEN ARRAY(SELECT jsonb_array_elements_text(v.policy->'resource_pools')) END,
	gateway_agent_resource_metadata(t.agent_snapshot->'agent_resources') AS resource_metadata,
	CASE WHEN t.status='queued' THEN t.agent_snapshot->'agent_resource_policy' END AS resource_policy,
	CASE WHEN a.agent_resource_manifest_sha256 IS NOT NULL THEN a.claimed_at END AS resource_dispatched_at,
	a.agent_resource_load_receipt,a.worker_pool,a.worker_slot,a.worker_model,t.agent_snapshot->'external_models'` + taskOperationsColumns + `
	FROM gateway_tasks t
	LEFT JOIN gateway_policy_versions v ON t.status='queued' AND v.project_id=t.project_id AND v.version=t.policy_version
	LEFT JOIN gateway_attempts a ON a.id=t.attempt_id AND a.task_id=t.id` + taskOperationsJoins

func (op *operation) adminTaskSelect() string {
	return adminTaskBaseSelect + operationsDispatchJoins
}

func scanAdminTask(row scanner) (adminTaskRow, error) {
	var t adminTaskRow
	var attemptID, nodeID *string
	var version *int64
	var expiry, dispatchedAt *time.Time
	var resources, policy, loadReceipt, externalModels []byte
	var worker AttemptWorker
	var workbenchProject, workbenchWorkspace, targetType, targetID *string
	err := row.Scan(&t.ID, &t.ProjectID, &t.WorkspaceID, &t.UserID, &t.AgentID, &t.Capability, &t.Status,
		&t.PolicyVersion, &t.CreatedAt, &t.UpdatedAt, &t.ReasonCode, &attemptID, &nodeID, &version, &expiry,
		&t.ModelID, &t.ModelRequests, &t.ModelRoute, pq.Array(&t.ResourcePools), &resources, &policy, &dispatchedAt, &loadReceipt,
		&worker.WorkerPool, &worker.WorkerSlot, &worker.WorkerModel, &externalModels,
		&workbenchProject, &workbenchWorkspace, &targetType, &targetID, &t.EffectiveAgentID, &t.ExecutionKind, &t.PublicationRev,
		&t.WorkflowRunID, &t.WorkflowStep)
	if err != nil {
		return t, missing(err)
	}
	asUTC(&t.CreatedAt)
	asUTC(&t.UpdatedAt)
	if workbenchProject != nil && workbenchWorkspace != nil {
		t.WorkbenchScope = &workbenchScope{ProjectID: *workbenchProject, WorkspaceID: *workbenchWorkspace}
	}
	if targetType != nil && targetID != nil {
		t.Target = &operationsTarget{Type: *targetType, ID: *targetID}
	}
	if attemptID != nil {
		t.Attempt = &AttemptLease{ID: *attemptID, NodeID: *nodeID, LeaseVersion: *version, ExpiresAt: expiry.UTC(), AttemptWorker: &worker}
		if dispatchedAt != nil {
			delivery, err := agentResourceDeliveryView(*attemptID, *nodeID, *dispatchedAt, loadReceipt)
			if err != nil {
				return t, err
			}
			t.AgentResourceDelivery = &delivery
		}
	}
	if externalModels != nil {
		if err := json.Unmarshal(externalModels, &t.externalModels); err != nil {
			return t, err
		}
	}
	if resources != nil {
		if err := json.Unmarshal(resources, &t.agentResources); err != nil {
			return t, err
		}
	}
	if policy != nil {
		if err := json.Unmarshal(policy, &t.resourcePolicy); err != nil {
			return t, err
		}
	}
	return t, nil
}

type adminTaskViews map[string]*schedulingProject

func (views adminTaskViews) taskView(op *operation, t adminTaskRow) (adminTask, error) {
	if op.authorize(Scope{t.ProjectID, t.WorkspaceID}, RolePlatformAdmin, RoleProjectAdmin) != nil {
		t.UserID = ""
	}
	if t.Status != "queued" {
		return adminTask{Task: t.Task, taskOperations: t.taskOperations}, nil
	}
	view := views[t.ProjectID]
	if view == nil {
		project, err := op.project(t.WorkspaceID, t.ProjectID)
		if err != nil {
			return adminTask{}, err
		}
		view = &schedulingProject{project: project}
		views[t.ProjectID] = view
	}
	task, err := view.taskView(op, t.taskState)
	return adminTask{Task: task, taskOperations: t.taskOperations}, err
}

func getAdminTask(op *operation) (reply, error) {
	query, err := url.ParseQuery(op.request.URL.RawQuery)
	if err != nil {
		return reply{}, invalid("Invalid task query")
	}
	scope, err := op.operationsReadScope(query, workbenchSettingsRead)
	if err != nil {
		return reply{}, err
	}
	id := op.request.PathValue("id")
	if !validID(id) {
		return reply{}, errNotFound
	}
	args := []any{id, scope.ProjectID, scope.WorkspaceID}
	allowed := op.reportScopeFilter("t.project_id", "t.workspace_id", &args)
	t, err := scanAdminTask(op.row(op.adminTaskSelect()+` WHERE t.id=$1 AND ($2='' OR t.project_id=$2)
		AND ($3='' OR t.workspace_id=$3) AND `+allowed, args...))
	if err != nil {
		return reply{}, err
	}
	view, err := make(adminTaskViews).taskView(op, t)
	return respond(200, view), err
}

func listTasks(op *operation) (reply, error) {
	query, err := url.ParseQuery(op.request.URL.RawQuery)
	if err != nil {
		return reply{}, invalid("Invalid task query")
	}
	statisticsView := query.Get("view") == "statistics"
	action := workbenchSettingsRead
	if statisticsView {
		action = workbenchStatistics
		op.workbenchAccess = workbenchWorkspaceRoute(workbenchStatistics, RoleOperator)
		op.workbenchGrants, err = op.workbenchLegacyGrants(op.workbenchAccess, "")
		if err != nil {
			return reply{}, err
		}
		// Match the grants used for the aggregate, including for actors with a broader operator grant.
		op.gate = adminCostRead
		if len(op.adminGrants("")) == 0 && !op.hasWorkbenchRouteAction() {
			return reply{}, errForbidden
		}
	}
	scope, err := op.operationsReadScope(query, action)
	if err != nil {
		return reply{}, err
	}
	if statisticsView {
		if err := op.requireExistingScope(scope); err != nil {
			return reply{}, err
		}
	}
	opts, err := parseAdminTaskQuery(query)
	if err != nil {
		return reply{}, err
	}
	if opts.limit == 0 && len(op.adminGrants("", RolePlatformAdmin, RoleProjectAdmin)) == 0 {
		opts.limit = defaultTaskPageLimit
	}
	page := adminTaskPage{Tasks: make([]adminTask, 0, opts.limit)}
	views := make(adminTaskViews)
	batchSize := 0 // An omitted page size keeps the original v1 list behavior.
	if opts.limit != 0 {
		batchSize = opts.limit + 1
		if opts.canMatchQueueReason || opts.queuedReason {
			batchSize = max(batchSize, defaultTaskPageLimit+1)
		}
	}
	for {
		batch, err := op.adminTaskCandidates(scope, opts, batchSize)
		if err != nil {
			return reply{}, err
		}
		for _, candidate := range batch {
			task, err := views.taskView(op, candidate)
			if err != nil {
				return reply{}, err
			}
			if opts.reasonCode != "" && task.ReasonCode != opts.reasonCode {
				continue
			}
			if opts.canMatchQueueReason && task.Status == "queued" && !matchesAdminTask(task, opts.keyword) {
				continue
			}
			if opts.limit != 0 && len(page.Tasks) == opts.limit {
				page.NextCursor = encodeTaskCursor(page.Tasks[len(page.Tasks)-1].Task)
				return op.adminTaskPageReply(page)
			}
			page.Tasks = append(page.Tasks, task)
		}
		if batchSize == 0 || len(batch) < batchSize {
			return op.adminTaskPageReply(page)
		}
		last := batch[len(batch)-1]
		opts.position = &taskCursor{createdAt: last.CreatedAt, id: last.ID}
	}
}

func (op *operation) adminTaskPageReply(page adminTaskPage) (reply, error) {
	if len(page.Tasks) == 0 {
		return respond(200, page), nil
	}
	taskIDs := make([]string, len(page.Tasks))
	for i, task := range page.Tasks {
		taskIDs[i] = task.ID
	}
	// Read only the authorized page. Aggregate the leases and the ledger
	// separately because each lease can have multiple model route receipts.
	rows, err := op.rows(`SELECT page.ordinal,da.provider_id,CASE WHEN a.id IS NOT NULL THEN `+attemptModelID+` END,
		timing.duration_ms,token_usage.input_tokens,token_usage.output_tokens
		FROM unnest($1::text[]) WITH ORDINALITY AS page(task_id,ordinal)
		JOIN gateway_tasks t ON t.id=page.task_id
		LEFT JOIN gateway_attempts a ON a.id=t.attempt_id AND a.task_id=t.id`+operationsDispatchJoins+`
		CROSS JOIN LATERAL (SELECT `+attemptConfiguration+` AS snapshot) attempt
		CROSS JOIN LATERAL (
			SELECT CASE WHEN count(*)=count(elapsed) AND min(elapsed)>=interval '0'
				THEN floor(extract(epoch FROM sum(elapsed))*1000)::bigint END AS duration_ms
			FROM (
				SELECT COALESCE(prior.reclaimed_at,CASE
					WHEN prior.id=a.id AND t.status IN ('running','cancelling')
					THEN least($2::timestamptz,prior.expires_at) END)-prior.claimed_at AS elapsed
				FROM gateway_attempts prior WHERE prior.task_id=t.id
			) attempts
		) timing
		CROSS JOIN LATERAL (
			SELECT sum(l.input_tokens)::text AS input_tokens,sum(l.output_tokens)::text AS output_tokens
			FROM gateway_attempts prior JOIN gateway_model_ledger l ON l.attempt_id=prior.id
			WHERE prior.task_id=t.id AND l.project_id=t.project_id AND l.state<>'released'
		) token_usage`, pq.Array(taskIDs), op.now)
	if err != nil {
		return reply{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var position int
		var s taskExecutionSummary
		if err := rows.Scan(&position, &s.ProviderID, &s.ModelID, &s.DurationMS, &s.InputTokens, &s.OutputTokens); err != nil {
			return reply{}, err
		}
		page.Tasks[position-1].ExecutionSummary = &s
	}
	if err := rows.Err(); err != nil {
		return reply{}, err
	}
	return respond(200, page), nil
}

func (op *operation) adminTaskCandidates(scope Scope, opts adminTaskQuery, limit int) ([]adminTaskRow, error) {
	const orderAndLimit = ` ORDER BY created_at DESC,id ASC LIMIT NULLIF($5::integer, 0)`
	// Queued reason codes are computed from current quotas and nodes. Include those candidates only if a live reason could match.
	filtered := op.adminTaskSelect() + ` WHERE ($1='' OR t.project_id=$1) AND ($2='' OR t.status=$2)
		AND ($6='' OR t.workspace_id=$6)
		AND ($7='' OR (t.status='queued' AND $8) OR (t.status<>'queued' AND t.reason_code=$7))
		AND ($3='' OR ($4 AND t.status='queued')
			OR strpos(lower(t.id COLLATE "C"), $3)>0
			OR strpos(lower(t.capability COLLATE "C"), $3)>0
			OR strpos(lower(t.workspace_id COLLATE "C"), $3)>0
			OR strpos(lower(t.project_id COLLATE "C"), $3)>0
			OR strpos(lower((` + taskTargetID + `) COLLATE "C"), $3)>0
			OR strpos(lower((` + taskEffectiveAgent + `) COLLATE "C"), $3)>0
			OR strpos(lower(a.node_id COLLATE "C"), $3)>0
			OR (t.status<>'queued' AND strpos(lower(t.reason_code COLLATE "C"), $3)>0))`
	args := []any{scope.ProjectID, opts.status, opts.keyword, opts.canMatchQueueReason, limit, scope.WorkspaceID,
		opts.reasonCode, opts.queuedReason}
	var cursorFilter string
	if cursor := opts.position; cursor != nil {
		// Use separate index ranges so a page can seek past earlier IDs at the same timestamp.
		args = append(args, cursor.createdAt, cursor.id)
		cursorFilter = " AND t.created_at=$9 AND t.id>$10"
	}
	filtered += " AND " + op.reportScopeFilter("t.project_id", "t.workspace_id", &args)
	for _, f := range []struct{ expr, value string }{
		{taskTargetType, opts.targetType}, {taskTargetID, opts.targetID},
		{taskExecutionKind, opts.executionKind}, {taskEffectiveAgent, opts.effectiveAgentID}, {"da.provider_id", opts.providerID},
	} {
		if f.value != "" {
			args = append(args, f.value)
			filtered += fmt.Sprintf(" AND (%s)=$%d", f.expr, len(args))
		}
	}
	if opts.agentID != nil {
		args = append(args, *opts.agentID)
		filtered += fmt.Sprintf(" AND "+taskOriginalAgent+"=$%d", len(args))
	}
	if opts.from != nil {
		args = append(args, *opts.from)
		filtered += fmt.Sprintf(" AND t.created_at >= $%d", len(args))
	}
	if opts.before != nil {
		args = append(args, *opts.before)
		filtered += fmt.Sprintf(" AND t.created_at < $%d", len(args))
	}
	query := filtered + orderAndLimit
	if cursorFilter != "" {
		sameTime := filtered + cursorFilter + orderAndLimit
		older := filtered + ` AND t.created_at<$9` + orderAndLimit
		query = `SELECT * FROM ((` + sameTime + `) UNION ALL (` + older + `)) AS page` + orderAndLimit
	}
	rows, err := op.rows(query, args...)
	if err != nil {
		return nil, err
	}
	return collect(rows, scanAdminTask)
}

func matchesAdminTask(task adminTask, keyword string) bool {
	values := []string{task.ID, task.Capability, task.WorkspaceID, task.ProjectID, task.ReasonCode}
	if task.Target != nil {
		values = append(values, task.Target.ID)
	}
	if task.EffectiveAgentID != nil {
		values = append(values, *task.EffectiveAgentID)
	}
	if task.Attempt != nil {
		values = append(values, task.Attempt.NodeID)
	}
	for _, value := range values {
		if strings.Contains(strings.ToLower(value), keyword) {
			return true
		}
	}
	return false
}
