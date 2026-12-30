package a2a

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	sdk "github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/whippet/corgi/internal/billing"
	"github.com/whippet/corgi/internal/catalog"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/mount"
	"github.com/whippet/corgi/internal/platform/crypto"
	"github.com/whippet/corgi/internal/platform/httpkit"
	"github.com/whippet/corgi/internal/protocol"
	"github.com/whippet/corgi/internal/registry"
	"github.com/whippet/corgi/internal/scheduler"
)

type Identity interface {
	AuthenticateKey(context.Context, identity.Scope, string) (identity.APIKey, error)
}
type Catalog interface {
	// AvailableAliases names the targets of a project that accept new work.
	// An empty alias asks for all of them.
	AvailableAliases(ctx context.Context, project catalog.Scope, alias string) (map[string]bool, error)
}
type Scheduler interface {
	WakeOne(context.Context, scheduler.TaskKey) error
	SubmitInitial(context.Context, scheduler.InitialSubmission) (scheduler.Task, bool, error)
	SubmitSupplement(context.Context, scheduler.Task, string, json.RawMessage) (scheduler.Task, bool, error)
	Cancel(context.Context, scheduler.Task) (scheduler.Task, error)
	Reject(context.Context, scheduler.Task) (scheduler.Task, error)
}
type Billing interface {
	Release(context.Context, billing.Reservation) error
	Reserve(context.Context, billing.Task, string, string, string, time.Time) (billing.Reservation, error)
}

// TargetMember describes an enabled Direct or Outbound upstream agent in a route.
type TargetMember struct {
	ProjectID      string
	AgentID        string
	ConnectionMode string
	Role           string
	Endpoint       string
	AuthType       string
	AuthConfig     json.RawMessage
	CredentialRef  string
	Capacity       int
	AgentCard      json.RawMessage
	Version        int64
	Streaming      bool
	Interface      *registry.Interface
}

// Route is a server-owned, authorized publication revision. For existing
// tasks the repository resolves the original revision and upstream IDs.
type Route struct {
	PublicationProjectID string
	protocol.Publication
	Revision     int64
	Requirements map[string]string
	GroupID      string
	Members      []TargetMember
	// PinnedOutbound means that every member of this revision is Outbound,
	// including the disabled ones that Members leaves out.
	PinnedOutbound            bool
	Remote                    *registry.Interface
	RemoteMember              *TargetMember
	RemoteTask, RemoteContext string
	RemoteDispatch            *time.Time
	// Mounts go with the next message to RemoteMember. Nil when none is sent.
	Mounts           []mount.Resource
	Amount, Currency string
}

// Repository is scoped by Open to the canonical project, client and tenant.
// Lookup checks action grants and task ownership, including for MCP's empty
// alias. List and Push enforce the same constraints in storage.
type Repository interface {
	Admit(context.Context, billing.Reservation, string) error
	Lookup(context.Context, protocol.Target) (Route, error)
	Get(context.Context, string, string, bool) (protocol.Task, error)
	List(context.Context, protocol.Query) (protocol.Page, error)
	Push(context.Context, string, string, string, protocol.PushConfig) ([]protocol.PushConfig, error)
	Evidence(context.Context, protocol.Task) (*scheduler.Receipt, *Resources, error)
	// Usage returns nil when the latest attempt has no reported usage.
	Usage(context.Context, protocol.Task) (*TaskUsage, error)
	RecordRemote(context.Context, Route, protocol.Message, sdk.SendMessageResult) (protocol.Task, error)
	// Mounts returns mount.ErrRevoked when the Agent may not start new work.
	Mounts(ctx context.Context, p Route, agentID string) ([]mount.Resource, error)
}

type Caller struct {
	Key identity.APIKey
	identity.ProjectGrant
	KeyID, Tenant string
}
type Dispatcher struct {
	NotifyCancel func(context.Context, scheduler.TaskKey, scheduler.AgentKey, string) error
	Identity     Identity
	Catalog      Catalog
	Scheduler    Scheduler
	Billing      Billing
	KeyRing      *crypto.KeyRing
	Allowlist    httpkit.UpstreamAllowlist
	RateLimiter  RateLimiter
	Outbound     OutboundDispatcher
	Events       TaskEventSubscriber
	// UpstreamClient is shared by all calls so that they reuse connections.
	UpstreamClient *http.Client
	// UpstreamTimeout applies when UpstreamClient is nil. Zero means 30 seconds.
	UpstreamTimeout time.Duration
	Open            func(context.Context, Caller) (Repository, error)
}

