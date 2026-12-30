package monitoring

import (
	"slices"
	"strings"
	"time"
)

// Overlaps treats both windows as half-open.
func (w Window) Overlaps(o Window) bool { return w.Start.Before(o.End) && w.End.After(o.Start) }

func (w Window) contains(t time.Time) bool {
	return !t.IsZero() && !t.Before(w.Start) && t.Before(w.End)
}

func ratio(n, d float64) *float64 {
	if d <= 0 {
		return nil
	}
	v := n / d
	return &v
}

func rate(n, d int) Rate { return Rate{n, d, ratio(float64(n), float64(d))} }

type samples []float64

func (s *samples) add(start, end time.Time) {
	if !start.IsZero() && !end.Before(start) {
		*s = append(*s, end.Sub(start).Seconds()*1000)
	}
}

// Exact nearest rank over all valid observations, never over bucket percentiles.
func (s samples) distribution(total int) Distribution {
	n := len(s)
	d := Distribution{Coverage: rate(n, total)}
	if n == 0 {
		return d
	}
	slices.Sort(s)
	for _, v := range s {
		d.TotalMS += v
	}
	rank := func(p int) *float64 { v := s[(p*n-1)/100]; return &v }
	d.AverageMS = ratio(d.TotalMS, float64(n))
	d.P50MS, d.P95MS, d.P99MS = rank(50), rank(95), rank(99)
	return d
}

func normalize(o Outcome) Outcome {
	switch o {
	case Success, Failure, ExecutionTimeout, AttributedOffline, Cancelled, GatewayError, AwaitingInput, QueueTimeout:
		return o
	}
	return Unknown
}

func agentFailure(o Outcome) bool {
	return o == Failure || o == ExecutionTimeout || o == AttributedOffline
}

type counts map[Outcome]int

func (c counts) results(agent bool) Results {
	var total, valid int
	for o, n := range c {
		total += n
		if o == Success || agentFailure(o) || (!agent && (o == GatewayError || o == QueueTimeout)) {
			valid += n
		}
	}
	return Results{rate(c[Success], valid), rate(valid-c[Success], valid), rate(valid, total), c}
}

func endedAttempts(w Window, facts Facts) []*AttemptFact {
	// Sort references only. The caller may reuse the original order for other windows.
	var ended []*AttemptFact
	for i := range facts.Attempts {
		a := &facts.Attempts[i]
		if w.contains(a.EndedAt) {
			ended = append(ended, a)
		}
	}
	slices.SortFunc(ended, func(a, b *AttemptFact) int {
		if c := a.EndedAt.Compare(b.EndedAt); c != 0 {
			return c
		}
		return strings.Compare(a.AttemptID, b.AttemptID)
	})
	return ended
}

// Summarize uses dispatches for retry and reassignment rates. First success
// uses attributable first attempts ending in the window, even after rerouting.
func Summarize(w Window, f Facts) Summary {
	return summarize(w, f, endedAttempts(w, f))
}

func summarize(w Window, f Facts, ended []*AttemptFact) Summary {
	s := Summary{TimeZone: w.Start.Location().String(), Window: w, UpdatedAt: f.UpdatedAt, CompleteSince: f.CompleteSince, FailureReasons: map[string]int{}}
	s.summarizeTasks(w, f.Tasks)
	s.summarizeAttempts(w, f.Attempts, ended)
	s.Capacity = MeasureCapacity(w, f.Capacity)
	return s
}

func (s *Summary) summarizeTasks(w Window, tasks []TaskFact) {
	service, target := counts{}, counts{}
	var response, queue samples
	for _, t := range tasks {
		external := t.ParentTaskID == ""
		if w.contains(t.AcceptedAt) {
			if external {
				s.ExternalCalls++
			} else {
				s.Delegations++
			}
		}
		if !w.contains(t.CompletedAt) {
			continue
		}
		s.Completed++
		o := normalize(t.Outcome)
		target[o]++
		if external {
			service[o]++
		}
		response.add(t.AcceptedAt, t.CompletedAt)
		if t.QueueMS != nil && *t.QueueMS >= 0 {
			queue = append(queue, float64(*t.QueueMS))
		}
	}
	if hours := w.End.Sub(w.Start).Hours(); hours > 0 {
		s.CompletedPerHour = float64(s.Completed) / hours
	}
	s.Service, s.Target = service.results(false), target.results(false)
	s.Response, s.Queue = response.distribution(s.Completed), queue.distribution(s.Completed)
}

