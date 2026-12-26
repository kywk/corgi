// Package report builds monitoring responses from already authorized facts.
package report

import (
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	m "github.com/whippet/corgi/internal/monitoring"
)

const (
	live        = "getMonitoringLive"
	summary     = "getMonitoringSummary"
	series      = "getMonitoringSeries"
	tasks       = "listMonitoringTasks"
	detail      = "getMonitoringTask"
	insights    = "listMonitoringInsights"
	export      = "exportMonitoring"
	defaultZone = "Asia/Taipei"
)

var (
	ErrInvalid  = errors.New("invalid monitoring query")
	ErrNotFound = errors.New("monitoring task not found")
	identifier  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)
)

// Query.Range covers the read interval, including comparison or baseline.
// Detail reads by full task key and uses a zero Range.
type Query struct {
	WorkspaceID, ProjectID, SourceProjectID, AgentID, GroupID, Type string
	Window, Previous, Range                                         m.Window
	AgentTypes                                                      map[m.AgentKey]string
	Members                                                         []m.AgentKey
	op, report, group, grain, unit, basis, sort                     string
	scope                                                           map[string]string
	now                                                             time.Time
	limit, offset                                                   int
}

func one(s, options string) bool {
	return slices.Contains(strings.Fields(options), s)
}

func validOutcome(o m.Outcome) bool {
	switch o {
	case m.Success, m.Failure, m.ExecutionTimeout, m.AttributedOffline, m.Cancelled, m.GatewayError, m.AwaitingInput, m.QueueTimeout, m.Unknown:
		return true
	}
	return false
}

func allowed(op, key string) bool {
	switch key {
	case "workspaceId", "projectId":
		return true
	case "sourceProjectId", "agentId", "type", "groupId", "target", "agentVersion", "skillVersion", "harnessVersion":
		return op != detail
	case "from", "before":
		return op != detail && op != live
	case "previousFrom", "previousBefore", "groupBy":
		return op == summary || op == series || op == export
	case "sort":
		return op == summary || op == series || op == tasks || op == export
	case "granularity":
		return op == series || op == export
	case "unit", "timeBasis", "taskId", "attemptId", "reason", "outcome":
		return op == tasks || op == export
	case "limit", "cursor":
		return op == tasks
	}
	return false
}

// Parse validates the query before the caller loads facts.
func Parse(operationID string, values url.Values, taskID, reportName string, now time.Time) (Query, error) {
	q := Query{op: operationID, report: reportName, scope: map[string]string{}, limit: 50}
	switch q.op {
	case live, summary, series, tasks, detail, insights:
		if reportName != "" {
			return Query{}, ErrInvalid
		}
	case export:
		if !one(reportName, "agents projects series tasks failureReasons") {
			return Query{}, ErrInvalid
		}
	default:
		return Query{}, ErrInvalid
	}
	for k, v := range values {
		if !allowed(q.op, k) || len(v) != 1 || strings.TrimSpace(v[0]) == "" && k != "projectId" {
			return Query{}, ErrInvalid
		}
		if k == "projectId" && v[0] == "" {
			continue
		}
		if strings.HasSuffix(k, "Id") && !identifier.MatchString(v[0]) {
			return Query{}, ErrInvalid
		}
		if k != "limit" && k != "cursor" {
			q.scope[k] = v[0]
		}
	}
	s := q.scope
	q.WorkspaceID, q.ProjectID, q.SourceProjectID = s["workspaceId"], s["projectId"], s["sourceProjectId"]
	q.AgentID, q.GroupID, q.Type = s["agentId"], s["groupId"], s["type"]
	if q.ProjectID != "" && q.WorkspaceID == "" {
		return Query{}, ErrInvalid
	}
	if q.op == detail {
		if !identifier.MatchString(taskID) || q.ProjectID == "" {
			return Query{}, ErrInvalid
		}
		s["taskId"] = taskID
	} else if taskID != "" {
		return Query{}, ErrInvalid
	}
	if !q.options(values) {
		return Query{}, ErrInvalid
	}
	q.now = now
	return q.WithTimezone(defaultZone)
}

