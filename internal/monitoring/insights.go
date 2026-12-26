package monitoring

import "time"

// Insights evaluates one scope. Use agent=true for an upstream agent and
// false for external service quality. Supply the preceding seven days too.
func Insights(w Window, f Facts, agent bool) []Insight {
	ended := endedAttempts(w, f)
	s := summarize(w, f, ended)
	baseline := Window{w.Start.AddDate(0, 0, -7), w.Start}
	b := Summarize(baseline, f)
	r, d, bd := s.Service.Success, s.Response, b.Response
	unit, latency := "serviceSuccess", "responseMs"
	if agent {
		r, d, bd = s.Agent.Success, s.AttemptDuration, b.AttemptDuration
		unit, latency = "agentSuccess", "attemptMs"
	}
	var out []Insight
	add := func(code, severity, metric string, n int, value, threshold float64, keys []TaskKey) {
		out = append(out, Insight{Code: code, Severity: severity, Metric: metric, Window: w, Samples: n, Value: value, Threshold: threshold, Tasks: keys})
	}
	var failed, slow, streak, waiting []TaskKey
	var longest float64
	for _, t := range f.Tasks {
		if w.contains(t.CompletedAt) {
			if t.ParentTaskID == "" && !agent && (agentFailure(t.Outcome) || t.Outcome == GatewayError || t.Outcome == QueueTimeout) {
				failed = append(failed, t.TaskKey)
			}
			if !agent && !t.AcceptedAt.IsZero() && bd.P95MS != nil && t.CompletedAt.Sub(t.AcceptedAt).Seconds()*1000 > 2*(*bd.P95MS) {
				slow = append(slow, t.TaskKey)
			}
		}
		if !t.Inactive && t.CompletedAt.IsZero() && !t.QueuedAt.IsZero() && w.End.Sub(t.QueuedAt) > time.Minute {
			waiting = append(waiting, t.TaskKey)
			longest = max(longest, w.End.Sub(t.QueuedAt).Seconds())
		}
	}
	for _, a := range ended {
		if agentFailure(a.Outcome) {
			streak = append(streak, a.TaskKey)
			if agent {
				failed = append(failed, a.TaskKey)
			}
		} else if a.Outcome == Success {
			streak = nil
		}
		if agent && !a.DispatchedAt.IsZero() && bd.P95MS != nil && a.EndedAt.Sub(a.DispatchedAt).Seconds()*1000 > 2*(*bd.P95MS) {
			slow = append(slow, a.TaskKey)
		}
	}
	active := activeTasks(w, f)
	if r.Denominator < 30 {
		add("insufficient_samples", "info", unit, r.Denominator, float64(r.Denominator), 30, failed)
	} else if *r.Value < 0.90 {
		add("low_success", "critical", unit, r.Denominator, *r.Value, .90, failed)
	} else if *r.Value < .95 {
		add("low_success", "warning", unit, r.Denominator, *r.Value, .95, failed)
	}
	if agent && len(streak) >= 3 {
		add("consecutive_failures", "warning", "consecutiveFailures", len(streak), float64(len(streak)), 3, streak)
	}
	if d.P95MS != nil && bd.P95MS != nil && *d.P95MS > 2*(*bd.P95MS) {
		add("high_p95", "warning", latency, d.Coverage.Numerator, *d.P95MS, 2*(*bd.P95MS), slow)
		out[len(out)-1].Baseline = &baseline
	}
	if len(waiting) > 0 {
		add("long_queue", "warning", "waitSeconds", len(waiting), longest, 60, waiting)
	}
	c := s.Capacity
	if c.LongestHighLoadSeconds >= 600 {
		add("high_load", "warning", "highLoadSeconds", c.Observations, c.LongestHighLoadSeconds, 600, active)
	}
	if c.SaturationPeriods >= 2 {
		add("repeated_saturation", "warning", "saturationPeriods", c.SaturationPeriods, float64(c.SaturationPeriods), 2, active)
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
