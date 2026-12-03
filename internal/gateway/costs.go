package gateway

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

func (g *Gateway) costRoutes() {
	g.route("GET /v1/admin/costs", adminCostRead, "", listCosts, workbenchWorkspaceRoute(workbenchCostRead, RoleProjectAdmin))
	g.route("POST /v1/admin/projects/{project_id}/models/{model_id}/prices", RolePlatformAdmin, "model.price", createModelPrice)
	g.route("PUT /v1/admin/projects/{project_id}/cost-budgets/{currency}", RolePlatformAdmin, "cost.budget", putCostBudget, workbenchProjectRoute(workbenchBudgetWrite, RoleProjectAdmin))
	g.route("POST /v1/admin/projects/{project_id}/cost-reconciliations", RolePlatformAdmin, "model.reconcile", reconcileProjectModel)
}

type costEntry struct {
	Source           string     `json:"source"`
	At               time.Time  `json:"at"`
	AtBasis          string     `json:"at_basis"`
	ProjectID        string     `json:"project_id"`
	WorkspaceID      string     `json:"workspace_id"`
	AgentID          string     `json:"agent_id,omitempty"`
	TaskID           string     `json:"task_id"`
	AttemptID        string     `json:"attempt_id,omitempty"`
	RequestID        string     `json:"request_id,omitempty"`
	RouteAttempt     *int       `json:"route_attempt,omitempty"`
	RouteKey         string     `json:"route_key,omitempty"`
	ModelRoute       string     `json:"model_route,omitempty"`
	ModelID          string     `json:"model_id,omitempty"`
	ModelVersion     *int64     `json:"model_version,omitempty"`
	AgentRevision    *int64     `json:"agent_revision,omitempty"`
	AssignmentRev    *int64     `json:"assignment_revision,omitempty"`
	PriceVersion     *int64     `json:"price_version,omitempty"`
	PriceEffectiveAt *time.Time `json:"price_effective_at,omitempty"`
	PeriodStart      *time.Time `json:"period_start,omitempty"`
	PeriodEnd        *time.Time `json:"period_end,omitempty"`
	State            string     `json:"state"`
	Outcome          string     `json:"outcome,omitempty"`
	ReasonCode       string     `json:"reason_code"`
	Currency         *string    `json:"currency"`
	TaskFee          *string    `json:"task_fee_minor"`
	InputTokens      *string    `json:"input_tokens"`
	OutputTokens     *string    `json:"output_tokens"`
	EstimatedCost    *string    `json:"estimated_cost_micros"`
	Hold             *string    `json:"held_micros"`
}

type costTotal struct {
	Currency        *string `json:"currency"`
	TaskFees        *string `json:"successful_task_fees_minor"`
	InputTokens     *string `json:"input_tokens"`
	OutputTokens    *string `json:"output_tokens"`
	EstimatedCost   *string `json:"estimated_cost_micros"`
	Hold            *string `json:"held_micros"`
	Unresolved      int64   `json:"unresolved_model_attempts"`
	IncompleteUsage int64   `json:"incomplete_usage_attempts"`
	External        int64   `json:"external_attempts"`
}

const costTotalFields = `currency,sum(task_fee)::text,sum(input_tokens)::text,sum(output_tokens)::text,
	sum(estimate)::text,sum(hold)::text,count(*) FILTER (WHERE state IN ('reserved','started','pending')),
	count(*) FILTER (WHERE source IN ('managed_model','legacy_model') AND state<>'released'
		AND (input_tokens IS NULL OR output_tokens IS NULL)),count(*) FILTER (WHERE source='external')`

func (v *costTotal) scanTargets() []any {
	return []any{&v.Currency, &v.TaskFees, &v.InputTokens, &v.OutputTokens, &v.EstimatedCost, &v.Hold,
		&v.Unresolved, &v.IncompleteUsage, &v.External}
}

type budgetAlert struct {
	costBudget
	ProjectID   string    `json:"project_id"`
	Currency    string    `json:"currency"`
	PeriodStart time.Time `json:"period_start"`
	PeriodEnd   time.Time `json:"period_end"`
	Estimated   string    `json:"estimated_cost_micros"`
	Hold        string    `json:"held_micros"`
	Status      string    `json:"status"`
}

type costPage struct {
	WorkbenchScope *workbenchScope `json:"workbench_scope,omitempty"`
	Entries        []costEntry     `json:"entries"`
	Totals         []costTotal     `json:"totals"`
	Budgets        []budgetAlert   `json:"budgets"`
	From           time.Time       `json:"from"`
	Before         time.Time       `json:"before"`
	NextOffset     *int            `json:"next_offset,omitempty"`
}

