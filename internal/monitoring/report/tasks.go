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
		if !validOutcome(a.Outcome) {
			a.Outcome = m.Unknown
		}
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
	byTask := attemptsByTask(f.Attempts)
	out := []TaskRecord{}
	for _, t := range f.Tasks {
		aa := byTask[t.TaskKey]
		if q.unit == "attempt" {
			for _, a := range aa {
				at := a.DispatchedAt
				if q.basis == "endedAt" {
					at = a.EndedAt
				}
				if contains(q.Window, at) {
					out = append(out, TaskRecord{t, []m.AttemptFact{a}})
				}
			}
		} else {
			at := t.AcceptedAt
			if q.basis == "completedAt" {
				at = t.CompletedAt
			}
			if contains(q.Window, at) {
				out = append(out, TaskRecord{t, list(aa)})
			}
		}
	}
	field := strings.TrimPrefix(q.sort, "-")
	slices.SortFunc(out, func(a, b TaskRecord) int {
		x, y := a.Task, b.Task
		var u, v m.AttemptFact
		if q.unit == "attempt" {
			u, v = a.Attempts[0], b.Attempts[0]
		}
		var n int
		switch field {
		case "taskId":
			n = cmp.Compare(x.TaskID, y.TaskID)
		case "projectId":
			n = cmp.Compare(x.ProjectID, y.ProjectID)
		case "workspaceId":
			n = cmp.Compare(x.WorkspaceID, y.WorkspaceID)
		case "target":
			n = cmp.Compare(x.Target, y.Target)
		case "outcome":
			n = cmp.Compare(x.Outcome, y.Outcome)
			if q.unit == "attempt" {
				n = cmp.Compare(u.Outcome, v.Outcome)
			}
		case "acceptedAt":
			n = x.AcceptedAt.Compare(y.AcceptedAt)
		case "completedAt":
			n = x.CompletedAt.Compare(y.CompletedAt)
		case "queueMs":
			n = compareOptional(x.QueueMS, y.QueueMS)
		case "attemptId":
			n = cmp.Compare(u.AttemptID, v.AttemptID)
		case "agentId":
			n = cmp.Compare(u.Agent.AgentID, v.Agent.AgentID)
		case "reason":
			n = cmp.Compare(u.Reason, v.Reason)
		case "dispatchedAt":
			n = u.DispatchedAt.Compare(v.DispatchedAt)
		case "startedAt":
			n = u.StartedAt.Compare(v.StartedAt)
		case "endedAt":
			n = u.EndedAt.Compare(v.EndedAt)
		}
		if strings.HasPrefix(q.sort, "-") {
			n = -n
		}
		return cmp.Or(n, cmp.Compare(x.WorkspaceID, y.WorkspaceID), cmp.Compare(x.ProjectID, y.ProjectID),
			cmp.Compare(x.TaskID, y.TaskID), cmp.Compare(u.AttemptID, v.AttemptID))
	})
	return out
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
	if !validOutcome(t.Outcome) {
		t.Outcome = m.Unknown
	}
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
