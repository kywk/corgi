package gateway

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

func (g *Gateway) costRoutes() {
	g.route("GET /v1/admin/costs", workbenchCostRead, "", listCosts)
	g.route("PUT /v1/admin/workspaces/{workspace_id}/projects/{project_id}/cost-budgets/{currency}", workbenchBudgetWrite, "cost.budget", putCostBudget)
	g.route("POST /v1/admin/workspaces/{workspace_id}/projects/{project_id}/cost-reconciliations", workbenchBudgetWrite, "model.reconcile", reconcileProjectModel)
	g.route("POST /v1/admin/workspaces/{workspace_id}/projects/{project_id}/remote-cost-reconciliations", workbenchBudgetWrite, "remote.reconcile", reconcileRemoteUsage)
	const taskBudgets = "/v1/admin/workspaces/{workspace_id}/task-budgets"
	g.route("GET "+taskBudgets, workbenchCostRead, "", getTaskBudget)
	g.route("PUT "+taskBudgets, workbenchBudgetWrite, "task_budget.update", putTaskBudget)
	g.keyCostAlertRoutes()
}

type costEntry struct {
	Source           string            `json:"source"`
	At               time.Time         `json:"at"`
	AtBasis          string            `json:"at_basis"`
	ProjectID        string            `json:"project_id"`
	WorkspaceID      string            `json:"workspace_id"`
	KeyID            *string           `json:"key_id"`
	KeyLineageID     *string           `json:"key_lineage_id"`
	AgentID          string            `json:"agent_id,omitempty"`
	Target           *operationsTarget `json:"target"`
	EffectiveAgentID *string           `json:"effective_agent_id"`
	ProviderID       *string           `json:"provider_id"`
	ProviderModelID  *string           `json:"provider_model_id"`
	ExecutionKind    string            `json:"execution_kind"`
	TaskID           string            `json:"task_id"`
	AttemptID        string            `json:"attempt_id,omitempty"`
	RequestID        string            `json:"request_id,omitempty"`
	RouteAttempt     *int              `json:"route_attempt,omitempty"`
	RouteKey         string            `json:"route_key,omitempty"`
	ModelRoute       string            `json:"model_route,omitempty"`
	ModelID          string            `json:"model_id,omitempty"`
	ModelVersion     *int64            `json:"model_version,omitempty"`
	AgentRevision    *int64            `json:"agent_revision,omitempty"`
	AssignmentRev    *int64            `json:"assignment_revision,omitempty"`
	PriceVersion     *int64            `json:"price_version,omitempty"`
	PriceEffectiveAt *time.Time        `json:"price_effective_at,omitempty"`
	InputRate        *string           `json:"input_micros_per_token"`
	OutputRate       *string           `json:"output_micros_per_token"`
	PeriodStart      *time.Time        `json:"period_start,omitempty"`
	PeriodEnd        *time.Time        `json:"period_end,omitempty"`
	State            string            `json:"state"`
	Outcome          string            `json:"outcome,omitempty"`
	ReasonCode       string            `json:"reason_code"`
	Currency         *string           `json:"currency"`
	TaskFee          *string           `json:"task_fee_minor"`
	InputTokens      *string           `json:"input_tokens"`
	OutputTokens     *string           `json:"output_tokens"`
	EstimatedCost    *string           `json:"estimated_cost_micros"`
	Hold             *string           `json:"held_micros"`

	ConsumerID          *string           `json:"consumer_id,omitempty"`
	PrincipalID         *string           `json:"principal_id,omitempty"`
	PublicationID       *string           `json:"publication_id,omitempty"`
	PublicationRevision *int64            `json:"publication_revision,omitempty"`
	Remote              *remoteCostDetail `json:"remote,omitempty"`
}

type remoteCostDetail struct {
	PriceMinor     string  `json:"price_minor"`
	UsageCount     *string `json:"usage_count"`
	UsageSource    string  `json:"usage_source"`
	Reconciliation string  `json:"reconciliation_state"`
}