// WithTimezone recomputes the read range before facts are loaded.
// An empty zone selects the default used by Parse.
func (q Query) WithTimezone(zone string) (Query, error) {
	if zone == "" {
		zone = defaultZone
	}
	if zone == "Local" || !q.periods(zone) {
		return Query{}, ErrInvalid
	}
	return q, nil
}

func (q *Query) options(values url.Values) bool {
	s := q.scope
	q.group, q.grain, q.unit, q.basis, q.sort = s["groupBy"], s["granularity"], s["unit"], s["timeBasis"], s["sort"]
	if q.group == "" {
		q.group = "project"
		if q.report == "agents" {
			q.group = "agent"
		}
	}
	if q.grain == "" {
		q.grain = "hour"
	}
	if q.unit == "" {
		q.unit = "task"
		if q.report == "failureReasons" {
			q.unit = "attempt"
		}
	}
	if q.basis == "" {
		q.basis = "acceptedAt"
		if q.unit == "attempt" {
			q.basis = "dispatchedAt"
			if q.report == "failureReasons" {
				q.basis = "endedAt"
			}
		}
	}
	if !one(q.group, "project target agent group agentVersion skillVersion harnessVersion") ||
		!one(q.grain, "minute hour day") || !(q.unit == "task" && one(q.basis, "acceptedAt completedAt") ||
		q.unit == "attempt" && one(q.basis, "dispatchedAt endedAt")) ||
		s["outcome"] != "" && !validOutcome(m.Outcome(s["outcome"])) {
		return false
	}
	if q.op == tasks || q.report == "tasks" {
		if q.sort == "" {
			q.sort = "-" + q.basis
		}
		field := strings.TrimPrefix(q.sort, "-")
		if !one(field, "taskId outcome target projectId workspaceId acceptedAt completedAt queueMs") &&
			!(q.unit == "attempt" && one(field, "attemptId agentId reason dispatchedAt startedAt endedAt")) {
			return false
		}
	} else if q.report == "failureReasons" {
		if q.sort != "" && !one(strings.TrimPrefix(q.sort, "-"), "reason count") {
			return false
		}
	} else if q.sort != "" && !validRowSort(strings.TrimPrefix(q.sort, "-")) {
		return false
	}
	var err error
	if values.Has("limit") {
		q.limit, err = strconv.Atoi(values.Get("limit"))
		if err != nil || q.limit < 1 || q.limit > 200 {
			return false
		}
	}
	if values.Has("cursor") {
		q.offset, err = strconv.Atoi(values.Get("cursor"))
		if err != nil || q.offset <= 0 {
			return false
		}
	}
	return true
}

func (q *Query) periods(zone string) bool {
	loc, err := time.LoadLocation(zone)
	if err != nil {
		return false
	}
	q.now = q.now.In(loc)
	if q.op == detail {
		return true
	}
	parse := func(k string, fallback time.Time) time.Time {
		if q.scope[k] == "" {
			return fallback
		}
		t, e := time.Parse(time.RFC3339, q.scope[k])
		if e != nil {
			err = e
		}
		return t.In(loc)
	}
	end := parse("before", q.now)
	start := parse("from", end.Add(-24*time.Hour))
	if q.op == live {
		start = end.Add(-time.Hour)
	}
	if err != nil || !start.Before(end) {
		return false
	}
	q.Window = m.Window{Start: start, End: end}
	q.Range = q.Window
	if q.op == insights {
		q.Range.Start = start.AddDate(0, 0, -7)
	}
	if q.op == summary || q.op == series || q.op == export {
		if (q.scope["previousFrom"] == "") != (q.scope["previousBefore"] == "") {
			return false
		}
		_, prior, periodErr := m.Periods("custom", zone, q.now, q.Window)
		if periodErr != nil {
			return false
		}
		p := m.Window{Start: parse("previousFrom", prior.Start), End: parse("previousBefore", start)}
		if err != nil || !p.Start.Before(p.End) || p.Start.Year() < 1 || p.End.Year() > 9999 {
			return false
		}
		q.Previous = p
		if q.report != "tasks" && q.report != "failureReasons" {
			if p.Start.Before(start) {
				q.Range.Start = p.Start
			}
			if p.End.After(end) {
				q.Range.End = p.End
			}
		}
	}
	return q.Range.Start.Year() > 0 && end.Year() <= 9999
}
