package dispatch

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"github.com/whippet/corgi/internal/platform/redis"
	"slices"
	"strings"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/jackc/pgx/v5"
	r "github.com/redis/go-redis/v9"
	"github.com/whippet/corgi/internal/billing"
	"github.com/whippet/corgi/internal/mount"
	"github.com/whippet/corgi/internal/scheduler"
	"github.com/whippet/corgi/internal/scheduler/outbound"
)

const (
	ManagerDispatchExtURI = "https://corgi.internal/ext/manager-dispatch/v1"
	MaxDispatchDepth      = 8
)

var (
	ErrForbidden         = errors.New("dispatch: forbidden")
	ErrInvalidRequest    = errors.New("dispatch: invalid request")
	ErrDepthExceeded     = errors.New("dispatch: max dispatch depth exceeded")
	ErrCycleDetected     = errors.New("dispatch: cycle detected in ancestor chain")
	ErrNoWorkerAvailable = errors.New("dispatch: no eligible worker available")
	ErrBudgetExceeded    = errors.New("dispatch: budget or quota exceeded")
)

type SchedulerEngine interface {
	FailDispatch(context.Context, scheduler.Attempt) error
	Submit(ctx context.Context, t scheduler.Task, parts json.RawMessage, requirements map[string]string) (scheduler.Task, error)
	StartAttempt(ctx context.Context, k scheduler.TaskKey, pubProjectID, agentID string, lease time.Duration) (scheduler.Attempt, error)
	FinishAttempt(ctx context.Context, agent scheduler.AgentKey, id string, version int64, to scheduler.Status, output json.RawMessage) (scheduler.Task, *scheduler.Receipt, error)
	CompleteAttempt(ctx context.Context, agent scheduler.AgentKey, done scheduler.Completion) (scheduler.Task, *scheduler.Receipt, error)
	PauseForInput(ctx context.Context, agent scheduler.AgentKey, attemptID string, version int64, parts json.RawMessage) (scheduler.Task, error)
	Supplement(ctx context.Context, t scheduler.Task, parts json.RawMessage) (scheduler.Task, error)
	Cancel(ctx context.Context, t scheduler.Task) (scheduler.Task, error)
	Reject(ctx context.Context, t scheduler.Task) (scheduler.Task, error)
	ConfirmLoaded(ctx context.Context, run scheduler.Execution, loaded []mount.Loaded) error
}

type OutboundHub interface {
	RuntimeStates(ctx context.Context, ws, proj string, agentIDs []string) (map[string]outbound.RuntimeState, error)
	DispatchTask(ctx context.Context, key scheduler.TaskKey, pubProjectID, agentID string) error
	CancelTask(ctx context.Context, key scheduler.TaskKey, agent scheduler.AgentKey, attemptID string) error
	SubscribeTaskEvents(ctx context.Context, taskID string) (<-chan outbound.TaskEvent, func(), error)
}

type BillingService interface {
	Reserve(ctx context.Context, t billing.Task, keyID, amount, currency string, expires time.Time) (billing.Reservation, error)
	Release(ctx context.Context, r billing.Reservation) error
	Settle(ctx context.Context, r billing.Reservation, amount string) error
	RecordUsage(ctx context.Context, tx pgx.Tx, t billing.Task, agentID, attemptID string, report billing.UsageReport)
}

type DirectDispatchInput struct {
	Operation            string
	WorkspaceID          string
	ProjectID            string
	PublicationProjectID string
	ParentTaskID         string
	TaskID               string
	ContextID            string
	AttemptID            string
	Agent                WorkerRecord
	Message              *a2a.Message
	Input                json.RawMessage
	Metadata             map[string]any
	Mounts               []mount.Resource
}

type DirectDispatchResult struct {
	Status       scheduler.Status
	Artifacts    []*a2a.Artifact
	Output       json.RawMessage
	Metadata     map[string]any
	RemoteTaskID string
	RemoteCtxID  string
}

type DirectRunner interface {
	RunDirect(ctx context.Context, req DirectDispatchInput) (DirectDispatchResult, error)
	CancelDirect(ctx context.Context, workspaceID, projectID, taskID, attemptID, agentID string) error
}

type Config struct {
	Store        Store
	Engine       SchedulerEngine
	Outbound     OutboundHub
	Billing      BillingService
	Direct       DirectRunner
	Redis        r.UniversalClient
	Keys         redis.Keys
	AttemptLease time.Duration
	PollInterval time.Duration
	TaskTimeout  time.Duration
}

type Service struct {
	store        Store
	engine       SchedulerEngine
	outbound     OutboundHub
	billing      BillingService
	direct       DirectRunner
	redis        r.UniversalClient
	keys         redis.Keys
	attemptLease time.Duration
	pollInterval time.Duration
	taskTimeout  time.Duration
}

