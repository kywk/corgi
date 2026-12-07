package gateway

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lib/pq"
)

// SessionKind separates the two kinds of identity that keep a session open.
type SessionKind string

const (
	SessionKindNode          SessionKind = "node"
	SessionKindModelProvider SessionKind = "model_provider"
)

func (k SessionKind) valid() bool { return k == SessionKindNode || k == SessionKindModelProvider }

// SessionKey identifies the waiting party: a node_id or a provider_id.
type SessionKey struct {
	Kind SessionKind
	ID   string
}

// WakeReason is the value of state.session.wake_reason. Node and provider
// reasons share one type; the contract lists which ones each kind may use.
type WakeReason string

const (
	WakeHeartbeat WakeReason = "heartbeat"
	WakeTimeout   WakeReason = "timeout"
	WakeWork      WakeReason = "work"
	WakeLease     WakeReason = "lease"
	WakePolicy    WakeReason = "policy"
	WakeCall      WakeReason = "call"
	WakeReplaced  WakeReason = "replaced"
	// WakeRecheck is internal. It means "a notification may have been lost, read
	// the state again". It is never reported to a client as a wake_reason; the
	// transport reports heartbeat/timeout for it as appropriate.
	WakeRecheck WakeReason = "recheck"
)

// notifyChannel is the PostgreSQL channel shared by every Gateway instance.
const notifyChannel = "corgi_session"

// maxNotifyPayload keeps pg_notify far below PostgreSQL's 8000 byte limit.
const maxNotifyPayload = 1024

// Notification is a hint that the state of one identity changed. It never
// carries state, tokens or inference content: receivers read the database.
type Notification struct {
	Key SessionKey
	// SessionID limits delivery to one session of the identity. Empty means
	// every session of the identity.
	SessionID string
	Reason    WakeReason
	// received is set by the receiving instance when the notification is
	// delivered, so the transport can observe commit-to-send latency.
	received time.Time
}

type notifyWire struct {
	Kind      SessionKind `json:"k"`
	ID        string      `json:"i"`
	SessionID string      `json:"s,omitempty"`
	Reason    WakeReason  `json:"r"`
	Origin    string      `json:"o,omitempty"`
}

func (n Notification) validate() error {
	if !n.Key.Kind.valid() || n.Key.ID == "" || n.Reason == "" || n.Reason == WakeRecheck {
		return errors.New("notification requires a kind, an identity and a wake reason")
	}
	return nil
}

// NotifyExecer is the part of *sql.Tx, *sql.Conn and *sql.DB that NOTIFY needs.
type NotifyExecer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// SessionNotifier is the stable seam used by the node session (OS03) and the
// inference provider session (OS09) code.
//
//   - Notify is called inside the writing transaction. PostgreSQL publishes the
//     message only when that transaction commits. The in-memory implementation
//     has no transaction to follow and delivers immediately.
//   - Subscribe registers a waiter before the caller reads the state, so a
//     notification that arrives while the state is being read is not lost.
type SessionNotifier interface {
	Notify(ctx context.Context, q NotifyExecer, n Notification) error
	Subscribe(key SessionKey, sessionID string) *Subscription
}

// NotifyTx sends n with the transaction q. Prefer SessionNotifier.Notify in
// code that must also work with the in-memory notifier.
func NotifyTx(ctx context.Context, q NotifyExecer, n Notification) error {
	return notifyTx(ctx, q, n, "")
}

func notifyTx(ctx context.Context, q NotifyExecer, n Notification, origin string) error {
	if err := n.validate(); err != nil {
		return err
	}
	payload, err := json.Marshal(notifyWire{Kind: n.Key.Kind, ID: n.Key.ID, SessionID: n.SessionID, Reason: n.Reason, Origin: origin})
	if err != nil {
		return err
	}
	if len(payload) > maxNotifyPayload {
		return errors.New("notification payload is too large")
	}
	_, err = q.ExecContext(ctx, `SELECT pg_notify($1, $2)`, notifyChannel, string(payload))
	return err
}

