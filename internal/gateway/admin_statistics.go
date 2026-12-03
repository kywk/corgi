package gateway

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

const (
	statisticsDay       = 24 * time.Hour
	statisticsMaxPeriod = 90 * statisticsDay
)

type statisticsWindow struct {
	From   time.Time `json:"from"`
	Before time.Time `json:"before"`
}

type statisticsQuery struct {
	Scope operationsScope
	operationsTaskFilter
	AgentID                 *string
	Currency                string
	ProviderID              string
	Current, Previous       statisticsWindow
	AgentLimit, AgentOffset int
}

type adminStatistics struct {
	Scope           Scope               `json:"scope"`
	WorkbenchScope  *Scope              `json:"workbench_scope,omitempty"`
	AgentID         *string             `json:"agent_id,omitempty"`
	Currency        string              `json:"currency,omitempty"`
	TimeZone        string              `json:"time_zone"`
	ObservedAt      time.Time           `json:"observed_at"`
	AvailableGroups []string            `json:"available_groupings"`
	Current         statisticsPeriod    `json:"current"`
	Previous        statisticsPeriod    `json:"previous"`
	ByDay           []statisticsTaskDay `json:"by_day"`
	ByAgent         []statisticsAgent   `json:"by_agent"`
	NextAgentOffset *int                `json:"next_agent_offset,omitempty"`
	Budgets         []budgetAlert       `json:"budgets"`
	ByPriceVersion  statisticsPrices    `json:"by_price_version"`
}

type statisticsPrices struct {
	Current  []costPriceTotal `json:"current"`
	Previous []costPriceTotal `json:"previous"`
}

type statisticsPeriod struct {
	statisticsWindow
	Tasks        statisticsTasks        `json:"tasks"`
	Costs        []statisticsCost       `json:"costs"`
	Availability statisticsAvailability `json:"availability"`
}

type statisticsAvailability struct {
	Tasks     string `json:"tasks"`
	FirstWait string `json:"first_wait"`
	Costs     string `json:"costs"`
}

type statisticsTasks struct {
	TaskCount        int64               `json:"task_count"`
	Succeeded        int64               `json:"succeeded"`
	Failed           int64               `json:"failed"`
	Cancelled        int64               `json:"cancelled"`
	Running          int64               `json:"running"`
	Queued           int64               `json:"queued"`
	WaitingInput     int64               `json:"waiting_input"`
	Cancelling       int64               `json:"cancelling"`
	SuccessRate      *float64            `json:"success_rate"`
	ActiveWorkspaces int64               `json:"active_workspaces"`
	FirstWait        statisticsFirstWait `json:"first_wait"`
	OldestQueuedMS   *int64              `json:"oldest_queued_ms"`
}

type statisticsFirstWait struct {
	P95MS              *int64 `json:"p95_ms"`
	SampleCount        int64  `json:"sample_count"`
	MissingSampleCount int64  `json:"missing_sample_count"`
}

type statisticsTaskDay struct {
	Day string `json:"day"`
	statisticsWindow
	TaskCount int64 `json:"task_count"`
}

type statisticsAgent struct {
	AgentID *string         `json:"agent_id"`
	Tasks   statisticsTasks `json:"tasks"`
}

type statisticsCost struct {
	Source     string `json:"source"`
	AtBasis    string `json:"at_basis"`
	EntryCount int64  `json:"entry_count"`
	costTotal
}