type costTotal struct {
	RemotePending int64 `json:"pending_remote_attempts,omitempty"`
	// The outer pointer is set only for grouped results, including the null group.
	KeyLineageID    **string `json:"key_lineage_id,omitempty"`
	Currency        *string  `json:"currency"`
	TaskFees        *string  `json:"successful_task_fees_minor"`
	InputTokens     *string  `json:"input_tokens"`
	OutputTokens    *string  `json:"output_tokens"`
	EstimatedCost   *string  `json:"estimated_cost_micros"`
	Hold            *string  `json:"held_micros"`
	Unresolved      int64    `json:"unresolved_model_attempts"`
	IncompleteUsage int64    `json:"incomplete_usage_attempts"`
	External        int64    `json:"external_attempts"`
}

const costTotalFields = `currency,sum(task_fee)::text,sum(input_tokens)::text,sum(output_tokens)::text,
	sum(estimate)::text,sum(hold)::text,count(*) FILTER (WHERE source='managed_model' AND state IN ('reserved','started','pending')),
	count(*) FILTER (WHERE source='managed_model' AND state<>'released'
		AND (input_tokens IS NULL OR output_tokens IS NULL)),count(*) FILTER (WHERE source='external'),
	count(*) FILTER (WHERE source='remote' AND remote_reconciliation='pending')`

func (v *costTotal) scanTargets() []any {
	return []any{&v.Currency, &v.TaskFees, &v.InputTokens, &v.OutputTokens, &v.EstimatedCost, &v.Hold,
		&v.Unresolved, &v.IncompleteUsage, &v.External, &v.RemotePending}
}

type budgetAlert struct {
	costBudget
	WorkspaceID string    `json:"workspace_id"`
	ProjectID   string    `json:"project_id"`
	Currency    string    `json:"currency"`
	PeriodStart time.Time `json:"period_start"`
	PeriodEnd   time.Time `json:"period_end"`
	Estimated   string    `json:"estimated_cost_micros"`
	Hold        string    `json:"held_micros"`
	Status      string    `json:"status"`
}

type costPage struct {
	Entries        []costEntry      `json:"entries"`
	Totals         []costTotal      `json:"totals"`
	ByPriceVersion []costPriceTotal `json:"by_price_version"`
	Budgets        []budgetAlert    `json:"budgets"`
	From           time.Time        `json:"from"`
	Before         time.Time        `json:"before"`
	NextOffset     *int             `json:"next_offset,omitempty"`
}

// A Provider model's price version can be used in more than one Project.
type costPriceTotal struct {
	WorkspaceID  string    `json:"workspace_id"`
	ProjectID    string    `json:"project_id"`
	ProviderID   string    `json:"provider_id"`
	ModelID      string    `json:"model_id"`
	ModelRoute   string    `json:"model_route"`
	RouteKey     string    `json:"route_key"`
	PriceVersion int64     `json:"price_version"`
	PeriodStart  time.Time `json:"period_start"`
	PeriodEnd    time.Time `json:"period_end"`
	EntryCount   int64     `json:"entry_count"`
	costTotal
}

const costPriceDimensions = `workspace_id,project_id,provider_id,model_id,model_route,route_key,price_version,period_start,period_end`

func (p *costPriceTotal) scanTargets() []any {
	return append([]any{&p.WorkspaceID, &p.ProjectID, &p.ProviderID, &p.ModelID, &p.ModelRoute, &p.RouteKey, &p.PriceVersion,
		&p.PeriodStart, &p.PeriodEnd, &p.EntryCount}, p.costTotal.scanTargets()...)
}

