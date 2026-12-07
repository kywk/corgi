package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"
)

// Worker pools of external nodes (contracts/node-sessions-v1.md "Manager 模式").
// The Gateway limits how many attempts a pool holds; the node picks the slot.

const (
	defaultWorkerPoolID      = "default"
	maxWorkerPools           = 16
	maxWorkerPoolCapacity    = 64
	maxExternalNodeCapacity  = 64
	maxAgentExternalModels   = 16
	workerHostTypeLabelLimit = 64
)

type workerPool struct {
	PoolID   string `json:"pool_id"`
	HostType string `json:"host_type,omitempty"`
	Model    string `json:"model,omitempty"`
	Capacity int    `json:"capacity"`
}

// WorkerPoolStatus is a pool in the admin node projection.
type WorkerPoolStatus struct {
	PoolID   string `json:"pool_id"`
	HostType string `json:"host_type,omitempty"`
	Model    string `json:"model,omitempty"`
	Capacity int    `json:"capacity"`
	Busy     int    `json:"busy"`
}

// AgentWorkerPool is a pool as the node itself sees it.
type AgentWorkerPool struct {
	PoolID   string `json:"pool_id"`
	Model    string `json:"model,omitempty"`
	Capacity int    `json:"capacity"`
	Busy     int    `json:"busy"`
}

// AttemptWorker records which pool and worker ran an attempt. It is attached to
// admin views only; unrecorded values are null.
type AttemptWorker struct {
	WorkerPool  *string `json:"worker_pool"`
	WorkerSlot  *int    `json:"worker_slot"`
	WorkerModel *string `json:"worker_model"`
}

// claimSlot is the pool and worker a claim is for.
type claimSlot struct {
	pool, model string
	slot        int
}

// parseWorkerPools validates a declaration and returns its stored form; an empty
// declaration is stored as NULL, which means the single inferred pool.
func (n Node) parseWorkerPools(declared *[]workerPool) (*string, error) {
	if declared == nil {
		return nil, nil
	}
	if n.ModelRoute != routeExternal {
		return nil, invalid("worker_pools applies to external nodes only")
	}
	pools := *declared
	if len(pools) == 0 {
		return nil, nil
	}
	if len(pools) > maxWorkerPools {
		return nil, invalid("Too many worker_pools")
	}
	total := 0
	seen := make(map[string]bool, len(pools))
	for _, p := range pools {
		if !validID(p.PoolID) || seen[p.PoolID] || (p.Model != "" && !validID(p.Model)) ||
			(p.HostType != "" && !validLabel(p.HostType, workerHostTypeLabelLimit)) ||
			p.Capacity < 1 || p.Capacity > maxWorkerPoolCapacity {
			return nil, invalid("Invalid worker_pools entry")
		}
		seen[p.PoolID] = true
		total += p.Capacity
	}
	if total > n.Capacity {
		return nil, invalid("worker_pools capacity exceeds the node capacity")
	}
	raw, err := json.Marshal(pools)
	stored := string(raw)
	return &stored, err
}

// workerPoolStatuses builds the effective pools of an external node. busy counts
// unreclaimed attempts by pool; "" holds claims that named no pool.
func workerPoolStatuses(capacity int, declared, busyByPool []byte) ([]WorkerPoolStatus, error) {
	var pools []workerPool
	if declared != nil {
		if err := json.Unmarshal(declared, &pools); err != nil {
			return nil, err
		}
	}
	if len(pools) == 0 {
		pools = []workerPool{{PoolID: defaultWorkerPoolID, Capacity: capacity}}
	}
	var busy map[string]int
	if busyByPool != nil {
		if err := json.Unmarshal(busyByPool, &busy); err != nil {
			return nil, err
		}
	}
	out := make([]WorkerPoolStatus, len(pools))
	for i, p := range pools {
		out[i] = WorkerPoolStatus{PoolID: p.PoolID, HostType: p.HostType, Model: p.Model, Capacity: p.Capacity, Busy: busy[p.PoolID]}
	}
	if len(out) == 1 {
		out[0].Busy += busy[""]
	}
	return out, nil
}

// freeWorkerSlots counts the open places in the pools that accept one of models.
// No models means any pool.
func (n Node) freeWorkerSlots(models []string) int {
	free := 0
	for _, p := range n.WorkerPools {
		if len(models) == 0 || slices.Contains(models, p.Model) {
			free += max(0, p.Capacity-p.Busy)
		}
	}
	return min(free, n.AvailableSlots)
}

