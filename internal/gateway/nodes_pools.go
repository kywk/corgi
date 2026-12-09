package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/lib/pq"
)

// Worker pools of external nodes (contracts/node-sessions-v1.md "Manager 模式").
// The Gateway limits how many attempts a pool holds; the node picks the slot.

const (
	defaultWorkerPoolID      = "default"
	maxWorkerPools           = 16
	maxWorkerPoolCapacity    = 64
	maxExternalNodeCapacity  = 64
	workerHostTypeLabelLimit = 64
)

type workerPool struct {
	PoolID     string `json:"pool_id"`
	HostType   string `json:"host_type,omitempty"`
	ProviderID string `json:"provider_id,omitempty"`
	Model      string `json:"model,omitempty"`
	Capacity   int    `json:"capacity"`
}

// WorkerPoolStatus is a pool in the admin node projection.
type WorkerPoolStatus struct {
	PoolID     string `json:"pool_id"`
	HostType   string `json:"host_type,omitempty"`
	ProviderID string `json:"provider_id,omitempty"`
	Model      string `json:"model,omitempty"`
	Capacity   int    `json:"capacity"`
	Busy       int    `json:"busy"`
}

// AgentWorkerPool is a pool as the node itself sees it.
type AgentWorkerPool struct {
	PoolID     string `json:"pool_id"`
	ProviderID string `json:"provider_id,omitempty"`
	Model      string `json:"model,omitempty"`
	Capacity   int    `json:"capacity"`
	Busy       int    `json:"busy"`
}

// AttemptWorker records which pool and worker ran an attempt. It is attached to
// admin views only; unrecorded values are null.
type AttemptWorker struct {
	WorkerPool       *string `json:"worker_pool"`
	WorkerSlot       *int    `json:"worker_slot"`
	WorkerProviderID *string `json:"worker_provider_id"`
	WorkerModel      *string `json:"worker_model"`
}

// claimSlot is the pool and worker a claim is for.
type claimSlot struct {
	pool  string
	model ProviderModelRef
	slot  int
}

// parseWorkerPools validates a declaration and returns its stored form; an empty
// declaration is stored as NULL, which means the single inferred pool.
func (op *operation) parseWorkerPools(n Node, declared *[]workerPool) (*string, error) {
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
	var providers []string
	for _, p := range pools {
		if !validID(p.PoolID) || seen[p.PoolID] || (p.Model == "") != (p.ProviderID == "") ||
			(p.Model != "" && (!validID(p.Model) || !validID(p.ProviderID))) ||
			(p.HostType != "" && !validLabel(p.HostType, workerHostTypeLabelLimit)) ||
			p.Capacity < 1 || p.Capacity > maxWorkerPoolCapacity {
			return nil, invalid("Invalid worker_pools entry")
		}
		seen[p.PoolID] = true
		total += p.Capacity
		if p.ProviderID != "" && !slices.Contains(providers, p.ProviderID) {
			providers = append(providers, p.ProviderID)
		}
	}
	if total > n.Capacity {
		return nil, invalid("worker_pools capacity exceeds the node capacity")
	}
	if len(providers) != 0 {
		var authorized int
		err := op.row(`SELECT count(*) FROM gateway_providers p
			JOIN gateway_provider_grants g ON g.provider_id=p.id AND g.enabled
			JOIN gateway_node_projects np ON np.workspace_id=g.workspace_id AND np.node_id=$1
			WHERE p.enabled AND p.kind=$2 AND p.id=ANY($3)`, n.ID, providerManager, pq.Array(providers)).Scan(&authorized)
		if err != nil {
			return nil, err
		}
		if authorized != len(providers) {
			return nil, invalid("worker_pools provider_id must be an enabled MCP AI Manager Provider granted to the node Workspace")
		}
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
		out[i] = WorkerPoolStatus{PoolID: p.PoolID, HostType: p.HostType, ProviderID: p.ProviderID, Model: p.Model, Capacity: p.Capacity, Busy: busy[p.PoolID]}
	}
	if len(out) == 1 {
		out[0].Busy += busy[""]
	}
	return out, nil
}

func (p WorkerPoolStatus) modelRef() ProviderModelRef {
	return ProviderModelRef{ProviderID: p.ProviderID, ModelID: p.Model}
}

// freeWorkerSlots counts open places for a specific model or, without a binding, all pools.
func (n Node) freeWorkerSlots(model ProviderModelRef) int {
	free := 0
	for _, p := range n.WorkerPools {
		if model == (ProviderModelRef{}) || p.modelRef() == model {
			free += max(0, p.Capacity-p.Busy)
		}
	}
	return min(free, n.AvailableSlots)
}

// declaresModel reports whether any pool accepts the task's binding.
func (n Node) declaresModel(model ProviderModelRef) bool {
	return model == (ProviderModelRef{}) || slices.ContainsFunc(n.WorkerPools, func(p WorkerPoolStatus) bool {
		return p.modelRef() == model
	})
}

// freeWorkerModels lists the models of pools that can still take a task.
func (n Node) freeWorkerModels() []ProviderModelRef {
	models := make([]ProviderModelRef, 0, len(n.WorkerPools))
	for _, p := range n.WorkerPools {
		if p.ProviderID != "" && p.Busy < p.Capacity {
			models = append(models, p.modelRef())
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
		return &claimSlot{pool: p.PoolID, model: p.modelRef()}, nil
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
	return &claimSlot{pool: p.PoolID, model: p.modelRef(), slot: *slot}, nil
}

// attemptWorker reads the recorded pool and worker of an attempt.
func (op *operation) attemptWorker(attemptID string) (AttemptWorker, error) {
	var w AttemptWorker
	err := op.row(`SELECT worker_pool,worker_slot,worker_provider_id,worker_model FROM gateway_attempts WHERE id=$1`, attemptID).
		Scan(&w.WorkerPool, &w.WorkerSlot, &w.WorkerProviderID, &w.WorkerModel)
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