// APIKey authenticates each request once. The key alone decides the workspace.
func (d Dispatcher) APIKey() Bind {
	return func(r *http.Request, project string) (Session, error) {
		scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " ")
		if !ok || !strings.EqualFold(scheme, "Bearer") || token == "" || len(r.Header.Values("Authorization")) != 1 {
			return Session{}, protocol.ErrAuth
		}
		k, err := d.Identity.AuthenticateKey(r.Context(), identity.Scope{ProjectID: project}, token)
		if err != nil {
			return Session{}, protocol.ErrAuth
		}
		if k.WorkspaceID == "" || !slices.Contains(k.Projects, project) {
			return Session{}, protocol.ErrDenied
		}
		session, err := d.Session(r.Context(), Caller{Key: k, ProjectGrant: identity.ProjectGrant{WorkspaceID: k.WorkspaceID, ProjectID: project, ClientID: k.ClientID}, KeyID: k.KeyID})
		session.checkRead = func(ctx context.Context, alias string) error {
			current, err := d.Identity.AuthenticateKey(ctx, identity.Scope{WorkspaceID: k.WorkspaceID, ProjectID: project}, token)
			if err != nil {
				return protocol.ErrAuth
			}
			if current.WorkspaceID != k.WorkspaceID || current.ClientID != k.ClientID || current.KeyID != k.KeyID || !slices.Contains(current.Projects, project) || !current.Allows("read", alias) {
				return protocol.ErrDenied
			}
			return nil
		}
		return session, err
	}
}

// Session also accepts a caller authenticated by an OAuth project-grant middleware.
func (d Dispatcher) Session(ctx context.Context, c Caller) (Session, error) {
	if c.WorkspaceID == "" || c.ProjectID == "" || c.ClientID == "" {
		return Session{}, protocol.ErrDenied
	}
	repo, err := d.Open(ctx, c)
	if err != nil {
		return Session{}, err
	}
	s := &dispatch{Dispatcher: d, Caller: c, repo: repo}
	return Session{workspaceID: c.WorkspaceID, ProjectID: c.ProjectID, Service: s, Evidence: repo.Evidence, Usage: repo.Usage, lookup: s.lookupInitial}, nil
}

type dispatch struct {
	Dispatcher
	Caller
	repo Repository
}

func (s *dispatch) available(ctx context.Context, alias string) (map[string]bool, error) {
	return s.Catalog.AvailableAliases(ctx, catalog.Scope{WorkspaceID: s.WorkspaceID, ProjectID: s.ProjectID}, alias)
}
func (s *dispatch) Discover(ctx context.Context, alias string) ([]protocol.Publication, error) {
	aliases, err := s.available(ctx, alias)
	if err != nil {
		return nil, err
	}
	var pubs []protocol.Publication
	for name := range aliases {
		p, err := s.Resolve(ctx, protocol.Target{Alias: name, Action: "discover"})
		if errors.Is(err, protocol.ErrDenied) || errors.Is(err, protocol.ErrMissing) {
			continue
		}
		if err != nil {
			return nil, err
		}
		pubs = append(pubs, p)
	}
	slices.SortFunc(pubs, func(a, b protocol.Publication) int { return strings.Compare(a.Alias, b.Alias) })
	return pubs, nil
}
func (s *dispatch) route(ctx context.Context, q protocol.Target) (Route, error) {
	p, err := s.repo.Lookup(ctx, q)
	if err != nil {
		return Route{}, err
	}
	if p.Alias == "" || q.Alias != "" && q.Alias != p.Alias || q.Tool != "" && q.Tool != p.ToolName {
		return Route{}, protocol.ErrMissing
	}
	if !s.Key.Allows(q.Action, p.Alias) {
		return Route{}, protocol.ErrDenied
	}
	if q.Action == "invoke" || q.Action == "resume" {
		aliases, err := s.available(ctx, p.Alias)
		if err != nil {
			return Route{}, err
		}
		if !aliases[p.Alias] {
			return Route{}, protocol.ErrDenied
		}
	}
	return p, nil
}
func (s *dispatch) Resolve(ctx context.Context, q protocol.Target) (protocol.Publication, error) {
	p, err := s.route(ctx, q)
	_, readable := s.repo.(initialReader)
	p.Recovery = err == nil && readable && localOutbound(p) && s.Key.Allows("read", p.Alias)
	if err == nil && (q.Action == "invoke" || q.Action == "resume") {
		p.Resolved = &resolved{session: s, action: q.Action, taskID: q.TaskID, route: p}
	}
	return p.Publication, err
}

// resolved carries an authorized route from Resolve to the Send of the same
// request. It is useless to another session, action, alias or task.
type resolved struct {
	session        *dispatch
	action, taskID string
	route          Route
}