func parseStatisticsQuery(query url.Values, now time.Time) (out statisticsQuery, err error) {
	out.operationsTaskFilter, err = parseOperationsTaskFilter(query)
	if err != nil {
		return out, err
	}
	if out.executionKind == "" {
		out.executionKind = "production"
	}
	out.ProviderID = query.Get("provider_id")
	if query.Has("provider_id") && !validID(out.ProviderID) {
		return out, invalid("Invalid provider_id")
	}
	out.AgentID, err = queryAgentID(query)
	if err != nil {
		return out, err
	}
	out.Currency = query.Get("currency")
	if out.Currency != "" && out.Currency != "unknown" && !agentCurrency.MatchString(out.Currency) {
		return out, invalid("Invalid currency")
	}
	from, err := queryTime(query, "from")
	if err != nil {
		return out, err
	}
	before, err := queryTime(query, "before")
	if err != nil {
		return out, err
	}
	if (from == nil) != (before == nil) {
		return out, invalid("from and before must be supplied together")
	}
	if from == nil {
		end := now.UTC().Truncate(statisticsDay)
		out.Current = statisticsWindow{From: end.Add(-7 * statisticsDay), Before: end}
	} else {
		out.Current = statisticsWindow{From: *from, Before: *before}
	}
	span := out.Current.Before.Sub(out.Current.From)
	out.Previous = statisticsWindow{From: out.Current.From.Add(-span), Before: out.Current.From}
	if span <= 0 || span > statisticsMaxPeriod || out.Current.Before.After(now) || out.Previous.From.Year() < 1 ||
		out.Current.From.Nanosecond()%1000 != 0 || out.Current.Before.Nanosecond()%1000 != 0 {
		return out, invalid("Invalid statistics period (maximum 90 days, ending by observation time, using microsecond precision)")
	}
	out.AgentLimit = 50
	if query.Has("agent_limit") {
		out.AgentLimit, err = strconv.Atoi(query.Get("agent_limit"))
		if err != nil || out.AgentLimit < 1 || out.AgentLimit > 200 {
			return out, invalid("Invalid agent_limit")
		}
	}
	if query.Has("agent_offset") {
		out.AgentOffset, err = strconv.Atoi(query.Get("agent_offset"))
		if err != nil || out.AgentOffset < 0 || out.AgentOffset > 1_000_000_000 {
			return out, invalid("Invalid agent_offset")
		}
	}
	return out, nil
}

func (g *Gateway) getAdminStatistics(r *http.Request) (reply, error) {
	return g.readAdminSnapshot(r, adminCostRead, getAdminStatistics)
}

func getAdminStatistics(op *operation) (reply, error) {
	query, err := eventQueryValues(op.request.URL.RawQuery, "project_id", "workspace_id", "workbench_project_id", "workbench_workspace_id",
		"agent_id", "currency", "from", "before", "agent_limit", "agent_offset",
		"target_type", "target_id", "effective_agent_id", "execution_kind", "provider_id")
	if err != nil {
		return reply{}, err
	}
	filters, err := parseStatisticsQuery(query, op.now)
	if err != nil {
		return reply{}, err
	}
	filters.Scope, err = op.queryOperationsScope(query)
	if err != nil {
		return reply{}, err
	}
	if err := op.requireExistingScope(filters.Scope.Scope); err != nil {
		return reply{}, err
	}
	out, err := op.readAdminStatistics(filters)
	return respond(http.StatusOK, out), err
}

func (op *operation) readAdminStatistics(filters statisticsQuery) (adminStatistics, error) {
	out := adminStatistics{
		Scope: filters.Scope.Scope, WorkbenchScope: filters.Scope.workbench,
		AgentID: filters.AgentID, Currency: filters.Currency, TimeZone: "UTC", ObservedAt: op.now,
		AvailableGroups: []string{"day", "agent"},
		Current:         statisticsPeriod{statisticsWindow: filters.Current, Costs: []statisticsCost{}},
		Previous:        statisticsPeriod{statisticsWindow: filters.Previous, Costs: []statisticsCost{}},
	}
	if err := op.loadStatisticsTasks(filters, &out); err != nil {
		return out, err
	}
	var err error
	out.ByDay, err = op.statisticsDays(filters)
	if err != nil {
		return out, err
	}
	if err := op.loadStatisticsCosts(filters, &out); err != nil {
		return out, err
	}
	if err := op.loadStatisticsPrices(filters, &out); err != nil {
		return out, err
	}
	out.Current.setAvailability()
	out.Previous.setAvailability()
	out.Budgets, err = op.operationsBudgetAlerts(filters.Scope, filters.Currency)
	return out, err
}

func (p *statisticsPeriod) setAvailability() {
	a := &p.Availability
	a.Tasks = "available"
	if p.Tasks.TaskCount == 0 {
		a.Tasks = "empty"
	}
	wait := p.Tasks.FirstWait
	switch {
	case wait.SampleCount == 0 && wait.MissingSampleCount == 0:
		a.FirstWait = "empty"
	case wait.SampleCount == 0:
		a.FirstWait = "unavailable"
	case wait.MissingSampleCount > 0:
		a.FirstWait = "partial"
	default:
		a.FirstWait = "available"
	}
	a.Costs = "empty"
	for _, cost := range p.Costs {
		if cost.Currency == nil || cost.Unresolved > 0 || cost.IncompleteUsage > 0 {
			a.Costs = "partial"
			return
		}
		a.Costs = "available"
	}
}

const statisticsTaskFilter = `($1='' OR t.project_id=$1) AND ($2='' OR t.workspace_id=$2)
	AND ($3::text IS NULL OR ` + taskOriginalAgent + `=$3)`

