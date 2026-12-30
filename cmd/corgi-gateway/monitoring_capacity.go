package main

import (
	"context"

	m "github.com/whippet/corgi/internal/monitoring"
	"github.com/whippet/corgi/internal/monitoring/capacity"
	"github.com/whippet/corgi/internal/monitoring/reader"
	"github.com/whippet/corgi/internal/monitoring/report"
)

func (g gateway) monitoringCapacity(ctx context.Context, op, name string, q report.Query, data *reader.Result) ([]m.Snapshot, bool, error) {
	if op == "getMonitoringTask" || op == "listMonitoringTasks" || name == "tasks" || name == "failureReasons" {
		return nil, false, nil
	}
	keys := capacityKeys(q, data)
	if len(keys) == 0 {
		return nil, true, nil
	}
	store := capacity.Store{DB: g.pool}
	if g.hub != nil {
		store.Runtime = g.hub
	}
	intervals, err := store.Intervals(ctx, keys, q.Range.Start, q.Range.End)
	if err != nil {
		return nil, false, err
	}
	for _, i := range intervals {
		data.Facts.Capacity = append(data.Facts.Capacity, m.CapacityInterval{
			Window: m.Window{Start: i.Start, End: i.End}, Agent: m.AgentKey(i.Agent),
			Online: i.Online, Complete: i.Complete, Slots: i.Slots, Occupied: i.Occupied,
		})
	}
	if op != "getMonitoringLive" {
		return nil, false, nil
	}
	snapshots, err := completeSnapshots(ctx, store, keys)
	return snapshots, err == nil && len(snapshots) != len(keys), err
}

// capacityKeys uses only fully authorized Agents. A visible attempt does not
// grant access to aggregate upstream occupancy.
func capacityKeys(q report.Query, data *reader.Result) []capacity.AgentKey {
	keys := make([]capacity.AgentKey, 0, len(data.Agents))
	for _, k := range data.Agents {
		if q.AgentID != "" && k.AgentID != q.AgentID || q.Type != "" && data.AgentTypes[k] != q.Type {
			continue
		}
		keys = append(keys, capacity.AgentKey(k))
	}
	return keys
}

func completeSnapshots(ctx context.Context, store capacity.Store, keys []capacity.AgentKey) ([]m.Snapshot, error) {
	live, err := store.Live(ctx, keys)
	if err != nil {
		return nil, err
	}
	var snapshots []m.Snapshot
	for _, s := range live {
		if s.Complete {
			snapshots = append(snapshots, m.Snapshot{
				Agent: m.AgentKey(s.Agent), Connected: s.Connected, Dispatchable: s.Dispatchable,
				Slots: s.Slots, Occupied: s.Occupied, Utilization: s.Utilization,
			})
		}
	}
	return snapshots, nil
}
