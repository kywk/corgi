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

// parameters lists the operations that accept each query parameter.
var parameters = func() map[string]string {
	listed := strings.Join([]string{live, summary, series, tasks, insights, export}, " ")
	ranged := strings.Join([]string{summary, series, tasks, insights, export}, " ")
	compared := strings.Join([]string{summary, series, export}, " ")
	records := tasks + " " + export
	ops := map[string]string{
		"sort": compared + " " + tasks, "granularity": series + " " + export, "limit": tasks, "cursor": tasks,
	}
	for names, accepted := range map[string]string{
		"workspaceId projectId": listed + " " + detail,
		"sourceProjectId agentId type groupId target agentVersion skillVersion harnessVersion": listed,
		"from before":                                    ranged,
		"previousFrom previousBefore groupBy":            compared,
		"unit timeBasis taskId attemptId reason outcome": records,
	} {
		for _, name := range strings.Fields(names) {
			ops[name] = accepted
		}
	}
	return ops
}()

func allowed(op, key string) bool { return one(op, parameters[key]) }

// Parse validates the query before the caller loads facts.
func Parse(operationID string, values url.Values, taskID, reportName string, now time.Time) (Query, error) {
	q := Query{op: operationID, report: reportName, scope: map[string]string{}, limit: 50}
	if !validReport(q.op, reportName) || !q.readScope(values) || !q.identify(taskID) || !q.options(values) {
		return Query{}, ErrInvalid
	}
	q.now = now
	return q.WithTimezone(defaultZone)
}

// validReport requires a report name for exports and rejects one elsewhere.
func validReport(op, name string) bool {
	switch op {
	case live, summary, series, tasks, detail, insights:
		return name == ""
	case export:
		return one(name, "agents projects series tasks failureReasons")
	}
	return false
}

// readScope records every accepted parameter except paging. Only projectId may
// be present but empty.
func (q *Query) readScope(values url.Values) bool {
	for k, v := range values {
		if !allowed(q.op, k) || len(v) != 1 {
			return false
		}
		if k == "projectId" && v[0] == "" {
			continue
		}
		if !validValue(k, v[0]) {
			return false
		}
		if k != "limit" && k != "cursor" {
			q.scope[k] = v[0]
		}
	}
	return true
}

func validValue(key, value string) bool {
	if strings.HasSuffix(key, "Id") {
		return identifier.MatchString(value)
	}
	return strings.TrimSpace(value) != ""
}

func (q *Query) identify(taskID string) bool {
	s := q.scope
	q.WorkspaceID, q.ProjectID, q.SourceProjectID = s["workspaceId"], s["projectId"], s["sourceProjectId"]
	q.AgentID, q.GroupID, q.Type = s["agentId"], s["groupId"], s["type"]
	if q.ProjectID != "" && q.WorkspaceID == "" {
		return false
	}
	if q.op != detail {
		return taskID == ""
	}
	s["taskId"] = taskID
	return identifier.MatchString(taskID) && q.ProjectID != ""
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
	end, okEnd := q.clock("before", q.now)
	start, okStart := q.clock("from", end.Add(-24*time.Hour))
	if q.op == live {
		start = end.Add(-time.Hour)
	}
	if !okEnd || !okStart || !start.Before(end) {
		return false
	}
	q.Window = m.Window{Start: start, End: end}
	q.Range = q.Window
	if q.op == insights {
		q.Range.Start = start.AddDate(0, 0, -7)
	}
	if one(q.op, parameters["groupBy"]) && !q.compare(zone) {
		return false
	}
	return q.Range.Start.Year() > 0 && end.Year() <= 9999
}

// clock reads a time parameter in the query's zone.
func (q Query) clock(key string, fallback time.Time) (time.Time, bool) {
	if q.scope[key] == "" {
		return fallback, true
	}
	t, err := time.Parse(time.RFC3339, q.scope[key])
	return t.In(q.now.Location()), err == nil
}

// compare sets the previous period and widens the read range to cover it.
func (q *Query) compare(zone string) bool {
	if (q.scope["previousFrom"] == "") != (q.scope["previousBefore"] == "") {
		return false
	}
	_, prior, err := m.Periods("custom", zone, q.now, q.Window)
	if err != nil {
		return false
	}
	start, okStart := q.clock("previousFrom", prior.Start)
	end, okEnd := q.clock("previousBefore", q.Window.Start)
	if !okStart || !okEnd || !start.Before(end) || start.Year() < 1 || end.Year() > 9999 {
		return false
	}
	q.Previous = m.Window{Start: start, End: end}
	if q.report == "tasks" || q.report == "failureReasons" {
		return true
	}
	if start.Before(q.Range.Start) {
		q.Range.Start = start
	}
	if end.After(q.Range.End) {
		q.Range.End = end
	}
	return true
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