// reasonRank decides which reason survives when several notifications coalesce
// for one waiter. Every state message is complete, so only one is needed.
func reasonRank(r WakeReason) int {
	switch r {
	case WakeReplaced:
		return 6
	case WakeLease:
		return 5
	case WakePolicy:
		return 4
	case WakeWork, WakeCall:
		return 3
	case WakeRecheck:
		return 1
	}
	return 2
}

// Subscription is one registered waiter. Its channel signals that Take has a
// pending notification; notifications coalesce into the strongest reason.
type Subscription struct {
	key       SessionKey
	sessionID string
	hub       *notifyHub
	signal    chan struct{}

	mu      sync.Mutex
	pending *Notification
	closed  bool
}

// Ready is signalled when Take would return a notification.
func (s *Subscription) Ready() <-chan struct{} { return s.signal }

// Take returns the coalesced pending notification, if any, and clears it.
func (s *Subscription) Take() (Notification, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending == nil {
		return Notification{}, false
	}
	n := *s.pending
	s.pending = nil
	return n, true
}

// Close unregisters the waiter. It is safe to call more than once.
func (s *Subscription) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	s.mu.Unlock()
	s.hub.remove(s)
}

func (s *Subscription) deliver(n Notification) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	if s.pending == nil || reasonRank(n.Reason) > reasonRank(s.pending.Reason) {
		// Keep the oldest receive time of the strongest reason's batch.
		if s.pending != nil && !s.pending.received.IsZero() && (n.received.IsZero() || s.pending.received.Before(n.received)) {
			n.received = s.pending.received
		}
		s.pending = &n
	}
	s.mu.Unlock()
	select {
	case s.signal <- struct{}{}:
	default:
	}
}

// notifyHub registers waiters by identity and fans notifications out to them.
type notifyHub struct {
	mu      sync.Mutex
	waiters map[SessionKey]map[*Subscription]struct{}
}

func newNotifyHub() *notifyHub {
	return &notifyHub{waiters: make(map[SessionKey]map[*Subscription]struct{})}
}

func (h *notifyHub) subscribe(key SessionKey, sessionID string) *Subscription {
	s := &Subscription{key: key, sessionID: sessionID, hub: h, signal: make(chan struct{}, 1)}
	h.mu.Lock()
	set := h.waiters[key]
	if set == nil {
		set = make(map[*Subscription]struct{})
		h.waiters[key] = set
	}
	set[s] = struct{}{}
	h.mu.Unlock()
	return s
}

func (h *notifyHub) remove(s *Subscription) {
	h.mu.Lock()
	if set := h.waiters[s.key]; set != nil {
		delete(set, s)
		if len(set) == 0 {
			delete(h.waiters, s.key)
		}
	}
	h.mu.Unlock()
}

func (h *notifyHub) deliver(n Notification) {
	if n.received.IsZero() {
		n.received = time.Now()
	}
	h.mu.Lock()
	targets := make([]*Subscription, 0, len(h.waiters[n.Key]))
	for s := range h.waiters[n.Key] {
		if n.SessionID == "" || s.sessionID == n.SessionID {
			targets = append(targets, s)
		}
	}
	h.mu.Unlock()
	for _, s := range targets {
		s.deliver(n)
	}
}

// recheckAll wakes every waiter so each re-reads its state. It is the
// substitute for notifications while the LISTEN connection is down.
func (h *notifyHub) recheckAll() {
	h.mu.Lock()
	var targets []*Subscription
	for _, set := range h.waiters {
		for s := range set {
			targets = append(targets, s)
		}
	}
	h.mu.Unlock()
	now := time.Now()
	for _, s := range targets {
		s.deliver(Notification{Key: s.key, SessionID: s.sessionID, Reason: WakeRecheck, received: now})
	}
}

func (h *notifyHub) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	total := 0
	for _, set := range h.waiters {
		total += len(set)
	}
	return total
}

// MemoryNotifier is the in-process SessionNotifier for tests of code built on
// the seam. It ignores the transaction and delivers immediately.
type MemoryNotifier struct{ hub *notifyHub }

