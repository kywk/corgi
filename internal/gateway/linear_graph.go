package gateway

import "math"

type linearNode struct {
	ID          string           `json:"id"`
	Kind        string           `json:"kind"`
	Target      *WorkbenchTarget `json:"target,omitempty"`
	Publication int64            `json:"publication_revision,omitempty"`
	Input       string           `json:"input,omitempty"`
	Output      string           `json:"output,omitempty"`
	Timeout     int              `json:"timeout_seconds,omitempty"`
	Approver    string           `json:"approver_id,omitempty"`
	X           *float64         `json:"x,omitempty"`
	Y           *float64         `json:"y,omitempty"`
}

type linearEdge struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type linearGraph struct {
	Limit *int64       `json:"model_request_limit"`
	Nodes []linearNode `json:"nodes"`
	Edges []linearEdge `json:"edges"`
}

type linearCheck struct {
	Valid    bool     `json:"valid"`
	Order    []string `json:"order"`
	Requests int64    `json:"model_requests"`
}

func (g linearGraph) index() (map[string]linearNode, error) {
	if g.Limit == nil || *g.Limit < 0 || g.Nodes == nil || g.Edges == nil || len(g.Nodes) > 64 || len(g.Edges) > 128 {
		return nil, invalid("Invalid graph size or model_request_limit")
	}
	nodes := map[string]linearNode{}
	for _, n := range g.Nodes {
		if !validID(n.ID) || nodes[n.ID].ID != "" {
			return nil, invalid("Node IDs must be unique")
		}
		switch n.Kind {
		case "start", "end", "target", "approval":
		default:
			return nil, invalid("Unknown node kind")
		}
		nodes[n.ID] = n
	}
	for _, e := range g.Edges {
		if nodes[e.From].ID == "" || nodes[e.To].ID == "" {
			return nil, invalid("Unknown edge endpoint")
		}
	}
	return nodes, nil
}

func (g linearGraph) path() ([]linearNode, error) {
	nodes, err := g.index()
	if err != nil {
		return nil, err
	}
	next := map[string]string{}
	incoming := map[string]bool{}
	for _, e := range g.Edges {
		if next[e.From] != "" || incoming[e.To] {
			return nil, invalid("Branch or merge")
		}
		next[e.From] = e.To
		incoming[e.To] = true
	}
	var start string
	for _, n := range g.Nodes {
		if (!incoming[n.ID]) != (n.Kind == "start") || (next[n.ID] == "") != (n.Kind == "end") {
			return nil, invalid("Disconnected graph")
		}
		if n.Kind == "start" {
			if start != "" {
				return nil, invalid("Multiple starts")
			}
			start = n.ID
		}
	}
	var path []linearNode
	port := ""
	for id := start; id != ""; id = next[id] {
		n := nodes[id]
		if n.ID == "" || n.Input != port {
			return nil, invalid("Cycle or incompatible input")
		}
		delete(nodes, id)
		if n.Kind != "target" && (n.Target != nil || n.Publication != 0) || n.Kind != "approval" && n.Approver != "" {
			return nil, invalid("Unexpected node configuration")
		}
		if n.Kind == "target" || n.Kind == "approval" {
			if n.Timeout < 1 || n.Timeout > 86400 {
				return nil, invalid("Invalid timeout")
			}
		} else if n.Timeout != 0 {
			return nil, invalid("Unexpected timeout")
		}
		switch n.Kind {
		case "start":
			port = "json"
		case "target":
			if n.Target == nil || !n.Target.valid() || n.Publication < 1 {
				return nil, invalid("Invalid published target")
			}
			port = "result_ref"
		case "approval":
			if port != "result_ref" || !validID(n.Approver) {
				return nil, invalid("Review requires a result and approver")
			}
		case "end":
			if port != "result_ref" {
				return nil, invalid("Target required")
			}
			port = ""
		}
		if n.Output != port {
			return nil, invalid("Incompatible output")
		}
		path = append(path, n)
	}
	if len(nodes) > 0 || len(path) < 3 {
		return nil, invalid("Incomplete or cyclic graph")
	}
	return path, nil
}