func NewService(cfg Config) (*Service, error) {
	if cfg.Store == nil || cfg.Engine == nil {
		return nil, errors.New("dispatch: store and scheduler engine are required")
	}
	lease := cfg.AttemptLease
	if lease <= 0 {
		lease = 180 * time.Second
	}
	poll := cfg.PollInterval
	if poll <= 0 {
		poll = 200 * time.Millisecond
	}
	timeout := cfg.TaskTimeout
	if timeout <= 0 {
		timeout = 30 * time.Minute
	}
	return &Service{
		store:        cfg.Store,
		engine:       cfg.Engine,
		outbound:     cfg.Outbound,
		billing:      cfg.Billing,
		direct:       cfg.Direct,
		redis:        cfg.Redis,
		keys:         cfg.Keys,
		attemptLease: lease,
		pollInterval: poll,
		taskTimeout:  timeout,
	}, nil
}

type enrichedWorker struct {
	record WorkerRecord
	roster outbound.RosterWorker
}

// HandleRoster resolves enabled workers in the manager's authorized scope enriched with live Redis state.
func (s *Service) HandleRoster(ctx context.Context, agent scheduler.AgentKey, req outbound.RosterQueryPayload) (outbound.RosterResponsePayload, error) {
	if agent.Role != "manager" {
		return outbound.RosterResponsePayload{}, ErrForbidden
	}
	scopes, prefProj, err := s.resolveRosterScopes(ctx, agent, req.ParentTaskID)
	if err != nil {
		return outbound.RosterResponsePayload{}, err
	}
	candidates, err := s.loadEnrichedWorkers(ctx, agent.WorkspaceID, scopes, prefProj, req)
	if err != nil {
		return outbound.RosterResponsePayload{}, err
	}
	workers := make([]outbound.RosterWorker, 0, len(candidates))
	for _, c := range candidates {
		workers = append(workers, c.roster)
	}
	return outbound.RosterResponsePayload{Workers: workers}, nil
}

func (s *Service) resolveRosterScopes(ctx context.Context, agent scheduler.AgentKey, parentTaskID string) ([]string, string, error) {
	if parentTaskID != "" {
		parent, err := s.store.VerifyActiveParentAttempt(ctx, agent, parentTaskID)
		if err != nil {
			return nil, "", err
		}
		return dedupScopes(parent.PublicationProjectID, parent.ProjectID), parent.PublicationProjectID, nil
	}
	scopes, err := s.store.ListAuthorizedScopes(ctx, agent.WorkspaceID, agent.ProjectID)
	if err != nil {
		return nil, "", err
	}
	return scopes, agent.ProjectID, nil
}

func (s *Service) loadEnrichedWorkers(ctx context.Context, ws string, scopes []string, prefProj string, req outbound.RosterQueryPayload) ([]enrichedWorker, error) {
	records, err := s.store.ListWorkersInScopes(ctx, ws, scopes)
	if err != nil {
		return nil, err
	}
	var out []enrichedWorker
	live := s.runtimeStates(ctx, records)
	for _, rec := range records {
		rw := enrichWorker(rec, live)
		if !req.IncludeOffline && !rw.Online {
			continue
		}
		if !hasAllSkills(rw.Skills, req.RequiredSkills) {
			continue
		}
		out = append(out, enrichedWorker{record: rec, roster: rw})
	}
	sortEnrichedWorkers(out, req.PreferredModel, prefProj)
	return out, nil
}

type agentRef struct{ workspaceID, projectID, agentID string }

// runtimeStates reads each project's outbound Agents in one round trip.
// Unreadable Agents are absent and therefore treated as offline.
func (s *Service) runtimeStates(ctx context.Context, records []WorkerRecord) map[agentRef]outbound.RuntimeState {
	out := map[agentRef]outbound.RuntimeState{}
	if s.outbound == nil {
		return out
	}
	groups := map[agentRef][]string{}
	for _, rec := range records {
		if rec.ConnectionMode != "direct" {
			scope := agentRef{workspaceID: rec.WorkspaceID, projectID: rec.ProjectID}
			groups[scope] = append(groups[scope], rec.AgentID)
		}
	}
	for scope, ids := range groups {
		states, _ := s.outbound.RuntimeStates(ctx, scope.workspaceID, scope.projectID, ids)
		for id, st := range states {
			out[agentRef{scope.workspaceID, scope.projectID, id}] = st
		}
	}
	return out
}