// The accounting row set contains only metadata.
const costEntries = `
), entries AS (
	SELECT 'task_fee' AS source,c.charged_at AS at,'charged' AS at_basis,
		t.project_id,t.workspace_id,t.agent_id,t.id AS task_id,COALESCE(a.id,'') AS attempt_id,'' AS request_id,
		NULL::integer AS route_attempt,'' AS route_key,'' AS model_route,'' AS provider_id,'' AS model_id,NULL::bigint AS model_version,
		(t.agent_snapshot->>'agent_revision')::bigint AS agent_revision,
		(t.agent_snapshot->>'assignment_revision')::bigint AS assignment_revision,
		NULL::bigint AS price_version,NULL::timestamptz AS price_effective_at,
		NULL::text AS input_rate,NULL::text AS output_rate,
		NULL::timestamptz AS period_start,NULL::timestamptz AS period_end,
		'settled' AS state,'succeeded' AS outcome,'charged' AS reason_code,c.currency,c.amount_minor AS task_fee,
		NULL::bigint AS input_tokens,NULL::bigint AS output_tokens,NULL::bigint AS estimate,NULL::bigint AS hold,
		c.key_id,c.key_lineage_id,NULL::text AS remote_price,NULL::text AS remote_usage,
		'' AS remote_source,'' AS remote_reconciliation
	FROM scoped_tasks t JOIN gateway_task_charges c ON c.task_id=t.id
	LEFT JOIN gateway_attempts a ON a.id=t.attempt_id AND a.task_id=t.id AND t.status='succeeded'
	UNION ALL
	SELECT 'managed_model',l.reserved_at,'reserved',t.project_id,t.workspace_id,t.agent_id,t.id,a.id,l.request_id,
		l.route_attempt,l.route_key,l.model_route,l.provider_id,l.model_id,l.model_version,
		(t.agent_snapshot->>'agent_revision')::bigint,(t.agent_snapshot->>'assignment_revision')::bigint,
		(l.price_snapshot->>'version')::bigint,(l.price_snapshot->>'effective_at')::timestamptz,
		l.price_snapshot->>'input_micros_per_token',l.price_snapshot->>'output_micros_per_token',l.period_start,l.period_end,
		l.state,COALESCE(l.outcome,''),l.reason_code,l.currency,NULL,l.input_tokens,l.output_tokens,l.estimated_cost_micros,
		CASE WHEN l.state IN ('reserved','started','pending') THEN l.reserved_cost_micros END,l.key_id,l.key_lineage_id,NULL,NULL,'',''
	FROM scoped_tasks t JOIN gateway_attempts a ON a.task_id=t.id AND a.kind='managed'
	JOIN gateway_model_ledger l ON l.attempt_id=a.id AND l.workspace_id=t.workspace_id AND l.project_id=t.project_id
	UNION ALL
	SELECT 'remote',c.reserved_at,'reserved',t.project_id,t.workspace_id,c.agent_id,t.id,coalesce(c.attempt_id,''),coalesce(r.dispatch_id,''),
		NULL,'','','','',NULL,c.remote_revision,m.assignment_revision,NULL,NULL,NULL,NULL,c.period_start,c.period_end,
		c.state,coalesce(r.delivery_state,''),CASE WHEN r.delivery_state='unknown' THEN 'remote_unknown'
			WHEN c.state<>'reserved' AND r.reconciliation_state='pending' THEN 'remote_usage_unknown' ELSE '' END,
		c.currency,NULL,NULL,NULL,CASE WHEN c.state='settled' AND c.currency IS NOT NULL THEN c.amount_micros END,
		CASE WHEN c.state='reserved' AND c.currency IS NOT NULL THEN c.amount_micros END,t.key_id,t.key_lineage_id,
		c.amount_minor::text,r.usage_count::text,coalesce(r.usage_source,'unknown'),coalesce(r.reconciliation_state,'none')
	FROM scoped_tasks t JOIN gateway_remote_costs c ON c.task_id=t.id
	JOIN gateway_publication_members m ON (m.workspace_id,m.project_id,m.publication_id,m.revision,m.agent_id)=
		(t.workspace_id,t.project_id,t.publication_id,t.publication_revision,c.agent_id)
	LEFT JOIN gateway_remote_attempts r ON r.attempt_id=c.attempt_id
	UNION ALL
	SELECT 'external',COALESCE(a.claimed_at,t.created_at),CASE WHEN a.claimed_at IS NULL THEN 'task_created' ELSE 'attempt_claimed' END,
		t.project_id,t.workspace_id,t.agent_id,t.id,a.id,'',NULL,'',a.model_route,'','',NULLIF(a.model_version,0),NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL,
		'unknown','unknown','external_usage_unobservable',NULL,NULL,NULL,NULL,NULL,NULL,a.key_id,a.key_lineage_id,NULL,NULL,'',''
	FROM scoped_tasks t JOIN gateway_attempts a ON a.task_id=t.id WHERE a.model_route='external'
)`

type costQuery struct {
	scope   Scope
	agentID *string
	operationsTaskFilter
	taskID, currency, source, atBasis          string
	attemptID, requestID, routeKey, providerID string
	keyLineageID                               string
	priceVersion                               *int64
	routeAttempt                               *int
	from, before                               time.Time
}

