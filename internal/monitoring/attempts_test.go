package monitoring

import (
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"
)

func TestAttemptOrderAndWindow(t *testing.T) {
	w := Window{start, start.Add(time.Hour)}
	f := Facts{}
	add := func(id string, at time.Time, outcome Outcome) {
		f.Attempts = append(f.Attempts, AttemptFact{
			TaskKey: TaskKey{TaskID: id}, AttemptID: id, Outcome: outcome,
			DispatchedAt: start.Add(-time.Second), EndedAt: at,
		})
	}
	add("z", w.End, Success)
	add("d", start, Failure)
	add("a", start, Failure)
	add("c", start, AttributedOffline)
	add("b", start, Success)
	add("e", start.Add(time.Minute), Cancelled)
	add("f", start.Add(time.Minute), ExecutionTimeout)
	before := slices.Clone(f.Attempts)
	s := Summarize(w, f)
	if s.Attempts != 0 || s.ConsecutiveFailures != 3 || s.AttemptDuration.Coverage.Denominator != 6 {
		t.Fatal(s)
	}
	var streak []TaskKey
	for _, insight := range Insights(w, f, true) {
		if insight.Code == "consecutive_failures" {
			streak = insight.Tasks
		}
	}
	if !slices.Equal(streak, []TaskKey{{TaskID: "c"}, {TaskID: "d"}, {TaskID: "f"}}) {
		t.Fatal(streak)
	}
	if !reflect.DeepEqual(before, f.Attempts) {
		t.Fatal("changed source order")
	}
}

func BenchmarkAttemptSummary(b *testing.B) {
	w := Window{start, start.Add(time.Hour)}
	f := Facts{}
	for i := range 10000 {
		f.Attempts = append(f.Attempts, AttemptFact{
			AttemptID: fmt.Sprint(i), DispatchedAt: start, Outcome: Failure,
			EndedAt: start.Add(time.Duration(i*7919%10000) * time.Millisecond),
		})
	}
	b.ReportAllocs()
	for b.Loop() {
		Summarize(w, f)
	}
}
