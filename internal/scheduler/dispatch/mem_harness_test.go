package dispatch_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"sync"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/billing"
	"github.com/whippet/corgi/internal/catalog"
	dpA2A "github.com/whippet/corgi/internal/dataplane/a2a"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/mount"
	"github.com/whippet/corgi/internal/platform/crypto"
	"github.com/whippet/corgi/internal/protocol"
	"github.com/whippet/corgi/internal/scheduler"
	"github.com/whippet/corgi/internal/scheduler/dispatch"
	"github.com/whippet/corgi/internal/scheduler/outbound"
)

type memDispatchHarness struct {
	mu           sync.Mutex
	projects     map[string]string // projectID -> parentProjectID
	workers      map[string]dispatch.WorkerRecord
	tasks        map[string]scheduler.Task
	inputs       map[string]json.RawMessage
	attempts     map[string]scheduler.Attempt // attemptID -> Attempt
	allAttempts  map[string][]string          // taskID -> []agentID
	gates        map[string]string            // taskID -> gate
	artifacts    map[string][]*a2a.Artifact
	agentMsgs    map[string]json.RawMessage
	receipts     map[string]scheduler.Receipt
	reservations map[string]billing.Reservation // reservationID -> Reservation
	settled      map[string]string              // reservationID -> amount
	released     map[string]bool                // reservationID -> true
	budgetLimit  int
	budgetUsed   int
	tokens       map[string]scheduler.AgentKey
	signKey      ed25519.PrivateKey
	pubKey       ed25519.PublicKey
}

func newMemHarness() *memDispatchHarness {
	pub, priv, _ := ed25519.GenerateKey(nil)
	return &memDispatchHarness{
		projects:     map[string]string{},
		workers:      map[string]dispatch.WorkerRecord{},
		tasks:        map[string]scheduler.Task{},
		inputs:       map[string]json.RawMessage{},
		attempts:     map[string]scheduler.Attempt{},
		allAttempts:  map[string][]string{},
		gates:        map[string]string{},
		artifacts:    map[string][]*a2a.Artifact{},
		agentMsgs:    map[string]json.RawMessage{},
		receipts:     map[string]scheduler.Receipt{},
		reservations: map[string]billing.Reservation{},
		settled:      map[string]string{},
		released:     map[string]bool{},
		tokens:       map[string]scheduler.AgentKey{},
		signKey:      priv,
		pubKey:       pub,
	}
}

func (m *memDispatchHarness) AuthenticateAgent(_ context.Context, token string) (scheduler.AgentKey, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ak, ok := m.tokens[token]
	if !ok {
		return scheduler.AgentKey{}, identity.ErrDenied
	}
	return ak, nil
}

func (m *memDispatchHarness) VerifyActiveParentAttempt(_ context.Context, agent scheduler.AgentKey, parentTaskID string) (dispatch.ParentTask, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tasks[parentTaskID]
	if !ok || t.WorkspaceID != agent.WorkspaceID || t.Status != scheduler.Working {
		return dispatch.ParentTask{}, dispatch.ErrForbidden
	}
	for _, a := range m.attempts {
		if a.TaskID == parentTaskID && a.PublicationProjectID == agent.ProjectID && a.AgentID == agent.AgentID {
			return dispatch.ParentTask{
				WorkspaceID: t.WorkspaceID, ProjectID: t.ProjectID, PublicationProjectID: t.PublicationProjectID,
				TaskID: t.TaskID, ClientID: t.ClientID, Tenant: t.Tenant, ContextID: t.ContextID,
				Alias: t.Alias, Revision: t.Revision, Status: t.Status, AttemptID: a.AttemptID,
			}, nil
		}
	}
	return dispatch.ParentTask{}, dispatch.ErrForbidden
}

func (m *memDispatchHarness) ListAuthorizedScopes(_ context.Context, _ string, projectID string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	parent, ok := m.projects[projectID]
	if !ok {
		return nil, dispatch.ErrForbidden
	}
	if parent != "" && parent != projectID {
		return []string{parent, projectID}, nil
	}
	return []string{projectID}, nil
}

func (m *memDispatchHarness) ListWorkersInScopes(_ context.Context, ws string, projectIDs []string) ([]dispatch.WorkerRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []dispatch.WorkerRecord
	for _, w := range m.workers {
		if w.WorkspaceID == ws && w.Role == "worker" && slices.Contains(projectIDs, w.ProjectID) {
			out = append(out, w)
		}
	}
	return out, nil
}

