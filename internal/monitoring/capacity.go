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
	missing := Capacity{MissingReason: "incomplete_capacity"}
	byAgent := map[AgentKey][]CapacityInterval{}
	for _, i := range intervals {
		if !i.Start.Before(w.End) || !i.End.After(w.Start) {
			continue
		}
		if !i.Complete || !i.End.After(i.Start) || i.Occupied < 0 || i.Slots < i.Occupied ||
			(i.Online && i.Slots == 0) || (!i.Online && i.Occupied != 0) {
			return missing
		}
		byAgent[i.Agent] = append(byAgent[i.Agent], i)
	}
	if len(byAgent) == 0 {
		return missing
	}
	var events []change
	for _, rows := range byAgent {
		slices.SortFunc(rows, func(a, b CapacityInterval) int { return a.Start.Compare(b.Start) })
		cursor := w.Start
		for _, i := range rows {
			if i.Start.Before(w.Start) {
				i.Start = w.Start
			}
			if i.End.After(w.End) {
				i.End = w.End
			}
			if !cursor.Equal(i.Start) {
				return missing
			}
			cursor = i.End
			if i.Online {
				events = append(events, change{i.Start, i.Slots, i.Occupied}, change{i.End, -i.Slots, -i.Occupied})
			}
		}
		if !cursor.Equal(w.End) {
			return missing
		}
	}
	slices.SortFunc(events, func(a, b change) int { return a.at.Compare(b.at) })
	c := Capacity{Observations: len(events) / 2}
	var slots, used int
	var high, online float64
	var saturated bool
	prev := w.Start
	for _, e := range events {
		seconds := e.at.Sub(prev).Seconds()
		if seconds > 0 {
			c.PeakConcurrency = max(c.PeakConcurrency, used)
			c.SlotSeconds += seconds * float64(slots)
			c.OccupiedSlotSeconds += seconds * float64(used)
			if slots > 0 {
				online += seconds
			}
			full := slots > 0 && slots == used
			if full {
				c.SaturatedSeconds += seconds
				if !saturated {
					c.SaturationPeriods++
				}
			}
			saturated = full
			if float64(used) > 0.9*float64(slots) {
				high += seconds
				c.LongestHighLoadSeconds = max(c.LongestHighLoadSeconds, high)
			} else {
				high = 0
			}
		}
		slots += e.slots
		used += e.used
		prev = e.at
	}
	c.BusyRate = ratio(c.OccupiedSlotSeconds, c.SlotSeconds)
	if c.BusyRate == nil {
		return Capacity{MissingReason: "no_online_capacity"}
	}
	// Idle slot-seconds divided by the time-weighted mean online slot count.
	c.AverageIdleSeconds = ratio(c.SlotSeconds-c.OccupiedSlotSeconds, c.SlotSeconds/online)
	return c
}
