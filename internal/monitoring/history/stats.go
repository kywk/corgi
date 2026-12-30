package history

import (
	"cmp"
	"slices"
	"time"

	m "github.com/whippet/corgi/internal/monitoring"
)

type histogram map[int64]int

func rate(n, d int) m.Rate {
	r := m.Rate{Numerator: n, Denominator: d}
	if d > 0 {
		v := float64(n) / float64(d)
		r.Value = &v
	}
	return r
}

// Keep integer bins until the final conversion. Queue bins are already in ms.
func (h histogram) distribution(total int, scale float64) m.Distribution {
	keys := make([]int64, 0, len(h))
	n := 0
	for k, count := range h {
		keys = append(keys, k)
		n += count
	}
	d := m.Distribution{Coverage: rate(n, total)}
	if n == 0 {
		return d
	}
	slices.Sort(keys)
	cumulative := 0
	var sum float64
	for _, k := range keys {
		cumulative += h[k]
		sum += float64(k) * float64(h[k])
		v := float64(k) / scale
		if d.P50MS == nil && cumulative*100 >= n*50 {
			d.P50MS = &v
		}
		if d.P95MS == nil && cumulative*100 >= n*95 {
			d.P95MS = &v
		}
		if d.P99MS == nil && cumulative*100 >= n*99 {
			d.P99MS = &v
		}
	}
	d.TotalMS = sum / scale
	avg := d.TotalMS / float64(n)
	d.AverageMS = &avg
	return d
}

func failure(o m.Outcome) bool {
	return o == m.Failure || o == m.ExecutionTimeout || o == m.AttributedOffline
}

func result(r *m.Results, o m.Outcome, n int, agent bool) {
	switch o {
	case m.Success, m.Failure, m.ExecutionTimeout, m.AttributedOffline, m.GatewayError, m.QueueTimeout, m.Cancelled, m.AwaitingInput:
	default:
		o = m.Unknown
	}
	r.Outcomes[o] += n
	valid, success := r.Coverage.Numerator, r.Success.Numerator
	if o == m.Success {
		success += n
	}
	if o == m.Success || failure(o) || !agent && (o == m.GatewayError || o == m.QueueTimeout) {
		valid += n
	}
	r.Success = rate(success, valid)
	r.Failure = rate(valid-success, valid)
	r.Coverage = rate(valid, r.Coverage.Denominator+n)
}

type aggregate struct {
	m.Summary
	response, queue, duration histogram
	first                     m.Results
	// Only the last hour with a success can leave an ambiguous suffix.
	lastSuccess                time.Time
	successes, failures, later int
}

func (a *aggregate) add(b bin) {
	if a.response == nil {
		a.Summary = m.Summarize(m.Window{}, m.Facts{})
		a.response, a.queue, a.duration = histogram{}, histogram{}, histogram{}
		a.first.Outcomes = map[m.Outcome]int{}
	}
	switch b.basis {
	case "accepted":
		if b.External {
			a.ExternalCalls += b.samples
		} else {
			a.Delegations += b.samples
		}
	case "completed":
		a.addCompleted(b)
	case "dispatched":
		a.Attempts += b.samples
		if b.Retry {
			a.RetryRate.Numerator += b.samples
		}
		if b.Reassigned {
			a.ReassignmentRate.Numerator += b.samples
		}
	case "ended":
		a.addEnded(b)
	}
}

func (a *aggregate) addCompleted(b bin) {
	a.Completed += b.samples
	result(&a.Target, b.Outcome, b.samples, false)
	if b.External {
		result(&a.Service, b.Outcome, b.samples, false)
	}
	if b.duration != nil {
		a.response[*b.duration] += b.samples
	}
	if b.Queue != nil && *b.Queue >= 0 {
		a.queue[*b.Queue] += b.samples
	}
}

// addEnded relies on binsSQL delivering successes before failures for each hour.
func (a *aggregate) addEnded(b bin) {
	result(&a.Agent, b.Outcome, b.samples, true)
	if b.First {
		result(&a.first, b.Outcome, b.samples, true)
	}
	if b.duration != nil {
		a.duration[*b.duration] += b.samples
	}
	if b.Outcome == m.Success {
		if !a.lastSuccess.Equal(b.at) {
			a.lastSuccess, a.successes, a.failures, a.later = b.at, 0, 0, 0
		}
		a.successes += b.samples
	}
	if failure(b.Outcome) {
		if a.lastSuccess.Equal(b.at) {
			a.failures += b.samples
		} else {
			a.later += b.samples
		}
		a.FailureReasons[cmp.Or(b.Reason, string(b.Outcome))] += b.samples
	}
}

// replay consumes one ordered attempt of the final success hour.
func (a *aggregate) replay(b bin) {
	if !a.lastSuccess.Equal(b.at) {
		return
	}
	if b.Outcome == m.Success {
		a.successes--
		a.ConsecutiveFailures = 0
	} else {
		a.failures--
		a.ConsecutiveFailures++
	}
}

func (a *aggregate) summary(w m.Window, updated time.Time) m.Summary {
	if a == nil {
		return m.Summarize(w, m.Facts{UpdatedAt: updated})
	}
	s := a.Summary
	s.Window, s.TimeZone, s.UpdatedAt = w, w.Start.Location().String(), updated
	s.CompletedPerHour = float64(s.Completed) / w.End.Sub(w.Start).Hours()
	s.RetryRate = rate(s.RetryRate.Numerator, s.Attempts)
	s.ReassignmentRate = rate(s.ReassignmentRate.Numerator, s.Attempts)
	s.FirstSuccessRate = a.first.Success
	s.Response = a.response.distribution(s.Completed, 1000)
	s.Queue = a.queue.distribution(s.Completed, 1)
	s.AttemptDuration = a.duration.distribution(s.Agent.Coverage.Denominator, 1000)
	s.ConsecutiveFailures += a.later
	return s
}
