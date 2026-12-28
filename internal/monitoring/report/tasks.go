package report

import (
	"cmp"
	"slices"
	"strings"
	"time"

	m "github.com/whippet/corgi/internal/monitoring"
)

type TaskRecord struct {
	Task     m.TaskFact      `json:"task"`
	Attempts []m.AttemptFact `json:"attempts"`
}

type Event struct {
	At        time.Time `json:"at"`
	Kind      string    `json:"kind"`
	AttemptID string    `json:"attemptId,omitempty"`
	Reason    string    `json:"reason,omitempty"`
}

func contains(w m.Window, t time.Time) bool {
	return !t.IsZero() && !t.Before(w.Start) && t.Before(w.End)
}

func attemptsByTask(attempts []m.AttemptFact) map[m.TaskKey][]m.AttemptFact {
	byTask := map[m.TaskKey][]m.AttemptFact{}
	for _, a := range attempts {
		a.Versions = a.Versions.Evidenced()
		a.Outcome = known(a.Outcome)
		byTask[a.TaskKey] = append(byTask[a.TaskKey], a)
	}
	for _, aa := range byTask {
		slices.SortFunc(aa, func(a, b m.AttemptFact) int {
			return cmp.Or(a.DispatchedAt.Compare(b.DispatchedAt), cmp.Compare(a.AttemptID, b.AttemptID))
		})
	}
	return byTask
}

func (q Query) records(f m.Facts) []TaskRecord {
	out := []TaskRecord{}
	if q.unit == "attempt" {
		tasks := make(map[m.TaskKey]*m.TaskFact, len(f.Tasks))
		for i := range f.Tasks {
			tasks[f.Tasks[i].TaskKey] = &f.Tasks[i]
		}
		for _, a := range f.Attempts {
			if t := tasks[a.TaskKey]; t != nil && contains(q.Window, q.attemptTime(&a)) {
				out = append(out, TaskRecord{*t, []m.AttemptFact{a}})
			}
		}
	} else {
		for i := range f.Tasks {
			if t := &f.Tasks[i]; contains(q.Window, q.taskTime(t)) {
				out = append(out, TaskRecord{Task: *t})
			}
		}
	}
	order := q.recordOrder()
	slices.SortFunc(out, func(a, b TaskRecord) int { return order(&a, &b) })
	return out
}

// attachAttempts fills the full history of each listed task. Attempt records
// already carry their single attempt.
func (q Query) attachAttempts(records []TaskRecord, attempts []m.AttemptFact) {
	if q.unit == "attempt" {
		return
	}
	listed := make(map[m.TaskKey]bool, len(records))
	for i := range records {
		listed[records[i].Task.TaskKey] = true
	}
	var wanted []m.AttemptFact
	for _, a := range attempts {
		if listed[a.TaskKey] {
			wanted = append(wanted, a)
		}
	}
	byTask := attemptsByTask(wanted)
	for i := range records {
		records[i].Attempts = list(byTask[records[i].Task.TaskKey])
	}
}

var taskFields = map[string]func(a, b *m.TaskFact) int{
	"taskId":      func(a, b *m.TaskFact) int { return cmp.Compare(a.TaskID, b.TaskID) },
	"projectId":   func(a, b *m.TaskFact) int { return cmp.Compare(a.ProjectID, b.ProjectID) },
	"workspaceId": func(a, b *m.TaskFact) int { return cmp.Compare(a.WorkspaceID, b.WorkspaceID) },
	"target":      func(a, b *m.TaskFact) int { return cmp.Compare(a.Target, b.Target) },
	"outcome":     func(a, b *m.TaskFact) int { return cmp.Compare(a.Outcome, b.Outcome) },
	"acceptedAt":  func(a, b *m.TaskFact) int { return a.AcceptedAt.Compare(b.AcceptedAt) },
	"completedAt": func(a, b *m.TaskFact) int { return a.CompletedAt.Compare(b.CompletedAt) },
	"queueMs":     func(a, b *m.TaskFact) int { return compareOptional(a.QueueMS, b.QueueMS) },
}