func (op *operation) statisticsDispatchFilter(q statisticsQuery, args *[]any) string {
	allowed := op.operationsScopeFilter(q.Scope, "t.project_id", "t.workspace_id", args)
	for _, f := range []struct{ expr, value string }{
		{taskTargetType, q.targetType}, {taskTargetID, q.targetID}, {taskExecutionKind, q.executionKind},
		{taskEffectiveAgent, q.effectiveAgentID}, {"da.provider_id", q.ProviderID},
	} {
		if f.value != "" {
			*args = append(*args, f.value)
			allowed += fmt.Sprintf(" AND (%s)=$%d", f.expr, len(*args))
		}
	}
	return allowed
}

func (op *operation) statisticsTaskQuery(q statisticsQuery) (string, []any) {
	args := []any{q.Scope.ProjectID, q.Scope.WorkspaceID, q.AgentID, q.Previous.From, q.Current.From, q.Current.Before,
		op.now, q.AgentLimit + 1, q.AgentOffset}
	allowed := op.statisticsDispatchFilter(q, &args)
	workspace := "t.project_id,t.workspace_id"
	if q.Scope.workbench != nil {
		workspace = "'' AS project_id,'' AS workspace_id"
	}
	return `WITH samples AS (
		SELECT t.created_at >= $5 AS is_current,
			(CASE WHEN t.created_at >= $5 THEN NULLIF(` + taskOriginalAgent + `,'') END) COLLATE "C" AS agent_id,
			` + workspace + `,t.status,(first.task_id IS NOT NULL OR t.attempt_id IS NOT NULL) AS claimed,
			CASE WHEN first.claimed_at >= t.created_at AND first.claimed_at <= $7::timestamptz
				THEN floor(extract(epoch FROM first.claimed_at-t.created_at)*1000)::bigint END AS wait_ms,
			CASE WHEN t.status='queued'
				THEN greatest(0,floor(extract(epoch FROM $7::timestamptz-t.updated_at)*1000)::bigint) END AS queued_ms
		FROM gateway_tasks t
		LEFT JOIN gateway_attempts first ON first.task_id=t.id AND first.lease_version=1
		LEFT JOIN gateway_attempts a ON a.id=t.attempt_id AND a.task_id=t.id` + op.operationsDispatchJoins() + `
		WHERE t.created_at >= $4 AND t.created_at < $6 AND ` + statisticsTaskFilter + ` AND ` + allowed + `
	), totals AS (
		SELECT is_current,grouping(agent_id)=1 AS is_total,agent_id,count(*) AS task_count,
			count(*) FILTER (WHERE status='succeeded') AS succeeded,count(*) FILTER (WHERE status='failed') AS failed,
			count(*) FILTER (WHERE status='cancelled') AS cancelled,count(*) FILTER (WHERE status='running') AS running,
			count(*) FILTER (WHERE status='queued') AS queued,count(*) FILTER (WHERE status='waiting_input') AS waiting_input,
			count(*) FILTER (WHERE status='cancelling') AS cancelling,count(DISTINCT (project_id,workspace_id)) AS active_workspaces,
			percentile_disc(0.95) WITHIN GROUP (ORDER BY wait_ms) AS p95_ms,count(wait_ms) AS samples,
			count(*) FILTER (WHERE claimed AND wait_ms IS NULL) AS missing_samples,max(queued_ms) AS oldest_queued_ms
		FROM samples GROUP BY is_current,GROUPING SETS ((),(agent_id))
	), agents AS (
		SELECT * FROM totals WHERE is_current AND NOT is_total
		ORDER BY task_count DESC,agent_id NULLS LAST LIMIT $8 OFFSET $9
	)
	SELECT * FROM totals WHERE is_total
	UNION ALL SELECT * FROM agents
	ORDER BY is_total DESC,task_count DESC,agent_id NULLS LAST`, args
}

