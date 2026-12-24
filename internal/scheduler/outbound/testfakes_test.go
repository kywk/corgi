package outbound

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/billing"
	"github.com/whippet/corgi/internal/catalog"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/platform/crypto"
	"github.com/whippet/corgi/internal/scheduler"
)

type fakeEngine struct {
	mu          sync.Mutex
	tokens      map[string]scheduler.AgentKey
	tasks       map[string]scheduler.Task
	attempts    map[string]scheduler.Attempt
	receipts    map[string]scheduler.Receipt
	pausedParts map[string]json.RawMessage
	signKey     ed25519.PrivateKey
	pubKey      ed25519.PublicKey
	keyID       string
	resetCount  int
	fileArts    []string
}

func newFakeEngine() *fakeEngine {
	pub, priv, _ := ed25519.GenerateKey(nil)
	return &fakeEngine{
		tokens:      map[string]scheduler.AgentKey{},
		tasks:       map[string]scheduler.Task{},
		attempts:    map[string]scheduler.Attempt{},
		receipts:    map[string]scheduler.Receipt{},
		pausedParts: map[string]json.RawMessage{},
		signKey:     priv,
		pubKey:      pub,
		keyID:       "k1",
	}
}

func (f *fakeEngine) addTask(ws, proj, taskID, alias string, input json.RawMessage) scheduler.Task {
	f.mu.Lock()
	defer f.mu.Unlock()
	t := scheduler.Task{
		TaskKey:              scheduler.TaskKey{WorkspaceID: ws, ProjectID: proj, TaskID: taskID},
		PublicationProjectID: proj,
		ContextID:            "ctx-" + taskID,
		Alias:                alias,
		Revision:             1,
		Version:              1,
		Status:               scheduler.Submitted,
	}
	f.tasks[taskID] = t
	f.attempts["input:"+taskID] = scheduler.Attempt{Task: t, Input: input}
	return t
}

func (f *fakeEngine) AuthenticateAgent(_ context.Context, token string) (scheduler.AgentKey, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ak, ok := f.tokens[token]
	if !ok {
		return scheduler.AgentKey{}, identity.ErrDenied
	}
	return ak, nil
}

func (f *fakeEngine) StartAttempt(_ context.Context, k scheduler.TaskKey, pubProj, agentID string, lease time.Duration) (scheduler.Attempt, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t, ok := f.tasks[k.TaskID]
	if !ok || t.Status != scheduler.Submitted {
		return scheduler.Attempt{}, scheduler.ErrConflict
	}
	t.Status = scheduler.Working
	t.Version++
	f.tasks[k.TaskID] = t
	in := f.attempts["input:"+k.TaskID].Input
	if len(in) == 0 {
		in = json.RawMessage(`{"q":"test"}`)
	}
	att := scheduler.Attempt{
		Task:           t,
		AttemptID:      rand.Text(),
		AgentID:        agentID,
		LeaseExpiresAt: time.Now().Add(lease),
		Input:          in,
	}
	att.PublicationProjectID = pubProj
	f.attempts[att.AttemptID] = att
	return att, nil
}

func (f *fakeEngine) PauseForInput(ctx context.Context, agent scheduler.AgentKey, attemptID string, version int64, parts json.RawMessage) (scheduler.Task, error) {
	t, _, err := f.FinishAttempt(ctx, agent, attemptID, version, scheduler.InputRequired, parts)
	if err == nil {
		f.mu.Lock()
		f.pausedParts[attemptID] = parts
		f.mu.Unlock()
	}
	return t, err
}

func (f *fakeEngine) CompleteAttempt(ctx context.Context, agent scheduler.AgentKey, done scheduler.Completion) (scheduler.Task, *scheduler.Receipt, error) {
	t, receipt, err := f.FinishAttempt(ctx, agent, done.AttemptID, done.Version, scheduler.Completed, done.Output)
	if err == nil && done.Record != nil {
		done.Record(ctx, nil)
	}
	return t, receipt, err
}

func (f *fakeEngine) FinishAttempt(_ context.Context, agent scheduler.AgentKey, id string, version int64, to scheduler.Status, output json.RawMessage) (scheduler.Task, *scheduler.Receipt, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	att, ok := f.attempts[id]
	if !ok || att.AgentID != agent.AgentID || att.WorkspaceID != agent.WorkspaceID {
		return scheduler.Task{}, nil, scheduler.ErrConflict
	}
	t := f.tasks[att.TaskID]
	if t.Status != scheduler.Working || t.Version != version {
		return scheduler.Task{}, nil, scheduler.ErrConflict
	}
	t.Status = to
	t.Version++
	f.tasks[att.TaskID] = t
	delete(f.attempts, id)
	if to != scheduler.Completed {
		return t, nil, nil
	}
	canon, err := scheduler.CanonicalOutput(output)
	if err != nil {
		return scheduler.Task{}, nil, err
	}
	sum := sha256.Sum256(canon)
	claims := scheduler.ReceiptClaims{
		ReceiptID:    rand.Text(),
		TaskID:       t.TaskID,
		AttemptID:    id,
		AgentID:      agent.AgentID,
		OutputSHA256: hex.EncodeToString(sum[:]),
		IssuedAt:     time.Now().UTC().Truncate(time.Microsecond),
	}
	b, _ := json.Marshal(claims)
	jws, _ := crypto.SignJWS(f.signKey, f.keyID, b)
	rec := scheduler.Receipt{ReceiptClaims: claims, JWS: jws}
	f.receipts[t.TaskID] = rec
	return t, &rec, nil
}

func (f *fakeEngine) ResetAttemptToSubmitted(_ context.Context, att scheduler.Attempt) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	t, ok := f.tasks[att.TaskID]
	if !ok || t.Status != scheduler.Working {
		return scheduler.ErrConflict
	}
	t.Status = scheduler.Submitted
	t.Version++
	f.tasks[att.TaskID] = t
	delete(f.attempts, att.AttemptID)
	f.resetCount++
	return nil
}

func (f *fakeEngine) ResolveOutboundCandidates(_ context.Context, key scheduler.TaskKey) ([]OutboundCandidate, error) {
	return []OutboundCandidate{{PublicationProjectID: key.ProjectID, AgentID: "agt-1"}}, nil
}

func (f *fakeEngine) FindPendingTaskForAgent(_ context.Context, _ scheduler.AgentKey) (scheduler.TaskKey, bool, error) {
	return scheduler.TaskKey{}, false, nil
}

func (f *fakeEngine) RecordFileArtifact(_ context.Context, _ scheduler.TaskKey, _, objectKey, _, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fileArts = append(f.fileArts, objectKey)
	return nil
}

type fakeCatalog struct {
	mu      sync.Mutex
	updates int
	last    json.RawMessage
}

func (c *fakeCatalog) UpdateAgentRuntime(_ context.Context, _ catalog.Scope, _ string, card, meta json.RawMessage, _ time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.updates++
	if len(card) > 0 {
		c.last = card
	} else {
		c.last = meta
	}
	return nil
}

type fakeBilling struct {
	mu      sync.Mutex
	records []billing.UsageReport
}

func (b *fakeBilling) RecordUsage(_ context.Context, _ pgx.Tx, _ billing.Task, _, _ string, r billing.UsageReport) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.records = append(b.records, r)
}
