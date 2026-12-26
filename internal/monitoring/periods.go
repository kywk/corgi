package monitoring

import (
	"errors"
	"sort"
	"time"
	_ "time/tzdata"
)

func workspace(zone string) (*time.Location, error) {
	if zone == "" {
		zone = "Asia/Taipei"
	}
	return time.LoadLocation(zone)
}

// Periods returns matched calendar periods in the workspace location.
// For custom windows the preceding period has identical elapsed duration.
func Periods(name, zone string, now time.Time, custom Window) (Window, Window, error) {
	loc, err := workspace(zone)
	if err != nil {
		return Window{}, Window{}, err
	}
	now = now.In(loc)
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	current := Window{day, now}
	days := 1
	switch name {
	case "today":
	case "yesterday":
		current = Window{day.AddDate(0, 0, -1), day}
	case "week":
		days = 7
		current.Start = day.AddDate(0, 0, -(int(day.Weekday())+6)%7)
	case "7d", "30d":
		days = 7
		if name == "30d" {
			days = 30
		}
		current.Start = now.AddDate(0, 0, -days)
	case "custom", "24h":
		if name == "24h" {
			custom = Window{now.Add(-24 * time.Hour), now}
		}
		if custom.End.After(custom.Start) {
			custom = Window{custom.Start.In(loc), custom.End.In(loc)}
			return custom, Window{custom.Start.Add(custom.Start.Sub(custom.End)), custom.Start}, nil
		}
		fallthrough
	default:
		return Window{}, Window{}, errors.New("invalid monitoring period")
	}
	return current, Window{current.Start.AddDate(0, 0, -days), current.End.AddDate(0, 0, -days)}, nil
}

func Compare(current, previous Window, f Facts) Comparison {
	return Comparison{Summarize(current, f), Summarize(previous, f)}
}

// Series includes empty and partial buckets. Local hour and weekday on each
// bucket's Start provide daily and weekly heatmap coordinates.
func Series(w Window, grain, zone string, f Facts) ([]Summary, error) {
	loc, err := workspace(zone)
	if err != nil {
		return nil, err
	}
	if !w.End.After(w.Start) {
		return nil, errors.New("invalid monitoring window")
	}
	var windows []Window
	for start := w.Start.In(loc); start.Before(w.End); {
		day := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, loc)
		var end time.Time
		switch grain {
		case "minute":
			end = start.Truncate(time.Minute).Add(time.Minute)
		case "hour":
			end = day.Add((start.Sub(day)/time.Hour + 1) * time.Hour)
		case "day":
			end = time.Date(start.Year(), start.Month(), start.Day()+1, 0, 0, 0, 0, loc)
			// A skipped midnight can normalize back into the current day.
			// Advance to the transition instead of repeating the same bucket.
			if end.Day() == start.Day() {
				_, end = end.ZoneBounds()
			}
			if !end.After(start) {
				return nil, errors.New("invalid monitoring day boundary")
			}
		default:
			return nil, errors.New("invalid monitoring grain")
		}
		if end.After(w.End) {
			end = w.End.In(loc)
		}
		windows = append(windows, Window{start, end})
		start = end
	}
	// Index each event by its own attribution clock. Keep the original
	// timestamps so cross-boundary durations are never truncated.
	buckets := make([]Facts, len(windows))
	index := func(t time.Time) int {
		if !w.contains(t) {
			return -1
		}
		return sort.Search(len(windows), func(i int) bool { return windows[i].End.After(t) })
	}
	for _, t := range f.Tasks {
		a, b := index(t.AcceptedAt), index(t.CompletedAt)
		if a >= 0 {
			buckets[a].Tasks = append(buckets[a].Tasks, t)
		}
		if b >= 0 && a != b {
			buckets[b].Tasks = append(buckets[b].Tasks, t)
		}
	}
	for _, a := range f.Attempts {
		i, j := index(a.DispatchedAt), index(a.EndedAt)
		if i >= 0 {
			buckets[i].Attempts = append(buckets[i].Attempts, a)
		}
		if j >= 0 && i != j {
			buckets[j].Attempts = append(buckets[j].Attempts, a)
		}
	}
	agents := map[AgentKey]bool{}
	for _, c := range f.Capacity {
		if !c.End.After(w.Start) || !c.Start.Before(w.End) {
			continue
		}
		agents[c.Agent] = true
		i := index(c.Start)
		for j := max(0, i); j < len(windows) && windows[j].Start.Before(c.End); j++ {
			buckets[j].Capacity = append(buckets[j].Capacity, c)
		}
	}
	out := make([]Summary, len(windows))
	for i, b := range buckets {
		b.CompleteSince, b.UpdatedAt = f.CompleteSince, f.UpdatedAt
		seen := map[AgentKey]bool{}
		for _, c := range b.Capacity {
			seen[c.Agent] = true
		}
		if len(seen) != len(agents) {
			b.Capacity = nil
		}
		out[i] = Summarize(windows[i], b)
	}
	return out, nil
}

// Heatmap consumes hourly Series in workspace time, including partial hours.
func Heatmap(hourly []Summary, weekly bool) []HeatCell {
	type cell struct {
		HeatCell
		used, slots float64
		missing     bool
	}
	var cells [168]cell
	for _, s := range hourly {
		start := s.Window.Start
		i := start.Hour()
		if weekly {
			i += 24 * ((int(start.Weekday()) + 6) % 7)
		}
		c := &cells[i]
		if weekly {
			day := start.Weekday()
			c.Weekday = &day
		}
		c.Hour = start.Hour()
		c.Hours += s.Window.End.Sub(start).Hours()
		c.Completed += s.Completed
		c.missing = c.missing || s.Capacity.MissingReason != ""
		c.used += s.Capacity.OccupiedSlotSeconds
		c.slots += s.Capacity.SlotSeconds
	}
	var out []HeatCell
	for _, c := range cells {
		if c.Hours == 0 {
			continue
		}
		if !c.missing {
			c.BusyRate = ratio(c.used, c.slots)
		}
		out = append(out, c.HeatCell)
	}
	return out
}