func (op *operation) costScopeFilter(args *[]any, workspaceColumn, projectColumn string) string {
	allowed := op.scopeFilter(workbenchCostRead, args, workspaceColumn, projectColumn)
	if op.gate == workbenchStatistics {
		allowed += " AND " + op.scopeFilter(workbenchStatistics, args, workspaceColumn, projectColumn)
	}
	return allowed
}

func (op *operation) costQuery(filters costQuery) (string, []any) {
	args := []any{filters.scope.ProjectID, filters.scope.WorkspaceID, filters.currency, filters.taskID,
		filters.from, filters.before, filters.agentID, filters.source, filters.atBasis,
		filters.attemptID, filters.requestID, filters.routeAttempt, filters.routeKey, filters.priceVersion,
		filters.targetType, filters.targetID, filters.executionKind, filters.effectiveAgentID, filters.providerID,
		filters.keyLineageID}
	allowed := op.costScopeFilter(&args, "t.workspace_id", "t.project_id")
	return `WITH scoped_tasks AS NOT MATERIALIZED (
		SELECT t.id,t.project_id,t.workspace_id,t.agent_id,t.model_id,t.agent_snapshot,t.created_at,t.attempt_id,t.status,
			coalesce(t.source_key_id,t.key_id) AS key_id,coalesce(t.source_lineage_id,t.key_lineage_id) AS key_lineage_id,
            t.consumer_id,t.principal_id,t.publication_id,t.publication_revision FROM gateway_tasks t
		WHERE ($1='' OR t.project_id=$1) AND ($2='' OR t.workspace_id=$2) AND ($4='' OR t.id=$4)
		AND ` + allowed + costEntries + `, attributed AS (
		SELECT e.*,t.consumer_id,t.principal_id,t.publication_id,t.publication_revision,
			CASE WHEN pub.group_id IS NOT NULL THEN 'group' ELSE ` + taskTargetType + ` END AS target_type,
			coalesce(pub.group_id,` + taskTargetID + `) AS target_id,
			` + taskExecutionKind + ` AS execution_kind,CASE WHEN e.source='remote' THEN CASE WHEN a.id IS NOT NULL THEN e.agent_id END ELSE ` + taskEffectiveAgent + ` END AS effective_agent_id,
			` + taskOriginalAgent + ` AS submitted_agent_id,
			e.model_id AS billed_model_id,
			COALESCE(NULLIF(e.provider_id,''), da.provider_id) AS resolved_provider_id,
			COALESCE(NULLIF(e.model_id,''), da.provider_model_id) AS resolved_provider_model_id,
			(da.agent_snapshot->>'agent_revision')::bigint AS effective_agent_revision,
			(da.agent_snapshot->>'assignment_revision')::bigint AS effective_assignment_revision
		FROM entries e JOIN scoped_tasks t ON t.id=e.task_id
		LEFT JOIN gateway_attempts a ON a.task_id=t.id AND a.id=e.attempt_id
		LEFT JOIN gateway_publication_revisions pub ON (pub.workspace_id,pub.project_id,pub.publication_id,pub.revision)=
			(t.workspace_id,t.project_id,t.publication_id,t.publication_revision)
		` + operationsDispatchJoins + `
		WHERE ($3='' OR e.currency=$3 OR ($3='unknown' AND e.currency IS NULL))
			AND e.at >= $5 AND e.at < $6 AND ($7::text IS NULL OR ` + taskOriginalAgent + `=$7)
			AND ($8='' OR e.source=$8) AND ($9='' OR e.at_basis=$9)
			AND ($10='' OR e.attempt_id=$10) AND ($11='' OR e.request_id=$11)
			AND ($12::integer IS NULL OR e.route_attempt=$12) AND ($13='' OR e.route_key=$13)
			AND ($14::bigint IS NULL OR e.price_version=$14)
			AND ($20='' OR e.key_lineage_id=$20)
	), filtered AS (
		SELECT * FROM attributed WHERE ($15='' OR target_type=$15) AND ($16='' OR target_id=$16)
		AND ($17='' OR execution_kind=$17) AND ($18='' OR effective_agent_id=$18) AND ($19='' OR resolved_provider_id=$19)
	)`, args
}