func (m *memDispatchHarness) InspectAncestorChain(_ context.Context, ws, proj, parentTaskID string, maxDepth int) ([]string, int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var chain []string
	cur := parentTaskID
	depth := 0
	for cur != "" {
		t, ok := m.tasks[cur]
		if !ok || t.WorkspaceID != ws || t.ProjectID != proj {
			break
		}
		if slices.Contains(chain, cur) {
			break
		}
		chain = append(chain, cur)
		if t.ParentTaskID == "" || depth >= maxDepth {
			break
		}
		cur = t.ParentTaskID
		depth++
	}
	return chain, depth, nil
}

func (m *memDispatchHarness) AttemptExistsInChain(_ context.Context, _, _ string, chain []string, agentID string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, tid := range chain {
		if slices.Contains(m.allAttempts[tid], agentID) {
			return true, nil
		}
	}
	return false, nil
}

func (m *memDispatchHarness) AdmitBudgetGate(_ context.Context, r billing.Reservation, gate string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.gates[r.TaskID] != gate {
		return dispatch.ErrBudgetExceeded
	}
	delete(m.gates, r.TaskID)
	return nil
}

func (m *memDispatchHarness) GetTaskState(_ context.Context, key scheduler.TaskKey) (dispatch.ChildState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tasks[key.TaskID]
	if !ok || t.TaskKey != key {
		return dispatch.ChildState{}, protocol.ErrMissing
	}
	return dispatch.ChildState{Status: t.Status, Version: t.Version}, nil
}

func (m *memDispatchHarness) GetTaskSnapshot(_ context.Context, key scheduler.TaskKey) (dispatch.ChildTaskSnapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tasks[key.TaskID]
	if !ok {
		return dispatch.ChildTaskSnapshot{}, protocol.ErrMissing
	}
	snap := dispatch.ChildTaskSnapshot{
		Task:      t,
		Artifacts: m.artifacts[key.TaskID],
		AgentMsg:  m.agentMsgs[key.TaskID],
	}
	if rec, ok := m.receipts[key.TaskID]; ok {
		snap.Receipt = &rec
	}
	return snap, nil
}

func (m *memDispatchHarness) ListDirectChildren(_ context.Context, ws, proj, parentTaskID string) ([]scheduler.Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []scheduler.Task
	for _, t := range m.tasks {
		if t.WorkspaceID == ws && t.ProjectID == proj && t.ParentTaskID == parentTaskID {
			out = append(out, t)
		}
	}
	return out, nil
}

func (m *memDispatchHarness) GetActiveAttempt(_ context.Context, key scheduler.TaskKey) (dispatch.ActiveAttemptInfo, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, a := range m.attempts {
		if a.TaskID == key.TaskID {
			mode := "outbound"
			if w, ok := m.workers[a.AgentID]; ok {
				mode = w.ConnectionMode
			}
			return dispatch.ActiveAttemptInfo{
				AttemptID:            a.AttemptID,
				AgentID:              a.AgentID,
				PublicationProjectID: a.PublicationProjectID,
				ConnectionMode:       mode,
			}, true, nil
		}
	}
	return dispatch.ActiveAttemptInfo{}, false, nil
}

func (m *memDispatchHarness) GetLatestAttemptAgent(_ context.Context, key scheduler.TaskKey) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	list := m.allAttempts[key.TaskID]
	if len(list) == 0 {
		return "", dispatch.ErrNoWorkerAvailable
	}
	return list[len(list)-1], nil
}

func (m *memDispatchHarness) ListOpenReservations(_ context.Context, key scheduler.TaskKey) ([]billing.Reservation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []billing.Reservation
	for id, res := range m.reservations {
		if res.TaskID == key.TaskID && !m.released[id] && m.settled[id] == "" {
			out = append(out, res)
		}
	}
	return out, nil
}

func (m *memDispatchHarness) Submit(_ context.Context, t scheduler.Task, parts json.RawMessage, reqs map[string]string) (scheduler.Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if t.TaskID == "" {
		t.TaskID = rand.Text()
	}
	if t.PublicationProjectID == "" {
		t.PublicationProjectID = t.ProjectID
	}
	t.Status = scheduler.Submitted
	t.Version = 1
	m.tasks[t.TaskID] = t
	m.inputs[t.TaskID] = parts
	if g := reqs["corgi.internal/pending-budget"]; g != "" {
		m.gates[t.TaskID] = g
	}
	return t, nil
}