func (s *dispatch) sendRoute(ctx context.Context, action string, m protocol.Message) (Route, error) {
	if r, ok := m.Resolved.(*resolved); ok && r.session == s && r.action == action && r.taskID == m.TaskID && r.route.Alias == m.Alias {
		return r.route, nil
	}
	return s.route(ctx, protocol.Target{Action: action, Alias: m.Alias, TaskID: m.TaskID, MessageID: m.MessageID})
}

func (s *dispatch) ref(alias, id string) scheduler.Task {
	return scheduler.Task{TaskKey: scheduler.TaskKey{WorkspaceID: s.WorkspaceID, ProjectID: s.ProjectID, TaskID: id}, ClientID: s.ClientID, Tenant: s.Tenant, Alias: alias}
}
func scheduled(t scheduler.Task, err error) (protocol.Task, error) {
	if errors.Is(err, scheduler.ErrConflict) || errors.Is(err, scheduler.ErrTransition) {
		return protocol.Task{}, protocol.ErrState
	}
	if err != nil {
		return protocol.Task{}, err
	}
	status := map[scheduler.Status]string{scheduler.Submitted: "queued", scheduler.Canceled: "cancelled", scheduler.Rejected: "rejected"}[t.Status]
	if status == "" {
		return protocol.Task{}, protocol.ErrState
	}
	return protocol.Task{ID: t.TaskID, ContextID: t.ContextID, Alias: t.Alias, Version: t.Version, Status: status}, nil
}

func (s *dispatch) Send(ctx context.Context, m protocol.Message) (protocol.Task, error) {
	action := "invoke"
	if m.TaskID != "" {
		action = "resume"
	}
	p, err := s.sendRoute(ctx, action, m)
	if err != nil {
		return protocol.Task{}, err
	}
	if m.Resolution != "" && m.Resolution != p.Resolution {
		return protocol.Task{}, protocol.ErrState
	}

	ref := s.ref(p.Alias, m.TaskID)
	ref.PublicationProjectID = p.PublicationProjectID
	ref.ContextID, ref.Revision = m.ContextID, p.Revision
	op := "send"
	if m.TaskID != "" {
		prior, err := s.priorTask(ctx, p, m)
		if err != nil {
			return protocol.Task{}, err
		}
		ref.Version, op = prior.Version, "input"
		if prior.Status == "waiting_auth" {
			op = "auth"
		}
	}
	if err := s.prepareMember(ctx, &p, m.TaskID == ""); err != nil {
		return protocol.Task{}, err
	}
	if p.Remote != nil || m.TaskID != "" {
		if err := s.checkSendLimit(ctx, m.TaskID == ""); err != nil {
			return protocol.Task{}, err
		}
	}
	if p.Remote != nil {
		return s.exchange(ctx, p, m, op)
	}
	if m.TaskID != "" {
		return s.supplementOutbound(ctx, ref, m)
	}
	return s.submitOutbound(ctx, p, ref, m)
}

// priorTask loads the task that m continues and checks that both agree.
func (s *dispatch) priorTask(ctx context.Context, p Route, m protocol.Message) (protocol.Task, error) {
	prior, err := s.repo.Get(ctx, p.Alias, m.TaskID, false)
	if err != nil {
		return protocol.Task{}, err
	}
	if prior.ContextID != m.ContextID || prior.Alias != p.Alias || prior.ID != m.TaskID {
		return protocol.Task{}, protocol.ErrDenied
	}
	return prior, nil
}

func (s *dispatch) supplementOutbound(ctx context.Context, ref scheduler.Task, m protocol.Message) (protocol.Task, error) {
	t, applied, err := s.Scheduler.SubmitSupplement(ctx, ref, m.MessageID, m.Input)
	if err != nil {
		return protocol.Task{}, submissionError(err)
	}
	if !applied {
		return s.repo.Get(ctx, ref.Alias, t.TaskID, false)
	}
	s.wakeOutbound(ctx, t)
	return scheduled(t, nil)
}

