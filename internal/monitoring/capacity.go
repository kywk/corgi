package monitoring

import (
	"slices"
	"time"
)

type change struct {
	at          time.Time
	slots, used int
}

// MeasureCapacity expects continuous evidence per visible agent, including
// explicit offline intervals. Gaps and overlaps invalidate the entire estimate.
func MeasureCapacity(w Window, intervals []CapacityInterval) Capacity {
	events, ok := capacityChanges(w, intervals)
	if !ok {
		return Capacity{MissingReason: "incomplete_capacity"}
	}
	m := meter{Capacity: Capacity{Observations: len(events) / 2}}
	prev := w.Start
	for _, e := range events {
		if seconds := e.at.Sub(prev).Seconds(); seconds > 0 {
			m.elapse(seconds)
		}
		m.slots += e.slots
		m.used += e.used
		prev = e.at
	}
	c := m.Capacity
	c.BusyRate = ratio(c.OccupiedSlotSeconds, c.SlotSeconds)
	if c.BusyRate == nil {
		return Capacity{MissingReason: "no_online_capacity"}
	}
	// Idle slot-seconds divided by the time-weighted mean online slot count.
	c.AverageIdleSeconds = ratio(c.SlotSeconds-c.OccupiedSlotSeconds, c.SlotSeconds/m.online)
	return c
}

// capacityChanges returns slot changes in time order, or false when any agent
// lacks valid evidence for the whole window.
func capacityChanges(w Window, intervals []CapacityInterval) ([]change, bool) {
	byAgent := map[AgentKey][]CapacityInterval{}
	for _, i := range intervals {
		if !i.Start.Before(w.End) || !i.End.After(w.Start) {
			continue
		}
		if !i.valid() {
			return nil, false
		}
		byAgent[i.Agent] = append(byAgent[i.Agent], i)
	}
	var events []change
	for _, rows := range byAgent {
		next, ok := agentChanges(w, rows)
		if !ok {
			return nil, false
		}
		events = append(events, next...)
	}
	slices.SortFunc(events, func(a, b change) int { return a.at.Compare(b.at) })
	return events, len(byAgent) > 0
}

func (i CapacityInterval) valid() bool {
	if !i.Complete || !i.End.After(i.Start) || i.Occupied < 0 || i.Slots < i.Occupied {
		return false
	}
	if i.Online {
		return i.Slots > 0
	}
	return i.Occupied == 0
}

func agentChanges(w Window, rows []CapacityInterval) ([]change, bool) {
	slices.SortFunc(rows, func(a, b CapacityInterval) int { return a.Start.Compare(b.Start) })
	var events []change
	cursor := w.Start
	for _, i := range rows {
		start, end := i.Start, i.End
		if start.Before(w.Start) {
			start = w.Start
		}
		if end.After(w.End) {
			end = w.End
		}
		if !cursor.Equal(start) {
			return nil, false
		}
		cursor = end
		if i.Online {
			events = append(events, change{start, i.Slots, i.Occupied}, change{end, -i.Slots, -i.Occupied})
		}
	}
	return events, cursor.Equal(w.End)
}

// meter accumulates time-weighted load while the slot counts stay constant.
type meter struct {
	Capacity
	slots, used  int
	high, online float64
	saturated    bool
}

func (m *meter) elapse(seconds float64) {
	m.PeakConcurrency = max(m.PeakConcurrency, m.used)
	m.SlotSeconds += seconds * float64(m.slots)
	m.OccupiedSlotSeconds += seconds * float64(m.used)
	if m.slots > 0 {
		m.online += seconds
	}
	full := m.slots > 0 && m.slots == m.used
	if full {
		m.SaturatedSeconds += seconds
		if !m.saturated {
			m.SaturationPeriods++
		}
	}
	m.saturated = full
	if float64(m.used) > 0.9*float64(m.slots) {
		m.high += seconds
		m.LongestHighLoadSeconds = max(m.LongestHighLoadSeconds, m.high)
	} else {
		m.high = 0
	}
}