func scanCostEntry(row scanner) (costEntry, error) {
	var e costEntry
	var targetType, targetID, price *string
	var remote remoteCostDetail
	err := row.Scan(&e.Source, &e.At, &e.AtBasis, &e.ProjectID, &e.WorkspaceID, &e.AgentID,
		&e.TaskID, &e.AttemptID, &e.RequestID, &e.RouteAttempt, &e.RouteKey, &e.ModelRoute, &e.ModelID, &e.ModelVersion,
		&e.AgentRevision, &e.AssignmentRev, &e.PriceVersion, &e.PriceEffectiveAt, &e.PeriodStart, &e.PeriodEnd,
		&e.State, &e.Outcome, &e.ReasonCode, &e.Currency, &e.TaskFee, &e.InputTokens, &e.OutputTokens, &e.EstimatedCost, &e.Hold,
		&targetType, &targetID, &e.EffectiveAgentID, &e.ProviderID,
		&e.ProviderModelID, &e.ExecutionKind, &e.InputRate, &e.OutputRate, &e.KeyID, &e.KeyLineageID,
		&e.ConsumerID, &e.PrincipalID, &e.PublicationID, &e.PublicationRevision, &price, &remote.UsageCount, &remote.UsageSource, &remote.Reconciliation)
	if price != nil {
		remote.PriceMinor = *price
		e.Remote = &remote
	}
	if targetType != nil && targetID != nil {
		e.Target = &operationsTarget{Type: *targetType, ID: *targetID}
	}
	asUTC(&e.At)
	for _, at := range []*time.Time{e.PriceEffectiveAt, e.PeriodStart, e.PeriodEnd} {
		if at != nil {
			asUTC(at)
		}
	}
	return e, err
}

