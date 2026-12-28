// Package report builds monitoring responses from already authorized facts.
package report

import (
	"cmp"
	"errors"
	"math"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	m "github.com/whippet/corgi/internal/monitoring"
	"github.com/whippet/corgi/internal/monitoring/reader"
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
	q.defaults()
	if !one(q.group, "project target agent group agentVersion skillVersion harnessVersion") || !one(q.grain, "minute hour day") {
		return false
	}
	clocks := map[string]string{"task": "acceptedAt completedAt", "attempt": "dispatchedAt endedAt"}
	if !one(q.basis, clocks[q.unit]) {
		return false
	}
	if outcome := q.scope["outcome"]; outcome != "" && !validOutcome(m.Outcome(outcome)) {
		return false
	}
	return q.validSort() && positive(values, "limit", 200, &q.limit) && positive(values, "cursor", math.MaxInt, &q.offset)
}

func (q *Query) defaults() {
	s := q.scope
	group, unit, basis := "project", "task", "acceptedAt"
	switch q.report {
	case "agents":
		group = "agent"
	case "failureReasons":
		unit = "attempt"
	}
	q.group, q.grain, q.unit = cmp.Or(s["groupBy"], group), cmp.Or(s["granularity"], "hour"), cmp.Or(s["unit"], unit)
	if q.unit == "attempt" {
		basis = "dispatchedAt"
		if q.report == "failureReasons" {
			basis = "endedAt"
		}
	}
	q.basis, q.sort = cmp.Or(s["timeBasis"], basis), s["sort"]
	if q.sort == "" && q.lists() {
		q.sort = "-" + q.basis
	}
}

// lists reports whether the result is one record per task or attempt.
func (q Query) lists() bool { return q.op == tasks || q.report == "tasks" }

func (q Query) validSort() bool {
	field := strings.TrimPrefix(q.sort, "-")
	switch {
	case q.lists():
		return taskFields[field] != nil || q.unit == "attempt" && attemptFields[field] != nil
	case q.sort == "":
		return true
	case q.report == "failureReasons":
		return one(field, "reason count")
	}
	return validRowSort(field)
}

// positive overwrites dst only when the parameter is present.
func positive(values url.Values, key string, most int, dst *int) bool {
	if !values.Has(key) {
		return true
	}
	n, err := strconv.Atoi(values.Get(key))
	*dst = n
	return err == nil && n >= 1 && n <= most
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

const maxPageOffset = 100000

// Page describes a task list that the database can cut to the requested page.
// It is nil when a filter or sort needs evidence beyond the task row, or when
// the page is so deep that cutting it saves nothing.
func (q Query) Page() *reader.Page {
	if q.op != tasks || q.needsAttempt() || strings.TrimPrefix(q.sort, "-") != q.basis || q.scope["taskId"] != "" ||
		q.scope["outcome"] == string(m.Unknown) || q.offset > maxPageOffset {
		return nil
	}
	return &reader.Page{Completed: q.basis == "completedAt", Descending: q.sort[0] == '-',
		Target: q.scope["target"], Outcome: q.scope["outcome"], Limit: q.offset + q.limit + 1}
}
