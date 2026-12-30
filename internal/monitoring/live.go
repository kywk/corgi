package monitoring

import (
	"slices"
	"time"
)

// Current uses live snapshots only for utilization. A deadline within riskLead
// (including overdue tasks) is considered at risk.
func Current(at time.Time, riskLead time.Duration, snapshots []Snapshot, f Facts) Live {
	l := Live{At: at, Agents: utilized(snapshots)}
	inactive := make(map[TaskKey]bool)
	for _, t := range f.Tasks {
		if t.Inactive {
			inactive[t.TaskKey] = true
		} else if t.activeAt(at) {
			l.addTask(t, riskLead)
		}
	}
	for _, a := range f.Attempts {
		if !inactive[a.TaskKey] && a.openAt(at) {
			l.addAttempt(a)
		}
	}
	for _, minutes := range []time.Duration{5, 15, 60} {
		l.Recent = append(l.Recent, Summarize(Window{at.Add(-minutes * time.Minute), at}, f))
	}
	return l
}

func utilized(snapshots []Snapshot) []Snapshot {
	agents := slices.Clone(snapshots)
	for i := range agents {
		a := &agents[i]
		a.Utilization = nil
		if a.Connected && a.Occupied >= 0 && a.Occupied <= a.Slots {
			a.Utilization = ratio(float64(a.Occupied), float64(a.Slots))
		}
	}
	return agents
}

// reached reports whether a recorded clock is no later than at.
func reached(clock, at time.Time) bool { return !clock.IsZero() && !clock.After(at) }

func (t TaskFact) activeAt(at time.Time) bool {
	return reached(t.AcceptedAt, at) && t.CompletedAt.IsZero()
}

func (a AttemptFact) openAt(at time.Time) bool {
	return reached(a.DispatchedAt, at) && a.EndedAt.IsZero()
}

func (l *Live) addTask(t TaskFact, riskLead time.Duration) {
	l.ActiveTasks = append(l.ActiveTasks, t)
	if reached(t.QueuedAt, l.At) {
		l.Queued++
		l.LongestWaitSeconds = max(l.LongestWaitSeconds, l.At.Sub(t.QueuedAt).Seconds())
	}
	if reached(t.Deadline, l.At.Add(riskLead)) {
		l.TimeoutRisk = append(l.TimeoutRisk, t.TaskKey)
	}
}

func (l *Live) addAttempt(a AttemptFact) {
	a.Versions = a.Versions.Evidenced()
	if reached(a.StartedAt, l.At) {
		l.Running = append(l.Running, a)
	} else {
		l.Dispatched = append(l.Dispatched, a)
	}
}

func (v Versions) Evidenced() Versions {
	for _, field := range []*string{&v.Agent, &v.Skill, &v.Harness} {
		if *field == "" {
			*field = "unknown"
		}
	}
	return v
}
