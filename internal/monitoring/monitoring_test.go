package monitoring

import (
	"fmt"
	"testing"
	"time"
)

var start = time.Date(2026, 12, 25, 15, 59, 0, 0, time.UTC)

func TestMidnightAttribution(t *testing.T) {
	end := start.Add(4 * time.Minute)
	w := Window{start, end.Add(time.Minute)}
	f := Facts{
		Tasks:    []TaskFact{{AcceptedAt: start, CompletedAt: end, Outcome: Success}},
		Attempts: []AttemptFact{{DispatchedAt: start, EndedAt: end}},
		Capacity: []CapacityInterval{{Window: Window{start, end}, Online: true, Complete: true, Slots: 1, Occupied: 1}, {Window: Window{end, w.End}, Online: true, Complete: true, Slots: 1}},
	}
	days, err := Series(w, "day", "", f)
	if err != nil || len(days) != 2 {
		t.Fatal(days, err)
	}
	a, b := days[0], days[1]
	if a.ExternalCalls != 1 || a.Attempts != 1 || a.Completed != 0 || a.Capacity.OccupiedSlotSeconds != 60 || a.Response.P95MS != nil {
		t.Fatal(a)
	}
	if b.ExternalCalls != 0 || b.Attempts != 0 || b.Completed != 1 || b.Capacity.OccupiedSlotSeconds != 180 || *b.Response.AverageMS != 240000 || b.AttemptDuration.TotalMS != 240000 || b.Agent.Success.Value != nil || b.Agent.Outcomes[Unknown] != 1 {
		t.Fatal(b)
	}
	hours, err := Series(w, "hour", "", f)
	if err != nil {
		t.Fatal(err)
	}
	cells := Heatmap(hours, true)
	if len(cells) != 2 || cells[0].Hour != 23 || cells[1].Hour != 0 || *cells[1].BusyRate != .75 {
		t.Fatal(cells)
	}
	today, prev, err := Periods("today", "", w.End, Window{})
	if err != nil || !today.Start.Equal(start.Add(time.Minute)) || !prev.End.Equal(w.End.Add(-24*time.Hour)) {
		t.Fatal(today, prev, err)
	}
}

func TestDelegationAndReroute(t *testing.T) {
	w := Window{start, start.Add(time.Hour)}
	f := Facts{}
	for i := range 6 {
		k := TaskKey{TaskID: fmt.Sprint(i)}
		task := TaskFact{TaskKey: k, AcceptedAt: start, CompletedAt: start.Add(time.Minute), Outcome: Success, Target: "group"}
		if i != 0 {
			task.ParentTaskID = "0"
		}
		f.Tasks = append(f.Tasks, task)
		f.Attempts = append(f.Attempts, AttemptFact{TaskKey: k, First: true, Agent: AgentKey{AgentID: "a"}, DispatchedAt: start, EndedAt: start.Add(time.Second), Outcome: Success})
	}
	s := Summarize(w, f)
	if s.ExternalCalls != 1 || s.Delegations != 5 || s.Attempts != 6 {
		t.Fatal(s)
	}
	f.Attempts[0].Outcome = Failure
	f.Attempts = append(f.Attempts, AttemptFact{TaskKey: f.Tasks[0].TaskKey, Agent: AgentKey{AgentID: "b"}, DispatchedAt: start.Add(time.Second), EndedAt: start.Add(2 * time.Second), Retry: true, Reassigned: true, Outcome: Success})
	s = Summarize(w, f)
	if s.Service.Success.Numerator != 1 || s.Target.Success.Numerator != 6 || s.Agent.Failure.Numerator != 1 || *s.FirstSuccessRate.Value != 5.0/6 || *s.ReassignmentRate.Value != 1.0/7 || s.RetryRate.Numerator != 1 {
		t.Fatal(s)
	}
	rows := ByAgent(w, Window{}, f, true, true)
	if len(rows) != 2 || rows[0].Current.Agent.Failure.Numerator != 1 || rows[1].Current.Agent.Success.Numerator != 1 || rows[1].Versions.Skill != "unknown" || rows[0].Target != "group" {
		t.Fatal(rows)
	}
}