func (s *dispatch) submitOutbound(ctx context.Context, p Route, ref scheduler.Task, m protocol.Message) (protocol.Task, error) {
	if p.Amount != "" && (s.Billing == nil || p.Timeout <= 0 || p.Currency == "") {
		return protocol.Task{}, protocol.ErrInvalid
	}
	requirements := p.Requirements
	gate := ""
	if p.Amount != "" {
		gate = rand.Text()
		requirements = map[string]string{}
		maps.Copy(requirements, p.Requirements)
		requirements[BudgetGate] = gate
	}
	admit, err := s.prepareInitial(ctx)
	if err != nil {
		return protocol.Task{}, err
	}
	t, created, err := s.Scheduler.SubmitInitial(ctx, scheduler.InitialSubmission{
		Admission: admit,
		Task:      ref, MessageID: m.MessageID, Input: m.Input, Requirements: requirements,
	})
	if err != nil {
		return protocol.Task{}, submissionError(err)
	}
	if !created {
		return s.repo.Get(ctx, p.Alias, t.TaskID, false)
	}
	// Reservations have a foreign key to scheduler_tasks. Fail closed on
	// reservation failure and allow cleanup even after client disconnect.
	if p.Amount != "" {
		reservation, err := s.Billing.Reserve(ctx, billing.Task{WorkspaceID: s.WorkspaceID, ProjectID: s.ProjectID, TaskID: t.TaskID}, s.KeyID, p.Amount, p.Currency, time.Now().Add(p.Timeout))
		reserved := err == nil
		if reserved {
			err = s.repo.Admit(ctx, reservation, gate)
		}
		if err != nil {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			_, rejectErr := s.Scheduler.Reject(cleanup, t)
			if reserved && rejectErr == nil {
				err = errors.Join(err, s.Billing.Release(cleanup, reservation))
			}
			return protocol.Task{}, errors.Join(err, rejectErr)
		}
	}
	s.wakeOutbound(ctx, t)
	return scheduled(t, nil)
}

func (s *dispatch) Cancel(ctx context.Context, alias, id string) (protocol.Task, error) {
	p, err := s.route(ctx, protocol.Target{Action: "cancel", Alias: alias, TaskID: id})
	if err != nil {
		return protocol.Task{}, err
	}
	if !p.Cancel {
		return protocol.Task{}, protocol.ErrState
	}
	if p.Remote != nil {
		return s.exchange(ctx, p, protocol.Message{Alias: p.Alias, TaskID: id}, "cancel")
	}
	prior, err := s.repo.Get(ctx, p.Alias, id, false)
	if err != nil {
		return protocol.Task{}, err
	}
	if prior.ID != id || prior.Alias != p.Alias {
		return protocol.Task{}, protocol.ErrDenied
	}
	ref := s.ref(p.Alias, id)
	ref.Version = prior.Version
	task, err := s.Scheduler.Cancel(ctx, ref)
	if target := task.CancelTarget; err == nil && target != nil && s.NotifyCancel != nil {
		notify, done := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer done()
		_ = s.NotifyCancel(notify, task.TaskKey, target.Agent, target.AttemptID)
	}
	return scheduled(task, err)
}
func (s *dispatch) Get(ctx context.Context, alias, id string, results bool) (protocol.Task, error) {
	p, err := s.route(ctx, protocol.Target{Action: "read", Alias: alias, TaskID: id})
	if err != nil {
		return protocol.Task{}, err
	}
	t, err := s.repo.Get(ctx, p.Alias, id, results)
	if err != nil {
		return protocol.Task{}, err
	}
	if t.Alias != p.Alias || t.ID != id {
		return protocol.Task{}, protocol.ErrDenied
	}
	if p.Remote != nil && !t.Terminal() && !t.Interrupted() {
		return s.exchange(ctx, p, protocol.Message{Alias: p.Alias, TaskID: id}, "reconcile")
	}
	return t, nil
}
func (s *dispatch) List(ctx context.Context, q protocol.Query) (protocol.Page, error) {
	if _, err := s.Resolve(ctx, protocol.Target{Alias: q.Alias, Action: "read"}); err != nil {
		return protocol.Page{}, err
	}
	return s.repo.List(ctx, q)
}
func (s *dispatch) Push(ctx context.Context, alias, id, action string, c protocol.PushConfig) ([]protocol.PushConfig, error) {
	p, err := s.Resolve(ctx, protocol.Target{Action: "read", Alias: alias, TaskID: id})
	if err != nil {
		return nil, err
	}
	if !p.Push {
		return nil, protocol.ErrDenied
	}
	return s.repo.Push(ctx, p.Alias, id, action, c)
}

// BudgetGate blocks claims until the matching reservation is durable.
const BudgetGate = "corgi.internal/pending-budget"

func submissionError(err error) error {
	switch {
	case errors.Is(err, scheduler.ErrConflict):
		return &protocol.TargetError{Reason: "idempotency_conflict", Err: protocol.ErrState}
	case errors.Is(err, scheduler.ErrInvalid):
		return protocol.ErrInvalid
	case errors.Is(err, scheduler.ErrTransition):
		return protocol.ErrState
	default:
		return err
	}
}