func (s *Summary) summarizeAttempts(w Window, attempts []AttemptFact, ended []*AttemptFact) {
	var retries, moves int
	for i := range attempts {
		a := &attempts[i]
		if !w.contains(a.DispatchedAt) {
			continue
		}
		s.Attempts++
		if a.Retry {
			retries++
		}
		if a.Reassigned {
			moves++
		}
	}
	s.RetryRate, s.ReassignmentRate = rate(retries, s.Attempts), rate(moves, s.Attempts)

	agent, first := counts{}, counts{}
	var duration samples
	for _, a := range ended {
		o := normalize(a.Outcome)
		agent[o]++
		if a.First {
			first[o]++
		}
		duration.add(a.DispatchedAt, a.EndedAt)
		if o == Success {
			s.ConsecutiveFailures = 0
		}
		if agentFailure(o) {
			s.ConsecutiveFailures++
			reason := a.Reason
			if reason == "" {
				reason = string(o)
			}
			s.FailureReasons[reason]++
		}
	}
	s.Agent = agent.results(true)
	s.FirstSuccessRate = first.results(true).Success
	s.AttemptDuration = duration.distribution(len(ended))
}

// ByAgent compares identical windows without assigning a task's final outcome
// to any upstream. Entry/version splits cannot claim whole-agent capacity.
func ByAgent(current, previous Window, f Facts, byEntry, byVersion bool) []Breakdown {
	tasks := map[TaskKey]*TaskFact{}
	if byEntry {
		tasks = indexTasks(f.Tasks)
	}
	capacity := f.Capacity
	if byEntry || byVersion {
		capacity = nil
	}
	groups := map[BreakdownKey]*Facts{}
	var order []BreakdownKey
	group := func(k BreakdownKey) *Facts {
		if groups[k] == nil {
			order = append(order, k)
			groups[k] = &Facts{UpdatedAt: f.UpdatedAt, CompleteSince: f.CompleteSince}
		}
		return groups[k]
	}
	for _, a := range f.Attempts {
		if a.touches(current) || a.touches(previous) {
			g := group(a.breakdown(tasks, byEntry, byVersion))
			g.Attempts = append(g.Attempts, a)
		}
	}
	for _, c := range capacity {
		if c.Overlaps(current) || c.Overlaps(previous) {
			g := group(BreakdownKey{Agent: c.Agent})
			g.Capacity = append(g.Capacity, c)
		}
	}
	out := make([]Breakdown, 0, len(order))
	for _, k := range order {
		out = append(out, Breakdown{k, Compare(current, previous, *groups[k])})
	}
	return out
}

func indexTasks(tasks []TaskFact) map[TaskKey]*TaskFact {
	index := make(map[TaskKey]*TaskFact, len(tasks))
	for i := range tasks {
		index[tasks[i].TaskKey] = &tasks[i]
	}
	return index
}

func (a AttemptFact) touches(w Window) bool {
	return w.contains(a.DispatchedAt) || w.contains(a.EndedAt)
}

func (a AttemptFact) breakdown(tasks map[TaskKey]*TaskFact, byEntry, byVersion bool) BreakdownKey {
	k := BreakdownKey{Agent: a.Agent}
	if byEntry {
		k.ProjectID = a.ProjectID
		if t := tasks[a.TaskKey]; t != nil {
			k.Target, k.Revision = t.Target, t.Revision
		}
	}
	if byVersion {
		k.Versions = a.Versions.Evidenced()
	}
	return k
}
