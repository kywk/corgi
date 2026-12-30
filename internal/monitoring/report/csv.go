package report

import (
	"cmp"
	"encoding/csv"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	m "github.com/whippet/corgi/internal/monitoring"
)

func decimal(n int) string { return strconv.Itoa(n) }

func number(v *float64) string {
	if v == nil {
		return ""
	}
	return strconv.FormatFloat(*v, 'f', -1, 64)
}

// SafeCell stops spreadsheets from evaluating text as a formula, which CSV
// quoting does not.
func SafeCell(s string) string {
	trimmed := strings.TrimLeftFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) ||
			unicode.Is(unicode.Cf, r)
	})
	if strings.ContainsAny(s, "\t\r\n") || strings.IndexAny(trimmed, "=+-@＝＋－＠") == 0 {
		return "'" + s
	}
	return s
}

// table prefixes every record with the report metadata.
type table struct {
	*csv.Writer
	meta Meta
	zone *time.Location
}

func (t table) time(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	return at.In(t.zone).Format(time.RFC3339Nano)
}

func (t table) header(fields ...string) {
	t.Write(append([]string{"timezone", "from", "before", "unit", "timeBasis", "updatedAt"}, fields...))
}

func (t table) row(fields ...string) {
	for i, v := range fields {
		fields[i] = SafeCell(v)
	}
	t.Write(append([]string{t.meta.Timezone, t.time(t.meta.Window.Start), t.time(t.meta.Window.End), t.meta.Unit,
		t.meta.TimeBasis, t.time(t.meta.UpdatedAt)}, fields...))
}

func (q Query) csv(f m.Facts, meta Meta) (string, error) {
	var out strings.Builder
	t := table{Writer: csv.NewWriter(&out), meta: meta, zone: q.now.Location()}
	t.UseCRLF = true
	switch q.report {
	case "failureReasons":
		q.writeReasons(t, f)
	case "tasks":
		q.writeTasks(t, f)
	default:
		rows, err := q.rows(f)
		if err != nil {
			return "", err
		}
		q.writeRows(t, rows)
	}
	t.Flush()
	return out.String(), t.Error()
}

func (q Query) writeReasons(t table, f m.Facts) {
	t.header("reason", "count")
	reasons := m.Summarize(q.Window, f).FailureReasons
	keys := slices.Sorted(maps.Keys(reasons))
	field, descending := strings.CutPrefix(q.sort, "-")
	slices.SortStableFunc(keys, func(a, b string) int {
		n := cmp.Compare(a, b)
		if field == "count" {
			n = cmp.Compare(reasons[a], reasons[b])
		}
		if descending {
			return -n
		}
		return n
	})
	for _, k := range keys {
		t.row(k, decimal(reasons[k]))
	}
}

func (q Query) writeTasks(t table, f m.Facts) {
	t.header("workspaceId", "projectId", "taskId", "parentTaskId", "target", "groupId", "acceptedAt",
		"completedAt", "taskOutcome", "attemptId", "sourceProjectId", "agentId", "agentVersion", "skillVersion",
		"harnessVersion", "dispatchedAt", "startedAt", "endedAt", "attemptOutcome", "reason")
	records := q.records(f)
	q.attachAttempts(records, f.Attempts)
	for _, r := range records {
		k := r.Task
		fields := []string{k.WorkspaceID, k.ProjectID, k.TaskID, k.ParentTaskID, k.Target, k.GroupID,
			t.time(k.AcceptedAt), t.time(k.CompletedAt), string(k.Outcome)}
		if len(r.Attempts) == 0 {
			t.row(append(fields, make([]string, 11)...)...)
		}
		for _, a := range r.Attempts {
			t.row(append(fields, a.AttemptID, a.Agent.SourceProjectID, a.Agent.AgentID, a.Versions.Agent,
				a.Versions.Skill, a.Versions.Harness, t.time(a.DispatchedAt), t.time(a.StartedAt), t.time(a.EndedAt),
				string(a.Outcome), a.Reason)...)
		}
	}
}

func (q Query) writeRows(t table, rows []Row) {
	t.header("groupBy", "key", "name", "workspaceId", "projectId", "sourceProjectId", "agentId", "groupId",
		"target", "period", "start", "end", "externalCalls", "delegations", "attempts", "completed", "serviceSuccess",
		"serviceSamples", "targetSuccess", "targetSamples", "agentSuccess", "agentSamples", "agentFailure",
		"retryRate", "reassignmentRate", "firstSuccessRate", "responseAverageMs", "responseP95Ms", "attemptAverageMs",
		"attemptP95Ms", "busyRate", "missingReason")
	for _, r := range rows {
		emit := func(period string, s m.Summary) {
			t.row(q.group, r.Key, r.Name, r.WorkspaceID, r.ProjectID, r.SourceProjectID, r.AgentID, r.GroupID,
				r.Target, period, t.time(s.Window.Start), t.time(s.Window.End), decimal(s.ExternalCalls),
				decimal(s.Delegations), decimal(s.Attempts), decimal(s.Completed), number(s.Service.Success.Value),
				decimal(s.Service.Success.Denominator), number(s.Target.Success.Value), decimal(s.Target.Success.Denominator),
				number(s.Agent.Success.Value), decimal(s.Agent.Success.Denominator), number(s.Agent.Failure.Value),
				number(s.RetryRate.Value), number(s.ReassignmentRate.Value), number(s.FirstSuccessRate.Value),
				number(s.Response.AverageMS), number(s.Response.P95MS), number(s.AttemptDuration.AverageMS),
				number(s.AttemptDuration.P95MS), number(s.Capacity.BusyRate), s.Capacity.MissingReason)
		}
		emit("current", r.Current)
		emit("previous", r.Previous)
	}
}