func (m *memDispatchHarness) StartAttempt(_ context.Context, k scheduler.TaskKey, pubProj, agentID string, lease time.Duration) (scheduler.Attempt, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tasks[k.TaskID]
	if !ok || t.Status != scheduler.Submitted {
		return scheduler.Attempt{}, scheduler.ErrConflict
	}
	t.Status = scheduler.Working
	t.Version++
	m.tasks[k.TaskID] = t
	att := scheduler.Attempt{
		Task:           t,
		AttemptID:      rand.Text(),
		AgentID:        agentID,
		LeaseExpiresAt: time.Now().Add(lease),
		Input:          m.inputs[k.TaskID],
	}
	att.PublicationProjectID = pubProj
	m.attempts[att.AttemptID] = att
	m.allAttempts[k.TaskID] = append(m.allAttempts[k.TaskID], agentID)
	return att, nil
}

func (m *memDispatchHarness) PauseForInput(ctx context.Context, agent scheduler.AgentKey, attemptID string, version int64, parts json.RawMessage) (scheduler.Task, error) {
	t, _, err := m.FinishAttempt(ctx, agent, attemptID, version, scheduler.InputRequired, parts)
	return t, err
}

func (m *memDispatchHarness) CompleteAttempt(ctx context.Context, agent scheduler.AgentKey, done scheduler.Completion) (scheduler.Task, *scheduler.Receipt, error) {
	t, receipt, err := m.FinishAttempt(ctx, agent, done.AttemptID, done.Version, scheduler.Completed, done.Output)
	if err == nil && done.Record != nil {
		done.Record(ctx, nil)
	}
	return t, receipt, err
}

func (m *memDispatchHarness) FailDispatch(ctx context.Context, a scheduler.Attempt) error {
	_, _, err := m.FinishAttempt(ctx, scheduler.AgentKey{WorkspaceID: a.WorkspaceID, ProjectID: a.PublicationProjectID, AgentID: a.AgentID}, a.AttemptID, a.Version, scheduler.Failed, json.RawMessage(`{}`))
	return err
}

func (m *memDispatchHarness) FinishAttempt(_ context.Context, agent scheduler.AgentKey, id string, version int64, to scheduler.Status, output json.RawMessage) (scheduler.Task, *scheduler.Receipt, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	att, ok := m.attempts[id]
	if !ok || att.AgentID != agent.AgentID || att.WorkspaceID != agent.WorkspaceID {
		return scheduler.Task{}, nil, scheduler.ErrConflict
	}
	t := m.tasks[att.TaskID]
	if t.Status != scheduler.Working || t.Version != version {
		return scheduler.Task{}, nil, scheduler.ErrConflict
	}
	t.Status = to
	t.Version++
	m.tasks[t.TaskID] = t
	delete(m.attempts, id)
	if to != scheduler.Completed {
		m.agentMsgs[t.TaskID] = output
		return t, nil, nil
	}
	canon, err := scheduler.CanonicalOutput(output)
	if err != nil {
		return scheduler.Task{}, nil, err
	}
	var val any
	_ = json.Unmarshal(canon, &val)
	m.artifacts[t.TaskID] = []*a2a.Artifact{{ID: "art-1", Parts: a2a.ContentParts{a2a.NewDataPart(val)}}}
	sum := sha256.Sum256(canon)
	claims := scheduler.ReceiptClaims{
		ReceiptID: rand.Text(), TaskID: t.TaskID, AttemptID: id, AgentID: agent.AgentID,
		OutputSHA256: hex.EncodeToString(sum[:]), IssuedAt: time.Now().UTC().Truncate(time.Microsecond),
	}
	b, _ := json.Marshal(claims)
	jws, _ := crypto.SignJWS(m.signKey, "k1", b)
	rec := scheduler.Receipt{ReceiptClaims: claims, JWS: jws}
	m.receipts[t.TaskID] = rec
	return t, &rec, nil
}

func (m *memDispatchHarness) Supplement(_ context.Context, t scheduler.Task, parts json.RawMessage) (scheduler.Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cur := m.tasks[t.TaskID]
	if cur.Status != scheduler.InputRequired || cur.Version != t.Version {
		return scheduler.Task{}, scheduler.ErrTransition
	}
	cur.Status = scheduler.Submitted
	cur.Version++
	m.tasks[cur.TaskID] = cur
	m.inputs[cur.TaskID] = parts
	return cur, nil
}

func (m *memDispatchHarness) Cancel(_ context.Context, t scheduler.Task) (scheduler.Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cur, ok := m.tasks[t.TaskID]
	if !ok {
		return scheduler.Task{}, protocol.ErrMissing
	}
	if cur.Status != scheduler.Submitted && cur.Status != scheduler.Working && cur.Status != scheduler.InputRequired {
		return scheduler.Task{}, scheduler.ErrTransition
	}
	if cur.Version != t.Version {
		return scheduler.Task{}, scheduler.ErrConflict
	}
	cur.Status = scheduler.Canceled
	cur.Version++
	m.tasks[cur.TaskID] = cur
	for aid, att := range m.attempts {
		if att.TaskID == cur.TaskID {
			delete(m.attempts, aid)
		}
	}
	return cur, nil
}