func listCosts(op *operation) (reply, error) {
	query, err := url.ParseQuery(op.request.URL.RawQuery)
	if err != nil {
		return reply{}, invalid("Invalid cost query")
	}
	scope, err := op.reportScope(query, workbenchCostRead)
	if err != nil {
		return reply{}, err
	}
	agentID, err := queryAgentID(query)
	if err != nil {
		return reply{}, err
	}
	dispatch, err := parseOperationsTaskFilter(query)
	if err != nil {
		return reply{}, err
	}
	if dispatch.executionKind == "" {
		dispatch.executionKind = "production"
	}
	currency, taskID := query.Get("currency"), query.Get("task_id")
	if currency != "" && currency != "unknown" && !agentCurrency.MatchString(currency) || taskID != "" && !validID(taskID) {
		return reply{}, invalid("Invalid currency or task_id")
	}
	filters := costQuery{scope: scope, agentID: agentID, taskID: taskID, currency: currency, operationsTaskFilter: dispatch}
	filters.keyLineageID = query.Get("key_lineage_id")
	if filters.keyLineageID != "" && !validID(filters.keyLineageID) {
		return reply{}, invalid("Invalid key_lineage_id")
	}
	groupBy := query.Get("group_by")
	if groupBy != "" && groupBy != "key_lineage" {
		return reply{}, invalid("Invalid cost group_by")
	}
	filters.attemptID, filters.requestID, filters.routeKey = query.Get("attempt_id"), query.Get("request_id"), query.Get("route_key")
	filters.providerID = query.Get("provider_id")
	for _, id := range []string{filters.attemptID, filters.requestID, filters.routeKey, filters.providerID} {
		if id != "" && !validID(id) {
			return reply{}, invalid("Invalid cost receipt or provider identifier")
		}
	}
	if query.Has("route_attempt") {
		version, err := strconv.ParseInt(query.Get("route_attempt"), 10, 32)
		if err != nil || version < 1 {
			return reply{}, invalid("Invalid route_attempt")
		}
		value := int(version)
		filters.routeAttempt = &value
	}
	if query.Has("price_version") {
		version, err := strconv.ParseInt(query.Get("price_version"), 10, 64)
		if err != nil || version < 1 {
			return reply{}, invalid("Invalid price_version")
		}
		filters.priceVersion = &version
	}
	source, atBasis := query.Get("source"), query.Get("at_basis")
	switch source {
	case "", "task_fee", "managed_model", "external", "remote":
	default:
		return reply{}, invalid("Invalid cost source")
	}
	switch atBasis {
	case "", "charged", "reserved", "attempt_claimed", "task_created":
	default:
		return reply{}, invalid("Invalid cost at_basis")
	}
	limit, offset := 50, 0
	if value := query.Get("limit"); value != "" {
		limit, err = strconv.Atoi(value)
		if err != nil || limit < 1 || limit > 200 {
			return reply{}, invalid("Invalid limit")
		}
	}
	if value := query.Get("offset"); value != "" {
		offset, err = strconv.Atoi(value)
		if err != nil || offset < 0 || offset > 1_000_000_000 {
			return reply{}, invalid("Invalid offset")
		}
	}
	out := costPage{Before: op.now.Add(time.Microsecond)}
	if value := query.Get("before"); value != "" {
		out.Before, err = time.Parse(time.RFC3339Nano, value)
		if err != nil {
			return reply{}, invalid("Invalid before")
		}
	}
	out.From, _ = (costBudget{}).window(out.Before.Add(-time.Microsecond))
	if value := query.Get("from"); value != "" {
		out.From, err = time.Parse(time.RFC3339Nano, value)
		if err != nil {
			return reply{}, invalid("Invalid from")
		}
	}
	if !out.From.Before(out.Before) {
		return reply{}, invalid("from must be before the end of the cost interval")
	}
	asUTC(&out.From)
	asUTC(&out.Before)
	filters.source, filters.atBasis, filters.from, filters.before = source, atBasis, out.From, out.Before
	cte, args := op.costQuery(filters)
	pageArgs := append(append([]any{}, args...), limit+1, offset)
	rows, err := op.rows(cte+` SELECT source,at,at_basis,project_id,workspace_id,submitted_agent_id,task_id,attempt_id,request_id,route_attempt,
		route_key,model_route,billed_model_id,model_version,COALESCE(effective_agent_revision,agent_revision),
		COALESCE(effective_assignment_revision,assignment_revision),price_version,price_effective_at,
		period_start,period_end,state,outcome,reason_code,currency,task_fee::text,input_tokens::text,output_tokens::text,estimate::text,hold::text,
		target_type,target_id,effective_agent_id,resolved_provider_id,resolved_provider_model_id,execution_kind,
		input_rate,output_rate,key_id,key_lineage_id,consumer_id,principal_id,publication_id,publication_revision,
		remote_price,remote_usage,remote_source,remote_reconciliation
		FROM filtered ORDER BY at DESC,task_id,source,attempt_id,request_id,route_attempt`+
		fmt.Sprintf(" LIMIT $%d OFFSET $%d", len(args)+1, len(args)+2), pageArgs...)
	if err != nil {
		return reply{}, err
	}
	out.Entries, err = collect(rows, scanCostEntry)
	if err != nil {
		return reply{}, err
	}
	if len(out.Entries) > limit {
		next := offset + limit
		out.NextOffset, out.Entries = &next, out.Entries[:limit]
	}
	out.Totals, err = op.costTotals(cte, args, groupBy == "key_lineage")
	if err != nil {
		return reply{}, err
	}
	out.ByPriceVersion, err = op.costPriceTotals(cte, args)
	if err != nil {
		return reply{}, err
	}
	out.Budgets, err = op.costBudgetAlerts(scope, currency)
	return respond(http.StatusOK, out), err
}

func (op *operation) costTotals(cte string, args []any, groupByLineage bool) ([]costTotal, error) {
	fields, group, order := costTotalFields, "currency", "currency NULLS LAST"
	if groupByLineage {
		fields += ",key_lineage_id"
		group += ",key_lineage_id"
		order = "key_lineage_id NULLS LAST," + order
	}
	rows, err := op.rows(cte+" SELECT "+fields+" FROM filtered GROUP BY "+group+" ORDER BY "+order, args...)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (costTotal, error) {
		var total costTotal
		targets := total.scanTargets()
		if groupByLineage {
			var lineageID *string
			total.KeyLineageID = &lineageID
			targets = append(targets, &lineageID)
		}
		err := row.Scan(targets...)
		return total, err
	})
}

func (op *operation) costPriceTotals(cte string, args []any) ([]costPriceTotal, error) {
	rows, err := op.rows(cte+` SELECT `+costPriceDimensions+`,count(*),`+costTotalFields+` FROM filtered
		WHERE price_version IS NOT NULL GROUP BY `+costPriceDimensions+`,currency
		ORDER BY currency,`+costPriceDimensions, args...)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (costPriceTotal, error) {
		var price costPriceTotal
		err := row.Scan(price.scanTargets()...)
		asUTC(&price.PeriodStart)
		asUTC(&price.PeriodEnd)
		return price, err
	})
}