// Charge the largest eligible group member per currency. Group fallback is
// possible only after proof of non-delivery. The real ledger reserves at use.
func (op *operation) linearBounds(s Scope, n linearNode, hard bool, totals map[string]int64, pin runBinding) (int64, error) {
	rev, route, err := op.currentWorkbenchRoute(s, *n.Target)
	if err != nil {
		return 0, err
	}
	if rev != n.Publication {
		return 0, errVersion
	}
	var requests int64
	amounts := map[string]int64{}
	if pin.ID != "" {
		route.Agents = pin.members
	}
	if len(route.Agents) == 0 {
		return 0, errPolicy
	}
	for _, id := range route.Agents {
		c, err := op.resolveWorkbenchCandidate(s, *n.Target, id, rev, op.now)
		if err != nil {
			return 0, err
		}
		if c.PublicationRevision != rev {
			return 0, errVersion
		}
		if pin.ID != "" {
			if err := op.applyRunBinding(s, pin, &c.Snapshot); err != nil {
				return 0, err
			}
		}
		count := c.Snapshot.ModelRequests
		requests = max(requests, count)
		if !hard || count == 0 {
			continue
		}
		price, err := op.workbenchRehearsalPrice(s.WorkspaceID, s.ProjectID, c.Model, c.Snapshot.ModelRoute, true)
		if err != nil {
			return 0, err
		}
		unit := price.cost(price.InputTokens, price.OutputTokens)
		if unit > math.MaxInt64/count {
			return 0, errCostBudget
		}
		amounts[price.Currency] = max(amounts[price.Currency], unit*count)
	}
	for currency, v := range amounts {
		if v > math.MaxInt64-totals[currency] {
			return 0, errCostBudget
		}
		totals[currency] += v
	}
	return requests, nil
}

func (op *operation) checkLinear(d linearDefinition, trial bool, pins map[string]runBinding) (linearCheck, error) {
	var check linearCheck
	path, err := d.Graph.path()
	if err != nil {
		return check, err
	}
	s := d.Scope
	p, _, err := op.workbenchReleaseProject(s)
	if err != nil {
		return check, err
	}
	hard, err := op.hasHardCostBudget(s.WorkspaceID, s.ProjectID)
	if err != nil {
		return check, err
	}
	totals := map[string]int64{}
	for _, n := range path {
		check.Order = append(check.Order, n.ID)
		if n.Kind != "target" {
			continue
		}
		count, err := op.linearBounds(s, n, hard, totals, pins[n.ID])
		if err != nil {
			return check, err
		}
		if count > *d.Graph.Limit-check.Requests {
			return check, errBudget
		}
		check.Requests += count
		if trial {
			_, route, err := op.currentWorkbenchRoute(s, *n.Target)
			if err != nil {
				return check, err
			}
			run := workbenchRehearsalRun{workbenchRehearsalSummary: workbenchRehearsalSummary{Scope: s, Target: *n.Target, PublicationRevision: n.Publication, CreatedAt: op.now, Fault: "normal"}}
			if err := op.traceWorkbenchRehearsal(&run, p, route.Agents); err != nil {
				return check, err
			}
			if run.Status != "succeeded" {
				return check, errState
			}
		}
	}
	if !budgetFits(p, check.Requests) {
		return check, errBudget
	}
	if err := op.checkLinearCosts(s, totals); err != nil {
		return check, err
	}
	check.Valid = true
	return check, nil
}

func (op *operation) checkLinearCosts(s Scope, totals map[string]int64) error {
	for currency, v := range totals {
		budget, err := op.costBudgetFor(s.WorkspaceID, s.ProjectID, currency)
		if err != nil {
			return err
		}
		if err := op.checkCostCapacity(s.WorkspaceID, s.ProjectID, currency, budget, op.now, v); err != nil {
			return err
		}
	}
	return nil
}