func TestAttributionAndPercentiles(t *testing.T) {
	w := Window{start, start.Add(time.Hour)}
	f := Facts{}
	for i, o := range []Outcome{Success, Success, Success, Success, Success, Success, Success, Success, ExecutionTimeout, AttributedOffline, Cancelled, Unknown, GatewayError, AwaitingInput, QueueTimeout} {
		f.Attempts = append(f.Attempts, AttemptFact{DispatchedAt: start, EndedAt: start.Add(time.Duration(i+1) * time.Second), Outcome: o})
	}
	s := Summarize(w, f)
	if *s.Agent.Success.Value != .8 || *s.Agent.Failure.Value != .2 || s.Agent.Coverage.Numerator != 10 || s.Agent.Outcomes[Cancelled] != 1 || s.Agent.Outcomes[Unknown] != 1 {
		t.Fatal(s.Agent)
	}
	if *s.AttemptDuration.P50MS != 8000 || *s.AttemptDuration.P95MS != 15000 || *s.AttemptDuration.P99MS != 15000 {
		t.Fatal(s.AttemptDuration)
	}
	if hints := Insights(w, f, true); len(hints) != 1 || hints[0].Code != "insufficient_samples" {
		t.Fatal(hints)
	}
}

func TestWeightedCapacity(t *testing.T) {
	mid := start.Add(5 * time.Minute)
	w := Window{start, mid.Add(5 * time.Minute)}
	first := CapacityInterval{Window: Window{start, mid}, Online: true, Complete: true, Slots: 2, Occupied: 2}
	second := first
	second.Window = Window{mid, w.End}
	second.Slots = 4
	f := Facts{Capacity: []CapacityInterval{second, first}}
	c := MeasureCapacity(w, f.Capacity)
	if *c.BusyRate != 2.0/3 || c.SaturatedSeconds != 300 || c.PeakConcurrency != 2 || *c.AverageIdleSeconds != 200 {
		t.Fatal(c)
	}
	if MeasureCapacity(w, []CapacityInterval{first}).BusyRate != nil || MeasureCapacity(w, []CapacityInterval{first, first, second}).BusyRate != nil {
		t.Fatal("gap or overlap accepted")
	}
	idle := first
	idle.Window = w
	idle.Occupied = 0
	if GroupImbalance(w, []Facts{f, {Capacity: []CapacityInterval{idle}}}, .5) == nil {
		t.Fatal("missing imbalance")
	}
}

func TestLiveAndThresholds(t *testing.T) {
	w := Window{start, start.Add(10 * time.Minute)}
	f := Facts{Capacity: []CapacityInterval{{Window: w, Slots: 1, Occupied: 1, Online: true, Complete: true}},
		Tasks:    []TaskFact{{AcceptedAt: start, QueuedAt: start, Deadline: w.End.Add(time.Second)}},
		Attempts: []AttemptFact{{DispatchedAt: start.Add(-time.Hour), EndedAt: start.Add(-time.Hour + time.Second), Outcome: Success}},
	}
	for i := range 30 {
		a := AttemptFact{DispatchedAt: start, EndedAt: start.Add(time.Duration(i+3) * time.Second), Outcome: Success}
		if i >= 27 {
			a.Outcome = Failure
		}
		f.Attempts = append(f.Attempts, a)
	}
	live := Current(w.End, time.Minute, []Snapshot{{Connected: true, Slots: 2, Occupied: 1}}, f)
	if live.Queued != 1 || len(live.TimeoutRisk) != 1 || *live.Agents[0].Utilization != .5 || live.Recent[0].Completed != 0 || live.Recent[1].Attempts != 30 {
		t.Fatal(live)
	}
	hints := Insights(w, f, true)
	if len(hints) != 5 || hints[0].Severity != "warning" || hints[1].Code != "consecutive_failures" || hints[2].Code != "high_p95" || hints[3].Code != "long_queue" || hints[4].Code != "high_load" {
		t.Fatal(hints)
	}
	f.Attempts[1].Outcome = Failure
	if h := Insights(w, f, true); len(h) != 5 || h[0].Severity != "critical" {
		t.Fatal(h)
	}
}