func enrichWorker(rec WorkerRecord, live map[agentRef]outbound.RuntimeState) outbound.RosterWorker {
	var meta outbound.RuntimeMeta
	if len(rec.RuntimeMeta) > 0 {
		_ = json.Unmarshal(rec.RuntimeMeta, &meta)
	}
	maxSlots := max(meta.MaxSlots, rec.Capacity, 1)
	rw := outbound.RosterWorker{
		AgentID:      rec.AgentID,
		Alias:        rec.Alias,
		Name:         rec.Name,
		Role:         rec.Role,
		ModelProfile: meta.ModelProfile,
		Skills:       skillsFromMetaOrCard(meta.Skills, rec.AgentCard),
		MaxSlots:     maxSlots,
		Crew:         meta.Crew,
		LastSeenAt:   rec.LastSeenAt,
	}
	if rec.ConnectionMode == "direct" {
		rw.Online = true
		rw.AvailableSlots = maxSlots
		return rw
	}
	if st, online := live[agentRef{rec.WorkspaceID, rec.ProjectID, rec.AgentID}]; online {
		applyRuntime(&rw, st)
	}
	return rw
}

func applyRuntime(rw *outbound.RosterWorker, st outbound.RuntimeState) {
	rw.Online = true
	rw.AvailableSlots = st.AvailableSlots
	if st.MaxSlots > 0 {
		rw.MaxSlots = st.MaxSlots
	}
	if st.ModelProfile != "" {
		rw.ModelProfile = st.ModelProfile
	}
	if len(st.Skills) > 0 {
		rw.Skills = st.Skills
	}
	if len(st.Crew) > 0 {
		rw.Crew = st.Crew
	}
	if !st.UpdatedAt.IsZero() {
		rw.LastSeenAt = &st.UpdatedAt
	}
}

func skillsFromMetaOrCard(metaSkills []string, rawCard json.RawMessage) []string {
	if len(metaSkills) > 0 {
		return metaSkills
	}
	var card a2a.AgentCard
	if len(rawCard) == 0 || json.Unmarshal(rawCard, &card) != nil {
		return nil
	}
	var out []string
	for _, sk := range card.Skills {
		if sk.ID != "" {
			out = append(out, sk.ID)
		} else if sk.Name != "" {
			out = append(out, sk.Name)
		}
	}
	return out
}

func hasAllSkills(have, need []string) bool {
	if len(need) == 0 {
		return true
	}
	set := make(map[string]struct{}, len(have))
	for _, s := range have {
		set[strings.ToLower(strings.TrimSpace(s))] = struct{}{}
	}
	for _, req := range need {
		if _, ok := set[strings.ToLower(strings.TrimSpace(req))]; !ok {
			return false
		}
	}
	return true
}

// sortEnrichedWorkers ranks workers by preferred model, connection, free slots,
// preferred project, then ID.
func sortEnrichedWorkers(list []enrichedWorker, preferredModel, prefProj string) {
	slices.SortStableFunc(list, func(a, b enrichedWorker) int {
		return cmp.Or(
			trueFirst(a.uses(preferredModel), b.uses(preferredModel)),
			trueFirst(a.roster.Online, b.roster.Online),
			cmp.Compare(b.roster.AvailableSlots, a.roster.AvailableSlots),
			trueFirst(prefProj != "" && a.record.ProjectID == prefProj, prefProj != "" && b.record.ProjectID == prefProj),
			cmp.Compare(a.record.AgentID, b.record.AgentID),
		)
	})
}

func (w enrichedWorker) uses(model string) bool {
	return model != "" && strings.EqualFold(w.roster.ModelProfile, model)
}

func trueFirst(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return -1
	}
	return 1
}

func dedupScopes(ids ...string) []string {
	var out []string
	for _, id := range ids {
		if id == "" || slices.Contains(out, id) {
			continue
		}
		out = append(out, id)
	}
	return out
}

// artifactText reads a JSON string or an object with a text field, and keeps
// anything else as is.
func artifactText(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var wrapped struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &wrapped) == nil {
		return wrapped.Text
	}
	return string(raw)
}

func buildArtifactPart(kind, objKey, media string, raw json.RawMessage) *a2a.Part {
	switch kind {
	case "", "data":
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		var val any
		if dec.Decode(&val) != nil {
			return nil
		}
		p := a2a.NewDataPart(val)
		p.MediaType = media
		return p
	case "text":
		p := a2a.NewTextPart(artifactText(raw))
		p.MediaType = media
		return p
	case "file":
		var f struct {
			URL string `json:"url"`
			Raw []byte `json:"raw"`
		}
		if json.Unmarshal(raw, &f) == nil {
			if f.URL != "" {
				return a2a.NewFileURLPart(a2a.URL(f.URL), media)
			}
			if len(f.Raw) > 0 {
				p := a2a.NewRawPart(f.Raw)
				p.MediaType = media
				return p
			}
		}
		if objKey != "" {
			p := a2a.NewDataPart(map[string]any{"objectKey": objKey, "mediaType": media})
			p.MediaType = media
			return p
		}
		return nil
	default:
		return nil
	}
}
