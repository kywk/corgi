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

// CSV quoting protects delimiters, but spreadsheets still evaluate formulas.
func safeCell(s string) string {
	trimmed := strings.TrimLeftFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) ||
			unicode.Is(unicode.Cf, r)
	})
	if strings.ContainsAny(s, "\t\r\n") || strings.IndexAny(trimmed, "=+-@＝＋－＠") == 0 {
		return "'" + s
	}
	return s
}

func (q Query) csv(f m.Facts, meta Meta) (string, error) {
	timestamp := func(t time.Time) string {
		if t.IsZero() {
			return ""
		}
		return t.In(q.now.Location()).Format(time.RFC3339Nano)
	}
	var out strings.Builder
	w := csv.NewWriter(&out)
	w.UseCRLF = true
	header := func(fields ...string) {
		w.Write(append([]string{"timezone", "from", "before", "unit", "timeBasis", "updatedAt"}, fields...))
	}
	write := func(fields ...string) {
		for i, v := range fields {
			fields[i] = safeCell(v)
		}
		w.Write(append([]string{meta.Timezone, timestamp(meta.Window.Start), timestamp(meta.Window.End), meta.Unit,
			meta.TimeBasis, timestamp(meta.UpdatedAt)}, fields...))
	}
	switch q.report {
	case "failureReasons":
		header("reason", "count")
		reasons := m.Summarize(q.Window, f).FailureReasons
		keys := slices.Sorted(maps.Keys(reasons))
		slices.SortStableFunc(keys, func(a, b string) int {
			n := cmp.Compare(a, b)
			if strings.TrimPrefix(q.sort, "-") == "count" {
				n = cmp.Compare(reasons[a], reasons[b])
			}
			if strings.HasPrefix(q.sort, "-") {
				return -n
			}
			return n
		})
		for _, k := range keys {
			write(k, decimal(reasons[k]))
		}
	case "tasks":
		header("workspaceId", "projectId", "taskId", "parentTaskId", "target", "groupId", "acceptedAt",
			"completedAt", "taskOutcome", "attemptId", "sourceProjectId", "agentId", "agentVersion", "skillVersion",
			"harnessVersion", "dispatchedAt", "startedAt", "endedAt", "attemptOutcome", "reason")
		records := q.records(f)
		q.attachAttempts(records, f.Attempts)
		for _, r := range records {
			t := r.Task
			fields := []string{t.WorkspaceID, t.ProjectID, t.TaskID, t.ParentTaskID, t.Target, t.GroupID,
				timestamp(t.AcceptedAt), timestamp(t.CompletedAt), string(t.Outcome)}
			if len(r.Attempts) == 0 {
				write(append(fields, make([]string, 11)...)...)
			}
			for _, a := range r.Attempts {
				write(append(fields, a.AttemptID, a.Agent.SourceProjectID, a.Agent.AgentID, a.Versions.Agent,
					a.Versions.Skill, a.Versions.Harness, timestamp(a.DispatchedAt), timestamp(a.StartedAt), timestamp(a.EndedAt),
					string(a.Outcome), a.Reason)...)
			}
		}
	default:
		rows, err := q.rows(f)
		if err != nil {
			return "", err
		}
		header("groupBy", "key", "name", "workspaceId", "projectId", "sourceProjectId", "agentId", "groupId",
			"target", "period", "start", "end", "externalCalls", "delegations", "attempts", "completed", "serviceSuccess",
			"serviceSamples", "targetSuccess", "targetSamples", "agentSuccess", "agentSamples", "agentFailure",
			"retryRate", "reassignmentRate", "firstSuccessRate", "responseAverageMs", "responseP95Ms", "attemptAverageMs",
			"attemptP95Ms", "busyRate", "missingReason")
		for _, r := range rows {
			emit := func(period string, s m.Summary) {
				write(q.group, r.Key, r.Name, r.WorkspaceID, r.ProjectID, r.SourceProjectID, r.AgentID, r.GroupID,
					r.Target, period, timestamp(s.Window.Start), timestamp(s.Window.End), decimal(s.ExternalCalls),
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
	w.Flush()
	return out.String(), w.Error()
}