func (op *operation) costBudgetAlerts(scope Scope, currency string) ([]budgetAlert, error) {
	args := []any{op.now, scope.WorkspaceID, scope.ProjectID, currency}
	allowed := op.costScopeFilter(&args, "b.workspace_id", "b.project_id")
	rows, err := op.rows(`SELECT b.workspace_id,b.project_id,b.currency,b.version,b.period,b.mode,b.warning_micros,b.limit_micros,w.start,e.finish,
		v.estimate::text,v.hold::text,
		CASE WHEN v.estimate+v.hold >= b.limit_micros
			THEN CASE WHEN b.mode='hard' THEN 'hard_limit_reached' ELSE 'shadow_limit_reached' END
			WHEN v.estimate+v.hold >= b.warning_micros THEN 'warning' ELSE 'normal' END
		FROM gateway_cost_budgets b
		CROSS JOIN LATERAL (SELECT date_trunc(b.period,$1::timestamptz AT TIME ZONE 'UTC') AT TIME ZONE 'UTC' AS start) w
		CROSS JOIN LATERAL (SELECT ((w.start AT TIME ZONE 'UTC') + CASE b.period
			WHEN 'day' THEN interval '1 day' ELSE interval '1 month' END) AT TIME ZONE 'UTC' AS finish) e
		CROSS JOIN LATERAL (SELECT COALESCE(sum(l.estimated_micros),0) AS estimate,COALESCE(sum(l.held_micros),0) AS hold
			FROM gateway_cost_budget_exposure l
			WHERE l.workspace_id=b.workspace_id AND l.project_id=b.project_id AND l.currency=b.currency
				AND l.reserved_at>=w.start AND l.reserved_at<e.finish) v
		WHERE ($2='' OR b.workspace_id=$2) AND ($3='' OR b.project_id=$3) AND ($4='' OR b.currency=$4) AND `+allowed+`
		ORDER BY b.workspace_id,b.project_id,b.currency`, args...)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (budgetAlert, error) {
		var b budgetAlert
		err := row.Scan(&b.WorkspaceID, &b.ProjectID, &b.Currency, &b.Version, &b.Period, &b.Mode, &b.Warning, &b.Limit,
			&b.PeriodStart, &b.PeriodEnd, &b.Estimated, &b.Hold, &b.Status)
		asUTC(&b.PeriodStart)
		asUTC(&b.PeriodEnd)
		return b, err
	})
}

func reconcileProjectModel(op *operation) (reply, error) {
	project, err := op.pathProject(workbenchBudgetWrite)
	if err != nil {
		return reply{}, err
	}
	if err := project.checkWritable(); err != nil {
		return reply{}, err
	}
	var body struct {
		AttemptID    string `json:"attempt_id"`
		RequestID    string `json:"request_id"`
		RouteAttempt int    `json:"route_attempt"`
		RouteKey     string `json:"route_key"`
		modelObservation
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	key := modelRouteAttempt{RequestID: body.RequestID, Sequence: body.RouteAttempt, RouteKey: body.RouteKey}
	if !validID(body.AttemptID) || !key.valid() {
		return reply{}, invalid("Invalid route attempt identity")
	}
	a, err := scanAttempt(op.row(attemptSelect+` WHERE kind='managed' AND id=$1 AND EXISTS
		(SELECT 1 FROM gateway_tasks t WHERE t.id=gateway_attempts.task_id AND t.workspace_id=$2 AND t.project_id=$3)`,
		body.AttemptID, project.WorkspaceID, project.ID))
	if err != nil {
		return reply{}, err
	}
	t, err := op.task(a.TaskID)
	if err != nil {
		return reply{}, err
	}
	op.setTaskScope(t)
	op.event.AttemptID, op.event.NodeID, op.event.RequestID, op.event.ModelRoute = a.ID, a.NodeID, body.RequestID, a.ModelRoute
	entry, err := op.reconcileManagedModel(a.ID, key, body.modelObservation, nil, "", true)
	if err != nil {
		return reply{}, err
	}
	op.event.Outcome, op.event.ReasonCode = entry.Outcome, entry.Reason
	return respond(http.StatusOK, map[string]string{
		"status": entry.Outcome, "ledger_state": entry.State, "reason_code": entry.Reason,
	}), nil
}