// The accounting row set contains only metadata. Legacy receipts are joined
// by identity and keep their unknown cost and usage, regardless of cache expiry.
const costEntries = `
), entries AS (
	SELECT 'task_fee' AS source,c.charged_at AS at,'charged' AS at_basis,
		t.project_id,t.workspace_id,t.agent_id,t.id AS task_id,'' AS attempt_id,'' AS request_id,
		NULL::integer AS route_attempt,'' AS route_key,'' AS model_route,'' AS model_id,NULL::bigint AS model_version,
		(t.agent_snapshot->>'agent_revision')::bigint AS agent_revision,
		(t.agent_snapshot->>'assignment_revision')::bigint AS assignment_revision,
		NULL::bigint AS price_version,NULL::timestamptz AS price_effective_at,
		NULL::timestamptz AS period_start,NULL::timestamptz AS period_end,
		'settled' AS state,'succeeded' AS outcome,'charged' AS reason_code,c.currency,c.amount_minor AS task_fee,
		NULL::bigint AS input_tokens,NULL::bigint AS output_tokens,NULL::bigint AS estimate,NULL::bigint AS hold
	FROM scoped_tasks t JOIN gateway_task_charges c ON c.task_id=t.id
	UNION ALL
	SELECT 'managed_model',l.reserved_at,'reserved',t.project_id,t.workspace_id,t.agent_id,t.id,a.id,l.request_id,
		l.route_attempt,l.route_key,l.model_route,l.model_id,l.model_version,NULL,NULL,
		(l.price_snapshot->>'version')::bigint,(l.price_snapshot->>'effective_at')::timestamptz,l.period_start,l.period_end,
		l.state,COALESCE(l.outcome,''),l.reason_code,l.currency,NULL,l.input_tokens,l.output_tokens,l.estimated_cost_micros,
		CASE WHEN l.state IN ('reserved','started','pending') THEN l.reserved_cost_micros END
	FROM scoped_tasks t JOIN gateway_attempts a ON a.task_id=t.id JOIN gateway_model_ledger l ON l.attempt_id=a.id
	UNION ALL
	SELECT 'legacy_model',COALESCE(a.claimed_at,t.created_at),CASE WHEN a.claimed_at IS NULL THEN 'task_created' ELSE 'attempt_claimed' END,
		t.project_id,t.workspace_id,t.agent_id,t.id,a.id,m.request_id,NULL,'',a.model_route,t.model_id,NULLIF(a.model_version,0),
		NULL,NULL,NULL,NULL,NULL,NULL,
		CASE WHEN m.status IN ('pending','reserved','unknown') THEN 'pending' ELSE 'settled' END,
		m.status,'legacy_receipt',NULL,NULL,NULL,NULL,NULL,NULL
	FROM scoped_tasks t JOIN gateway_attempts a ON a.task_id=t.id JOIN gateway_model_calls m ON m.attempt_id=a.id
	WHERE NOT EXISTS (SELECT 1 FROM gateway_model_ledger l WHERE l.attempt_id=a.id AND l.request_id=m.request_id)
	UNION ALL
	SELECT 'external',COALESCE(a.claimed_at,t.created_at),CASE WHEN a.claimed_at IS NULL THEN 'task_created' ELSE 'attempt_claimed' END,
		t.project_id,t.workspace_id,t.agent_id,t.id,a.id,'',NULL,'',a.model_route,'',NULL,NULL,NULL,NULL,NULL,NULL,NULL,
		'unknown','unknown','external_usage_unobservable',NULL,NULL,NULL,NULL,NULL,NULL
	FROM scoped_tasks t JOIN gateway_attempts a ON a.task_id=t.id WHERE a.model_route='external'
)`

const costRows = costEntries + `, filtered AS (
	SELECT * FROM entries WHERE ($3='' OR currency=$3 OR ($3='unknown' AND currency IS NULL))
		AND at >= $5 AND at < $6 AND ($8='' OR source=$8) AND ($9='' OR at_basis=$9)
)`

type costQuery struct {
	scope                             Scope
	agentID                           *string
	taskID, currency, source, atBasis string
	from, before                      time.Time
}

func (op *operation) costQuery(filters costQuery) (string, []any) {
	args := []any{filters.scope.ProjectID, filters.scope.WorkspaceID, filters.currency, filters.taskID,
		filters.from, filters.before, filters.agentID, filters.source, filters.atBasis}
	allowed := op.reportScopeFilter("t.project_id", "t.workspace_id", &args)
	return `WITH scoped_tasks AS NOT MATERIALIZED (
		SELECT t.id,t.project_id,t.workspace_id,t.agent_id,t.model_id,t.agent_snapshot,t.created_at FROM gateway_tasks t
		WHERE ($1='' OR t.project_id=$1) AND ($2='' OR t.workspace_id=$2) AND ($4='' OR t.id=$4)
			AND ($7::text IS NULL OR t.agent_id=$7) AND ` + allowed + costRows, args
}