func (op *operation) loadStatisticsTasks(q statisticsQuery, out *adminStatistics) error {
	query, args := op.statisticsTaskQuery(q)
	rows, err := op.rows(query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	out.ByAgent = []statisticsAgent{}
	for rows.Next() {
		var current, total bool
		var agent statisticsAgent
		tasks := &agent.Tasks
		w := &tasks.FirstWait
		if err := rows.Scan(&current, &total, &agent.AgentID, &tasks.TaskCount,
			&tasks.Succeeded, &tasks.Failed, &tasks.Cancelled, &tasks.Running, &tasks.Queued, &tasks.WaitingInput, &tasks.Cancelling,
			&tasks.ActiveWorkspaces, &w.P95MS, &w.SampleCount, &w.MissingSampleCount, &tasks.OldestQueuedMS); err != nil {
			return err
		}
		if completed := tasks.Succeeded + tasks.Failed; completed != 0 {
			rate := float64(tasks.Succeeded) / float64(completed)
			tasks.SuccessRate = &rate
		}
		switch {
		case total && current:
			out.Current.Tasks = *tasks
		case total:
			out.Previous.Tasks = *tasks
		default:
			out.ByAgent = append(out.ByAgent, agent)
		}
	}
	if len(out.ByAgent) > q.AgentLimit {
		out.ByAgent = out.ByAgent[:q.AgentLimit]
		next := q.AgentOffset + q.AgentLimit
		out.NextAgentOffset = &next
	}
	return rows.Err()
}

func (op *operation) statisticsDays(q statisticsQuery) ([]statisticsTaskDay, error) {
	args := []any{q.Scope.ProjectID, q.Scope.WorkspaceID, q.AgentID, q.Current.From, q.Current.Before}
	allowed := op.statisticsDispatchFilter(q, &args)
	rows, err := op.rows(`WITH counts AS (
		SELECT (t.created_at AT TIME ZONE 'UTC')::date AS day,count(*) AS tasks
		FROM gateway_tasks t LEFT JOIN gateway_attempts a ON a.id=t.attempt_id AND a.task_id=t.id`+op.operationsDispatchJoins()+`
		WHERE t.created_at >= $4 AND t.created_at < $5 AND `+statisticsTaskFilter+` AND `+allowed+`
		GROUP BY day
	)
	SELECT to_char(d.day,'YYYY-MM-DD'),greatest(d.day AT TIME ZONE 'UTC',$4),
		least((d.day+interval '1 day') AT TIME ZONE 'UTC',$5),coalesce(counts.tasks,0)
	FROM generate_series(date_trunc('day',$4::timestamptz AT TIME ZONE 'UTC'),
		$5::timestamptz AT TIME ZONE 'UTC',interval '1 day') AS d(day)
	LEFT JOIN counts ON counts.day=d.day::date WHERE d.day AT TIME ZONE 'UTC' < $5 ORDER BY d.day`, args...)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (statisticsTaskDay, error) {
		var day statisticsTaskDay
		err := row.Scan(&day.Day, &day.From, &day.Before, &day.TaskCount)
		asUTC(&day.From)
		asUTC(&day.Before)
		return day, err
	})
}

func (op *operation) statisticsCostQuery(q statisticsQuery) (string, []any) {
	cte, args := op.costQuery(costQuery{scope: q.Scope, agentID: q.AgentID, currency: q.Currency, providerID: q.ProviderID,
		operationsTaskFilter: q.operationsTaskFilter,
		from:                 q.Previous.From, before: q.Current.Before})
	args = append(args, q.Current.From)
	return cte + fmt.Sprintf(` SELECT at >= $%d AS is_current,source,at_basis,count(*),%s
		FROM filtered GROUP BY is_current,source,at_basis,currency
		ORDER BY is_current DESC,currency NULLS LAST,source,at_basis`, len(args), costTotalFields), args
}

func (op *operation) loadStatisticsCosts(q statisticsQuery, out *adminStatistics) error {
	query, args := op.statisticsCostQuery(q)
	rows, err := op.rows(query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var current bool
		var cost statisticsCost
		if err := rows.Scan(append([]any{&current, &cost.Source, &cost.AtBasis, &cost.EntryCount}, cost.scanTargets()...)...); err != nil {
			return err
		}
		period := &out.Previous
		if current {
			period = &out.Current
		}
		period.Costs = append(period.Costs, cost)
	}
	return rows.Err()
}

func (op *operation) loadStatisticsPrices(q statisticsQuery, out *adminStatistics) error {
	filters := costQuery{scope: q.Scope, agentID: q.AgentID, currency: q.Currency, providerID: q.ProviderID,
		operationsTaskFilter: q.operationsTaskFilter, from: q.Current.From, before: q.Current.Before}
	cte, args := op.costQuery(filters)
	var err error
	out.ByPriceVersion.Current, err = op.costPriceTotals(cte, args)
	if err != nil {
		return err
	}
	filters.from, filters.before = q.Previous.From, q.Previous.Before
	cte, args = op.costQuery(filters)
	out.ByPriceVersion.Previous, err = op.costPriceTotals(cte, args)
	return err
}