func (m *memDispatchHarness) Reject(_ context.Context, t scheduler.Task) (scheduler.Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cur := m.tasks[t.TaskID]
	cur.Status = scheduler.Rejected
	cur.Version++
	m.tasks[cur.TaskID] = cur
	return cur, nil
}

func (m *memDispatchHarness) WakeOne(context.Context, scheduler.TaskKey) error { return nil }
func (m *memDispatchHarness) ResolveOutboundCandidates(context.Context, scheduler.TaskKey) ([]outbound.OutboundCandidate, error) {
	return nil, nil
}
func (m *memDispatchHarness) FindPendingTaskForAgent(context.Context, scheduler.AgentKey) (scheduler.TaskKey, bool, error) {
	return scheduler.TaskKey{}, false, nil
}
func (m *memDispatchHarness) ResetAttemptToSubmitted(context.Context, scheduler.Attempt) error {
	return nil
}
func (m *memDispatchHarness) RecordFileArtifact(context.Context, scheduler.TaskKey, string, string, string, string) error {
	return nil
}

func (m *memDispatchHarness) Reserve(_ context.Context, t billing.Task, _ string, amount, _ string, _ time.Time) (billing.Reservation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.budgetLimit > 0 && m.budgetUsed >= m.budgetLimit {
		return billing.Reservation{}, billing.ErrBudget
	}
	m.budgetUsed++
	res := billing.Reservation{Task: t, ID: "res-" + rand.Text()}
	m.reservations[res.ID] = res
	return res, nil
}
func (m *memDispatchHarness) Release(_ context.Context, r billing.Reservation) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.released[r.ID] = true
	return nil
}
func (m *memDispatchHarness) Settle(_ context.Context, r billing.Reservation, amount string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.settled[r.ID] = amount
	return nil
}
func (m *memDispatchHarness) RecordUsage(context.Context, pgx.Tx, billing.Task, string, string, billing.UsageReport) {
}

func (m *memDispatchHarness) ListAvailableAgents(_ context.Context, _ catalog.Access, _, _ string) ([]catalog.AvailableAgent, string, error) {
	return []catalog.AvailableAgent{{Alias: "mgr-p", Status: "available"}}, "", nil
}
func (m *memDispatchHarness) Admit(context.Context, billing.Reservation, string) error { return nil }
func (m *memDispatchHarness) Lookup(_ context.Context, q protocol.Target) (dpA2A.Route, error) {
	return dpA2A.Route{Publication: protocol.Publication{Alias: q.Alias, Cancel: true}}, nil
}
func (m *memDispatchHarness) Get(_ context.Context, alias, id string, _ bool) (protocol.Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t := m.tasks[id]
	return protocol.Task{ID: t.TaskID, ContextID: t.ContextID, Alias: alias, Version: t.Version, Status: "running"}, nil
}
func (m *memDispatchHarness) List(context.Context, protocol.Query) (protocol.Page, error) {
	return protocol.Page{}, nil
}
func (m *memDispatchHarness) Push(context.Context, string, string, string, protocol.PushConfig) ([]protocol.PushConfig, error) {
	return nil, nil
}
func (m *memDispatchHarness) Evidence(context.Context, protocol.Task) (*scheduler.Receipt, *dpA2A.Resources, error) {
	return nil, nil, nil
}
func (m *memDispatchHarness) Usage(context.Context, protocol.Task) (*dpA2A.TaskUsage, error) {
	return nil, nil
}
func (m *memDispatchHarness) Mounts(context.Context, dpA2A.Route, string) ([]mount.Resource, error) {
	return nil, nil
}
func (m *memDispatchHarness) ConfirmLoaded(context.Context, scheduler.Execution, []mount.Loaded) error {
	return nil
}
func (m *memDispatchHarness) RecordRemote(context.Context, dpA2A.Route, protocol.Message, a2a.SendMessageResult) (protocol.Task, error) {
	return protocol.Task{}, nil
}

func (m *memDispatchHarness) SubmitInitial(ctx context.Context, r scheduler.InitialSubmission) (scheduler.Task, bool, error) {
	t, err := m.Submit(ctx, r.Task, r.Input, r.Requirements)
	return t, err == nil, err
}

func (m *memDispatchHarness) SubmitSupplement(ctx context.Context, ref scheduler.Task, _ string, input json.RawMessage) (scheduler.Task, bool, error) {
	t, err := m.Supplement(ctx, ref, input)
	return t, err == nil, err
}