var attemptFields = map[string]func(a, b *m.AttemptFact) int{
	"outcome":      func(a, b *m.AttemptFact) int { return cmp.Compare(a.Outcome, b.Outcome) },
	"attemptId":    func(a, b *m.AttemptFact) int { return cmp.Compare(a.AttemptID, b.AttemptID) },
	"agentId":      func(a, b *m.AttemptFact) int { return cmp.Compare(a.Agent.AgentID, b.Agent.AgentID) },
	"reason":       func(a, b *m.AttemptFact) int { return cmp.Compare(a.Reason, b.Reason) },
	"dispatchedAt": func(a, b *m.AttemptFact) int { return a.DispatchedAt.Compare(b.DispatchedAt) },
	"startedAt":    func(a, b *m.AttemptFact) int { return a.StartedAt.Compare(b.StartedAt) },
	"endedAt":      func(a, b *m.AttemptFact) int { return a.EndedAt.Compare(b.EndedAt) },
}

// recordOrder breaks ties by full key, so pages never repeat or skip a record.
func (q Query) recordOrder() func(a, b *TaskRecord) int {
	field := strings.TrimPrefix(q.sort, "-")
	sign := 1
	if field != q.sort {
		sign = -1
	}
	byAttempt := attemptFields[field]
	if q.unit != "attempt" {
		byAttempt = nil
	}
	byTask := taskFields[field]
	return func(a, b *TaskRecord) int {
		var n int
		if byAttempt != nil {
			n = byAttempt(&a.Attempts[0], &b.Attempts[0])
		} else if byTask != nil {
			n = byTask(&a.Task, &b.Task)
		}
		x, y := &a.Task, &b.Task
		n = cmp.Or(sign*n, cmp.Compare(x.WorkspaceID, y.WorkspaceID), cmp.Compare(x.ProjectID, y.ProjectID), cmp.Compare(x.TaskID, y.TaskID))
		if n == 0 && q.unit == "attempt" {
			n = cmp.Compare(a.Attempts[0].AttemptID, b.Attempts[0].AttemptID)
		}
		return n
	}
}

func (q Query) taskDetail(f m.Facts, meta Meta) (map[string]any, error) {
	key := m.TaskKey{WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID, TaskID: q.scope["taskId"]}
	scoped := map[string]m.TaskFact{}
	children := []m.TaskKey{}
	for _, t := range f.Tasks {
		if t.WorkspaceID != key.WorkspaceID || t.ProjectID != key.ProjectID {
			continue
		}
		scoped[t.TaskID] = t
		if t.ParentTaskID == key.TaskID && t.TaskID != key.TaskID {
			children = append(children, t.TaskKey)
		}
	}
	t, ok := scoped[key.TaskID]
	if !ok {
		return nil, ErrNotFound
	}
	t.Outcome = known(t.Outcome)
	slices.SortFunc(children, func(a, b m.TaskKey) int { return cmp.Compare(a.TaskID, b.TaskID) })
	body := map[string]any{"children": children}
	if p, ok := scoped[t.ParentTaskID]; ok && p.TaskKey != key {
		body["parent"] = p.TaskKey
	} else {
		t.ParentTaskID = ""
	}
	body["task"] = t
	attempts := list(attemptsByTask(f.Attempts)[key])
	body["attempts"] = attempts
	events := []Event{}
	add := func(at time.Time, kind, id, reason string) {
		if !at.IsZero() {
			events = append(events, Event{at, kind, id, reason})
		}
	}
	add(t.AcceptedAt, "accepted", "", "")
	add(t.QueuedAt, "queued", "", "")
	for _, a := range attempts {
		add(a.DispatchedAt, "dispatched", a.AttemptID, "")
		add(a.StartedAt, "started", a.AttemptID, "")
		add(a.EndedAt, "ended", a.AttemptID, a.Reason)
	}
	add(t.CompletedAt, "completed", "", "")
	slices.SortStableFunc(events, func(a, b Event) int { return a.At.Compare(b.At) })
	meta.Window = m.Window{Start: t.AcceptedAt.In(q.now.Location()), End: q.now}
	if !t.CompletedAt.IsZero() {
		meta.Window.End = t.CompletedAt.In(q.now.Location()).Add(time.Nanosecond)
	}
	body["timeline"], body["meta"] = events, meta
	return body, nil
}
