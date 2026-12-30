package monitoring

import "time"

// Insights evaluates one scope. Use agent=true for an upstream agent and
// false for external service quality. Supply the preceding seven days too.
func Insights(w Window, f Facts, agent bool) []Insight {
	ended := endedAttempts(w, f)
	s := summarize(w, f, ended)
	baseline := Window{w.Start.AddDate(0, 0, -7), w.Start}
	b := Summarize(baseline, f)

	i := insights{window: w}
	if agent {
		found := attemptEvidence(ended, slowerThan(b.AttemptDuration))
		i.success("agentSuccess", s.Agent.Success, found.failed)
		i.streak(found.streak)
		i.latency("attemptMs", s.AttemptDuration, b.AttemptDuration, baseline, found.slow)
	} else {
		failed, slow := taskEvidence(w, f, slowerThan(b.Response))
		i.success("serviceSuccess", s.Service.Success, failed)
		i.latency("responseMs", s.Response, b.Response, baseline, slow)
	}
	i.queue(f.Tasks)
	i.capacity(s.Capacity, activeTasks(w, f))
	return i.found
}

// insights collects findings in the order in which they are reported.
type insights struct {
	window Window
	found  []Insight
}

func (i *insights) add(code, severity, metric string, n int, value, threshold float64, keys []TaskKey) {
	i.found = append(i.found, Insight{Code: code, Severity: severity, Metric: metric, Window: i.window, Samples: n, Value: value, Threshold: threshold, Tasks: keys})
}

func (i *insights) success(metric string, r Rate, failed []TaskKey) {
	switch n := r.Denominator; {
	case n < 30:
		i.add("insufficient_samples", "info", metric, n, float64(n), 30, failed)
	case *r.Value < .90:
		i.add("low_success", "critical", metric, n, *r.Value, .90, failed)
	case *r.Value < .95:
		i.add("low_success", "warning", metric, n, *r.Value, .95, failed)
	}
}

func (i *insights) streak(keys []TaskKey) {
	if n := len(keys); n >= 3 {
		i.add("consecutive_failures", "warning", "consecutiveFailures", n, float64(n), 3, keys)
	}
}

func (i *insights) latency(metric string, now, before Distribution, baseline Window, slow []TaskKey) {
	if now.P95MS == nil || before.P95MS == nil || *now.P95MS <= 2*(*before.P95MS) {
		return
	}
	i.add("high_p95", "warning", metric, now.Coverage.Numerator, *now.P95MS, 2*(*before.P95MS), slow)
	i.found[len(i.found)-1].Baseline = &baseline
}

func (i *insights) queue(tasks []TaskFact) {
	var waiting []TaskKey
	var longest float64
	for _, t := range tasks {
		if t.Inactive || !t.CompletedAt.IsZero() || t.QueuedAt.IsZero() {
			continue
		}
		if wait := i.window.End.Sub(t.QueuedAt); wait > time.Minute {
			waiting = append(waiting, t.TaskKey)
			longest = max(longest, wait.Seconds())
		}
	}
	if len(waiting) > 0 {
		i.add("long_queue", "warning", "waitSeconds", len(waiting), longest, 60, waiting)
	}
}

func (i *insights) capacity(c Capacity, active []TaskKey) {
	if c.LongestHighLoadSeconds >= 600 {
		i.add("high_load", "warning", "highLoadSeconds", c.Observations, c.LongestHighLoadSeconds, 600, active)
	}
	if c.SaturationPeriods >= 2 {
		i.add("repeated_saturation", "warning", "saturationPeriods", c.SaturationPeriods, float64(c.SaturationPeriods), 2, active)
	}
}

// slowerThan reports spans over twice the baseline P95. Unknown starts never match.
func slowerThan(baseline Distribution) func(start, end time.Time) bool {
	return func(start, end time.Time) bool {
		return baseline.P95MS != nil && !start.IsZero() && end.Sub(start).Seconds()*1000 > 2*(*baseline.P95MS)
	}
}

func taskEvidence(w Window, f Facts, slower func(start, end time.Time) bool) (failed, slow []TaskKey) {
	for _, t := range f.Tasks {
		if !w.contains(t.CompletedAt) {
			continue
		}
		if t.ParentTaskID == "" && (agentFailure(t.Outcome) || t.Outcome == GatewayError || t.Outcome == QueueTimeout) {
			failed = append(failed, t.TaskKey)
		}
		if slower(t.AcceptedAt, t.CompletedAt) {
			slow = append(slow, t.TaskKey)
		}
	}
	return failed, slow
}

type attemptFindings struct {
	failed, slow []TaskKey
	// streak holds the failures since the last success.
	streak []TaskKey
}

func attemptEvidence(ended []*AttemptFact, slower func(start, end time.Time) bool) attemptFindings {
	var out attemptFindings
	for _, a := range ended {
		if agentFailure(a.Outcome) {
			out.streak = append(out.streak, a.TaskKey)
			out.failed = append(out.failed, a.TaskKey)
		} else if a.Outcome == Success {
			out.streak = nil
		}
		if slower(a.DispatchedAt, a.EndedAt) {
			out.slow = append(out.slow, a.TaskKey)
		}
	}
	return out
}

// GroupImbalance compares fully observed members using a caller-selected
// maximum busy-rate spread. Missing members must not be silently dropped.
func GroupImbalance(w Window, members []Facts, maxSpread float64) *Insight {
	if len(members) < 2 {
		return nil
	}
	low, high := 1.0, 0.0
	var keys []TaskKey
	for _, f := range members {
		c := MeasureCapacity(w, f.Capacity)
		if c.BusyRate == nil {
			return nil
		}
		low = min(low, *c.BusyRate)
		high = max(high, *c.BusyRate)
		keys = append(keys, activeTasks(w, f)...)
	}
	if high-low <= maxSpread {
		return nil
	}
	return &Insight{Code: "group_imbalance", Severity: "warning", Metric: "busyRateSpread", Window: w, Samples: len(members), Value: high - low, Threshold: maxSpread, Tasks: keys}
}

func activeTasks(w Window, f Facts) []TaskKey {
	var active []TaskKey
	for _, a := range f.Attempts {
		if !a.DispatchedAt.IsZero() && a.DispatchedAt.Before(w.End) && (a.EndedAt.IsZero() || a.EndedAt.After(w.Start)) {
			active = append(active, a.TaskKey)
		}
	}
	return active
}