func scanCostEntry(row scanner) (costEntry, error) {
	var e costEntry
	err := row.Scan(&e.Source, &e.At, &e.AtBasis, &e.ProjectID, &e.WorkspaceID, &e.AgentID,
		&e.TaskID, &e.AttemptID, &e.RequestID, &e.RouteAttempt, &e.RouteKey, &e.ModelRoute, &e.ModelID, &e.ModelVersion,
		&e.AgentRevision, &e.AssignmentRev, &e.PriceVersion, &e.PriceEffectiveAt, &e.PeriodStart, &e.PeriodEnd,
		&e.State, &e.Outcome, &e.ReasonCode, &e.Currency, &e.TaskFee, &e.InputTokens, &e.OutputTokens, &e.EstimatedCost, &e.Hold)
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
	currency, taskID := query.Get("currency"), query.Get("task_id")
	if currency != "" && currency != "unknown" && !agentCurrency.MatchString(currency) || taskID != "" && !validID(taskID) {
		return reply{}, invalid("Invalid currency or task_id")
	}
	source, atBasis := query.Get("source"), query.Get("at_basis")
	switch source {
	case "", "task_fee", "managed_model", "legacy_model", "external":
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
	out := costPage{Before: op.now.Add(time.Microsecond), WorkbenchScope: op.workbenchReportScope}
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
	cte, args := op.costQuery(costQuery{scope: scope, agentID: agentID, taskID: taskID, currency: currency,
		source: source, atBasis: atBasis, from: out.From, before: out.Before})
	pageArgs := append(append([]any{}, args...), limit+1, offset)
	rows, err := op.rows(cte+` SELECT source,at,at_basis,project_id,workspace_id,agent_id,task_id,attempt_id,request_id,route_attempt,
		route_key,model_route,model_id,model_version,agent_revision,assignment_revision,price_version,price_effective_at,
		period_start,period_end,state,outcome,reason_code,currency,task_fee::text,input_tokens::text,output_tokens::text,estimate::text,hold::text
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
	rows, err = op.rows(cte+` SELECT `+costTotalFields+` FROM filtered GROUP BY currency ORDER BY currency NULLS LAST`, args...)
	if err != nil {
		return reply{}, err
	}
	out.Totals, err = collect(rows, func(row scanner) (costTotal, error) {
		var v costTotal
		err := row.Scan(v.scanTargets()...)
		return v, err
	})
	if err != nil {
		return reply{}, err
	}
	out.Budgets, err = op.costBudgetAlerts(scope, currency)
	return respond(http.StatusOK, out), err
}

func (op *operation) costBudgetAlerts(scope Scope, currency string) ([]budgetAlert, error) {
	if scope.WorkspaceID != "" || op.workbenchReportScope != nil {
		return []budgetAlert{}, nil
	}
	args := []any{op.now, scope.ProjectID, currency}
	// A Project-wide alert is visible only to grants covering the whole Project.
	allowed := op.scopeFilter("b.project_id", "''", &args)
	rows, err := op.rows(`SELECT b.project_id,b.currency,b.period,b.mode,b.warning_micros,b.limit_micros,w.start,e.finish,
		v.estimate::text,v.hold::text,
		CASE WHEN v.estimate+v.hold >= b.limit_micros
			THEN CASE WHEN b.mode='hard' THEN 'hard_limit_reached' ELSE 'shadow_limit_reached' END
			WHEN v.estimate+v.hold >= b.warning_micros THEN 'warning' ELSE 'normal' END
		FROM gateway_cost_budgets b
		CROSS JOIN LATERAL (SELECT date_trunc(b.period,$1::timestamptz AT TIME ZONE 'UTC') AT TIME ZONE 'UTC' AS start) w
		CROSS JOIN LATERAL (SELECT ((w.start AT TIME ZONE 'UTC') + CASE b.period
			WHEN 'day' THEN interval '1 day' ELSE interval '1 month' END) AT TIME ZONE 'UTC' AS finish) e
		CROSS JOIN LATERAL (SELECT COALESCE(sum(l.estimated_cost_micros),0) AS estimate,
			COALESCE(sum(l.reserved_cost_micros) FILTER (WHERE l.estimated_cost_micros IS NULL),0) AS hold
			FROM gateway_model_ledger l WHERE l.project_id=b.project_id AND l.currency=b.currency
				AND l.state<>'released' AND l.reserved_at>=w.start AND l.reserved_at<e.finish) v
		WHERE ($2='' OR b.project_id=$2) AND ($3='' OR b.currency=$3) AND `+allowed+`
		ORDER BY b.project_id,b.currency`, args...)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (budgetAlert, error) {
		var b budgetAlert
		err := row.Scan(&b.ProjectID, &b.Currency, &b.Period, &b.Mode, &b.Warning, &b.Limit,
			&b.PeriodStart, &b.PeriodEnd, &b.Estimated, &b.Hold, &b.Status)
		asUTC(&b.PeriodStart)
		asUTC(&b.PeriodEnd)
		return b, err
	})
}

func reconcileProjectModel(op *operation) (reply, error) {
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
	project := op.request.PathValue("project_id")
	a, err := scanAttempt(op.row(attemptSelect+` WHERE id=$1 AND EXISTS
		(SELECT 1 FROM gateway_tasks t WHERE t.id=gateway_attempts.task_id AND t.project_id=$2)`, body.AttemptID, project))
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