func NewMemoryNotifier() *MemoryNotifier { return &MemoryNotifier{hub: newNotifyHub()} }

func (m *MemoryNotifier) Notify(_ context.Context, _ NotifyExecer, n Notification) error {
	if err := n.validate(); err != nil {
		return err
	}
	m.hub.deliver(n)
	return nil
}

func (m *MemoryNotifier) Subscribe(key SessionKey, sessionID string) *Subscription {
	return m.hub.subscribe(key, sessionID)
}

// Recheck simulates a lost notification or a reconnected LISTEN connection.
func (m *MemoryNotifier) Recheck() { m.hub.recheckAll() }

// Waiters reports the registered waiter count, for assertions.
func (m *MemoryNotifier) Waiters() int { return m.hub.count() }

// pgNotifier receives notifications over one LISTEN connection per instance.
// While that connection is down it wakes every waiter on a short period so the
// transport falls back to reading the database.
type pgNotifier struct {
	dsn      string
	hub      *notifyHub
	origin   string
	fallback time.Duration
	up       atomic.Bool

	listener *pq.Listener
	events   chan pq.ListenerEventType
}

func newPGNotifier(dsn string, fallback time.Duration) *pgNotifier {
	var raw [8]byte
	_, _ = rand.Read(raw[:])
	return &pgNotifier{dsn: dsn, hub: newNotifyHub(), origin: hex.EncodeToString(raw[:]), fallback: fallback,
		events: make(chan pq.ListenerEventType, 16)}
}

func (p *pgNotifier) Notify(ctx context.Context, q NotifyExecer, n Notification) error {
	return notifyTx(ctx, q, n, p.origin)
}

func (p *pgNotifier) Subscribe(key SessionKey, sessionID string) *Subscription {
	return p.hub.subscribe(key, sessionID)
}

// ListenerUp reports whether the LISTEN connection is established.
func (p *pgNotifier) ListenerUp() bool { return p.up.Load() }

// run blocks until ctx ends. It owns the pq.Listener, which reconnects by itself.
func (p *pgNotifier) run(ctx context.Context) {
	p.listener = pq.NewListener(p.dsn, time.Second, 30*time.Second, func(ev pq.ListenerEventType, err error) {
		if err != nil && ev != pq.ListenerEventConnected {
			log.Print("gateway: notification listener is unavailable")
		}
		select {
		case p.events <- ev:
		default:
		}
	})
	defer p.listener.Close()
	listening := false
	ensureListen := func() {
		if listening {
			return
		}
		if err := p.listener.Listen(notifyChannel); err == nil || errors.Is(err, pq.ErrChannelAlreadyOpen) {
			listening = true
		}
	}
	ensureListen()
	ticker := time.NewTicker(p.fallback)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			p.up.Store(false)
			return
		case ev := <-p.events:
			switch ev {
			case pq.ListenerEventConnected, pq.ListenerEventReconnected:
				ensureListen()
				p.up.Store(listening)
				// Notifications sent while the connection was down are gone.
				p.hub.recheckAll()
			case pq.ListenerEventDisconnected, pq.ListenerEventConnectionAttemptFailed:
				p.up.Store(false)
			}
		case <-ticker.C:
			if !p.up.Load() {
				ensureListen()
				p.hub.recheckAll()
			}
		case msg := <-p.listener.Notify:
			if msg == nil {
				// pq sends nil after it re-established the connection.
				p.hub.recheckAll()
				continue
			}
			p.receive(msg.Extra)
		}
	}
}

func (p *pgNotifier) receive(payload string) {
	var wire notifyWire
	if json.Unmarshal([]byte(payload), &wire) != nil {
		return
	}
	n := Notification{Key: SessionKey{Kind: wire.Kind, ID: wire.ID}, SessionID: wire.SessionID, Reason: wire.Reason}
	if n.validate() != nil {
		return
	}
	// A replacement already took effect locally on the instance that sent it.
	if n.Reason == WakeReplaced && wire.Origin == p.origin {
		return
	}
	p.hub.deliver(n)
}
