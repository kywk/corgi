package capacity

import (
	"context"
	"errors"
	"time"
)

type Interval struct {
	Start, End      time.Time
	Agent           AgentKey
	Online          bool
	Slots, Occupied int
	Complete        bool
}

// Intervals clips to [start,end) and explicitly represents every gap, including
// missing upstreams and time after the final observation. Never extrapolate.
func (s Store) Intervals(ctx context.Context, keys []AgentKey, start, end time.Time) ([]Interval, error) {
	if !start.Before(end) {
		return nil, errors.New("capacity: invalid window")
	}
	if len(keys) == 0 {
		return nil, nil
	}
	rows, err := s.DB.Query(ctx, `
 SELECT k.workspace_id,k.source_project_id,k.agent_id,
 coalesce(i.started_at,$5),coalesce(i.ended_at,$5),
 coalesce(i.online,false),coalesce(i.slots,0),coalesce(i.occupied,0),coalesce(i.complete,false)
 FROM `+requested+` LEFT JOIN monitoring_capacity_intervals i
 ON (i.workspace_id,i.source_project_id,i.agent_id)=(k.workspace_id,k.source_project_id,k.agent_id)
 AND i.complete AND i.started_at < i.ended_at AND i.started_at < $5 AND i.ended_at > $4
 ORDER BY 1,2,3,4`, append(scope(keys), start, end)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []Interval
	var previous AgentKey
	cursor := end
	gap := func(until time.Time) {
		if cursor.Before(until) {
			result = append(result, Interval{Agent: previous, Start: cursor, End: until})
		}
	}
	for rows.Next() {
		var i Interval
		if err := rows.Scan(&i.Agent.WorkspaceID, &i.Agent.SourceProjectID, &i.Agent.AgentID, &i.Start, &i.End, &i.Online, &i.Slots, &i.Occupied, &i.Complete); err != nil {
			return nil, err
		}
		if len(result) == 0 || i.Agent != previous {
			gap(end)
			previous, cursor = i.Agent, start
		}
		if !i.Complete {
			continue
		}
		if i.Start.Before(start) {
			i.Start = start
		}
		if i.End.After(end) {
			i.End = end
		}
		gap(i.Start)
		result = append(result, i)
		cursor = i.End
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	gap(end)
	return result, nil
}
