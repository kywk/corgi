package monitoring

import (
	"slices"
	"time"
)

// Current uses live snapshots only for utilization. A deadline within riskLead
// (including overdue tasks) is considered at risk.
func Current(at time.Time, riskLead time.Duration, snapshots []Snapshot, f Facts) Live {
	l := Live{At: at, Agents: slices.Clone(snapshots)}
	for i := range l.Agents {
		a := &l.Agents[i]
		a.Utilization = nil
		if a.Connected && a.Occupied >= 0 && a.Occupied <= a.Slots {
			a.Utilization = ratio(float64(a.Occupied), float64(a.Slots))
		}
	}
	inactive := make(map[TaskKey]bool)
	for _, t := range f.Tasks {
		if t.Inactive {
			inactive[t.TaskKey] = true
			continue
		}
		if t.AcceptedAt.IsZero() || t.AcceptedAt.After(at) || !t.CompletedAt.IsZero() {
			continue
		}
		l.ActiveTasks = append(l.ActiveTasks, t)
		if !t.QueuedAt.IsZero() && !t.QueuedAt.After(at) {
			l.Queued++
			l.LongestWaitSeconds = max(l.LongestWaitSeconds, at.Sub(t.QueuedAt).Seconds())
		}
		if !t.Deadline.IsZero() && !t.Deadline.After(at.Add(riskLead)) {
			l.TimeoutRisk = append(l.TimeoutRisk, t.TaskKey)
		}
	}
	for _, a := range f.Attempts {
		if a.EndedAt.IsZero() && !inactive[a.TaskKey] && !a.DispatchedAt.IsZero() && !a.DispatchedAt.After(at) {
			a.Versions = a.Versions.Evidenced()
			if !a.StartedAt.IsZero() && !a.StartedAt.After(at) {
				l.Running = append(l.Running, a)
			} else {
				l.Dispatched = append(l.Dispatched, a)
			}
		}
	}
	for _, minutes := range []time.Duration{5, 15, 60} {
		l.Recent = append(l.Recent, Summarize(Window{at.Add(-minutes * time.Minute), at}, f))
	}
	return l
}

func (v Versions) Evidenced() Versions {
	for _, field := range []*string{&v.Agent, &v.Skill, &v.Harness} {
		if *field == "" {
			*field = "unknown"
		}
	}
	return v
}
