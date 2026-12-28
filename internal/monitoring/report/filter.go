package report

import (
	"slices"
	"time"

	m "github.com/whippet/corgi/internal/monitoring"
)

func matches(filter, value string) bool { return filter == "" || filter == value }

func (q Query) byVersion() bool {
	return q.scope["agentVersion"] != "" || q.scope["skillVersion"] != "" || q.scope["harnessVersion"] != ""
}

func (q Query) agent(k m.AgentKey) bool {
	return matches(q.WorkspaceID, k.WorkspaceID) && matches(q.SourceProjectID, k.SourceProjectID) &&
		matches(q.AgentID, k.AgentID) && matches(q.Type, q.AgentTypes[k])
}

func (q Query) inPeriods(at time.Time) bool {
	return contains(q.Window, at) || q.report != "failureReasons" && contains(q.Previous, at)
}

// exportsBasis reports whether an aggregate export restricts this unit to its
// chosen clock. Task exports apply the clock in records instead.
func (q Query) exportsBasis(unit string) bool {
	return q.op == export && q.report != "tasks" && q.scope["timeBasis"] != "" && q.unit == unit
}

// selection remembers what the task and attempt filters kept, because
// capacity and orphaned attempts depend on both.
type selection struct {
	Query
	tasks  map[m.TaskKey]bool // true once an attempt matched
	agents map[m.AgentKey]bool
}

func (q Query) filter(src m.Facts, snapshots []m.Snapshot) (m.Facts, []m.Snapshot) {
	s := selection{q, make(map[m.TaskKey]bool, len(src.Tasks)), map[m.AgentKey]bool{}}
	f := m.Facts{UpdatedAt: src.UpdatedAt, CompleteSince: src.CompleteSince}
	f.Tasks = s.keepTasks(src.Tasks)
	f.Attempts = s.keepAttempts(src.Attempts)
	if q.needsAttempt() {
		f.Tasks = slices.DeleteFunc(f.Tasks, func(t m.TaskFact) bool { return !s.tasks[t.TaskKey] })
	}
	f.Capacity = s.keepCapacity(src.Capacity)
	return f, s.keepSnapshots(snapshots)
}

func (s selection) keepTasks(tasks []m.TaskFact) []m.TaskFact {
	kept := make([]m.TaskFact, 0, len(tasks))
	for i := range tasks {
		t := &tasks[i]
		if !s.task(t) {
			continue
		}
		s.tasks[t.TaskKey] = false
		kept = append(kept, *t)
		kept[len(kept)-1].Outcome = known(t.Outcome)
	}
	return kept
}

func (q Query) task(t *m.TaskFact) bool {
	if !matches(q.WorkspaceID, t.WorkspaceID) || !matches(q.ProjectID, t.ProjectID) ||
		!matches(q.SourceProjectID, t.SourceProjectID) || !matches(q.GroupID, t.GroupID) ||
		!matches(q.scope["target"], t.Target) || !matches(q.scope["taskId"], t.TaskID) {
		return false
	}
	if q.unit == "task" && !matches(q.scope["outcome"], string(known(t.Outcome))) {
		return false
	}
	return !q.exportsBasis("task") || q.inPeriods(q.taskTime(t))
}

func (s selection) keepAttempts(attempts []m.AttemptFact) []m.AttemptFact {
	kept := make([]m.AttemptFact, 0, len(attempts))
	needsTask := s.needsTask()
	for i := range attempts {
		a := &attempts[i]
		if _, ok := s.tasks[a.TaskKey]; !ok && needsTask || !s.attempt(a) {
			continue
		}
		s.tasks[a.TaskKey] = true
		s.agents[a.Agent] = true
		kept = append(kept, *a)
		k := &kept[len(kept)-1]
		k.Versions, k.Outcome = a.Versions.Evidenced(), known(a.Outcome)
	}
	return kept
}

func (q Query) attempt(a *m.AttemptFact) bool {
	if !q.agent(a.Agent) || !matches(q.WorkspaceID, a.WorkspaceID) || !matches(q.ProjectID, a.ProjectID) ||
		!matches(q.scope["taskId"], a.TaskID) || !matches(q.scope["attemptId"], a.AttemptID) ||
		!matches(q.scope["reason"], a.Reason) || q.byVersion() && !q.version(a.Versions.Evidenced()) {
		return false
	}
	if q.unit == "attempt" && !matches(q.scope["outcome"], string(known(a.Outcome))) {
		return false
	}
	return !q.exportsBasis("attempt") || q.inPeriods(q.attemptTime(a))
}

func (q Query) version(v m.Versions) bool {
	return matches(q.scope["agentVersion"], v.Agent) && matches(q.scope["skillVersion"], v.Skill) &&
		matches(q.scope["harnessVersion"], v.Harness)
}

// needsTask: attempt-only evidence is usable unless a filter requires the task.
func (q Query) needsTask() bool {
	return q.GroupID != "" || q.scope["target"] != "" || q.SourceProjectID != "" ||
		q.unit == "task" && (q.scope["timeBasis"] != "" || q.scope["outcome"] != "")
}

// needsAttempt: these filters describe attempts, so tasks without one drop out.
func (q Query) needsAttempt() bool {
	return q.AgentID != "" || q.Type != "" || q.byVersion() || q.scope["attemptId"] != "" || q.scope["reason"] != "" || q.unit == "attempt"
}

// Capacity is whole-agent evidence. Never attribute it to a version or entry.
func (s selection) keepCapacity(intervals []m.CapacityInterval) []m.CapacityInterval {
	if s.byVersion() {
		return nil
	}
	for _, key := range []string{"target", "taskId", "attemptId", "reason", "outcome"} {
		if s.scope[key] != "" {
			return nil
		}
	}
	var kept []m.CapacityInterval
	for _, c := range intervals {
		if s.visible(c.Agent) {
			kept = append(kept, c)
		}
	}
	return kept
}

func (s selection) keepSnapshots(snapshots []m.Snapshot) []m.Snapshot {
	var kept []m.Snapshot
	for _, a := range snapshots {
		if s.visible(a.Agent) && (!s.byVersion() || s.agents[a.Agent]) {
			kept = append(kept, a)
		}
	}
	return kept
}

func (s selection) visible(k m.AgentKey) bool {
	target := s.scope["target"]
	switch {
	case !s.agent(k):
		return false
	case s.GroupID != "" && s.Members != nil && target == "":
		return slices.Contains(s.Members, k)
	case s.GroupID != "" || target != "":
		return s.agents[k]
	}
	return s.ProjectID == "" || s.ProjectID == k.SourceProjectID || s.agents[k]
}

func known(o m.Outcome) m.Outcome {
	if validOutcome(o) {
		return o
	}
	return m.Unknown
}

// taskTime and attemptTime read the clock selected by timeBasis.
func (q Query) taskTime(t *m.TaskFact) time.Time {
	if q.basis == "completedAt" {
		return t.CompletedAt
	}
	return t.AcceptedAt
}

func (q Query) attemptTime(a *m.AttemptFact) time.Time {
	if q.basis == "endedAt" {
		return a.EndedAt
	}
	return a.DispatchedAt
}