// declaresModel reports whether any pool accepts a task limited to models.
func (n Node) declaresModel(models []string) bool {
	return len(models) == 0 || slices.ContainsFunc(n.WorkerPools, func(p WorkerPoolStatus) bool {
		return slices.Contains(models, p.Model)
	})
}

// freeWorkerModels lists the models of pools that can still take a task.
func (n Node) freeWorkerModels() []string {
	models := []string{}
	for _, p := range n.WorkerPools {
		if p.Model != "" && p.Busy < p.Capacity {
			models = append(models, p.Model)
		}
	}
	return models
}

// claimSlot checks the pool and slot a claim names. It returns nil for a claim
// that records no worker: managed nodes and a plain capacity-one external worker.
func (op *operation) claimSlot(n Node, pool *string, slot *int) (*claimSlot, error) {
	if pool == nil {
		if n.ModelRoute != routeExternal {
			return nil, nil
		}
		if n.Capacity != 1 {
			return nil, invalid("worker_pool and worker_slot are required for this node")
		}
		if !n.poolsDeclared && n.Kind != "manager" {
			return nil, nil
		}
		// A capacity-one node has exactly one pool with one worker.
		p := n.WorkerPools[0]
		return &claimSlot{pool: p.PoolID, model: p.Model}, nil
	}
	if n.ModelRoute != routeExternal {
		return nil, invalid("worker_pool applies to external nodes only")
	}
	i := slices.IndexFunc(n.WorkerPools, func(p WorkerPoolStatus) bool { return p.PoolID == *pool })
	if i < 0 || *slot < 0 || *slot >= n.WorkerPools[i].Capacity {
		return nil, invalid("Unknown worker_pool or worker_slot out of range")
	}
	p := n.WorkerPools[i]
	var occupied bool
	if err := op.row(`SELECT EXISTS (SELECT 1 FROM gateway_attempts WHERE node_id=$1 AND reclaimed_at IS NULL
		AND worker_pool=$2 AND worker_slot=$3)`, n.ID, p.PoolID, *slot).Scan(&occupied); err != nil {
		return nil, err
	}
	if occupied || p.Busy >= p.Capacity {
		return nil, errCapacity
	}
	return &claimSlot{pool: p.PoolID, model: p.Model, slot: *slot}, nil
}

// attemptWorker reads the recorded pool and worker of an attempt.
func (op *operation) attemptWorker(attemptID string) (AttemptWorker, error) {
	var w AttemptWorker
	err := op.row(`SELECT worker_pool,worker_slot,worker_model FROM gateway_attempts WHERE id=$1`, attemptID).
		Scan(&w.WorkerPool, &w.WorkerSlot, &w.WorkerModel)
	return w, missing(err)
}

// writeWorkerPoolMetrics samples the pools of external nodes that are reporting.
func (g *Gateway) writeWorkerPoolMetrics(ctx context.Context, out *metricText) {
	rows, err := g.db.QueryContext(ctx, `SELECT n.id,n.capacity,n.worker_pools,`+workerBusyColumn+`
		FROM gateway_nodes n WHERE n.enabled AND n.model_route='external'
		AND (n.kind='manager' OR n.worker_pools IS NOT NULL)
		AND n.heartbeat_at>clock_timestamp()-make_interval(secs => $1) ORDER BY n.id`,
		float64(g.leaseTTL)/float64(time.Second))
	if err != nil {
		return
	}
	defer rows.Close()
	out.family("worker_pool_slots", "gauge", "Declared capacity and unreclaimed attempts of each external worker pool.")
	for rows.Next() {
		var id string
		var capacity int
		var declared, busy []byte
		if rows.Scan(&id, &capacity, &declared, &busy) != nil {
			return
		}
		pools, err := workerPoolStatuses(capacity, declared, busy)
		if err != nil {
			return
		}
		for _, p := range pools {
			out.sample("worker_pool_slots", fmt.Sprintf(`{node_id=%q,pool_id=%q,state="capacity"}`, id, p.PoolID), p.Capacity)
			out.sample("worker_pool_slots", fmt.Sprintf(`{node_id=%q,pool_id=%q,state="busy"}`, id, p.PoolID), p.Busy)
		}
	}
}

const workerBusyColumn = `(SELECT jsonb_object_agg(b.pool,b.busy) FROM (
		SELECT COALESCE(worker_pool,'') AS pool,count(*) AS busy FROM gateway_attempts
		WHERE node_id=n.id AND reclaimed_at IS NULL GROUP BY 1) b)`
