package gateway

import (
	"fmt"
	"runtime"
	"sort"
	"sync"
	"time"
)

type sessionTransportKey struct {
	kind      SessionKind
	transport string
}

type sessionWakeKey struct {
	kind   SessionKind
	reason string
}

// sessionMetrics holds the process-local counters of the session transport.
// Labels come from fixed sets, so cardinality stays bounded.
type sessionMetrics struct {
	mu          sync.Mutex
	sessions    map[sessionTransportKey]int
	pollWaiters map[SessionKind]int
	wakes       map[sessionWakeKey]uint64
	wakeLatency map[sessionTransportKey]*latencyDistribution
	supersedes  map[SessionKind]uint64
	fallbacks   map[SessionKind]uint64
	listenerUp  func() bool
}

func newSessionMetrics() *sessionMetrics {
	return &sessionMetrics{
		sessions: map[sessionTransportKey]int{}, pollWaiters: map[SessionKind]int{},
		wakes: map[sessionWakeKey]uint64{}, wakeLatency: map[sessionTransportKey]*latencyDistribution{},
		supersedes: map[SessionKind]uint64{}, fallbacks: map[SessionKind]uint64{},
	}
}

func knownKind(k SessionKind) SessionKind {
	if k.valid() {
		return k
	}
	return SessionKindNode
}

func knownReason(r WakeReason) string {
	switch r {
	case WakeHeartbeat, WakeTimeout, WakeWork, WakeLease, WakePolicy, WakeCall, WakeReplaced:
		return string(r)
	}
	return "other"
}

func (m *sessionMetrics) add(kind SessionKind, transport string, delta int) {
	m.mu.Lock()
	m.sessions[sessionTransportKey{knownKind(kind), transport}] += delta
	m.mu.Unlock()
}

func (m *sessionMetrics) addPoll(kind SessionKind, delta int) {
	m.mu.Lock()
	m.pollWaiters[knownKind(kind)] += delta
	m.mu.Unlock()
}

func (m *sessionMetrics) wake(kind SessionKind, reason WakeReason) {
	m.mu.Lock()
	m.wakes[sessionWakeKey{knownKind(kind), knownReason(reason)}]++
	m.mu.Unlock()
}

func (m *sessionMetrics) latency(kind SessionKind, transport string, elapsed time.Duration) {
	m.mu.Lock()
	key := sessionTransportKey{knownKind(kind), transport}
	d := m.wakeLatency[key]
	if d == nil {
		d = new(latencyDistribution)
		m.wakeLatency[key] = d
	}
	d.observe(elapsed.Seconds())
	m.mu.Unlock()
}

func (m *sessionMetrics) superseded(kind SessionKind) {
	m.mu.Lock()
	m.supersedes[knownKind(kind)]++
	m.mu.Unlock()
}

func (m *sessionMetrics) transportFallbacks(kind SessionKind, n uint64) {
	m.mu.Lock()
	m.fallbacks[knownKind(kind)] += n
	m.mu.Unlock()
}

var sessionKinds = []SessionKind{SessionKindNode, SessionKindModelProvider}

func (m *sessionMetrics) write(out *metricText) {
	m.mu.Lock()
	sessions := make(map[sessionTransportKey]int, len(m.sessions))
	for k, v := range m.sessions {
		sessions[k] = v
	}
	polls := make(map[SessionKind]int, len(m.pollWaiters))
	for k, v := range m.pollWaiters {
		polls[k] = v
	}
	wakes := make(map[sessionWakeKey]uint64, len(m.wakes))
	for k, v := range m.wakes {
		wakes[k] = v
	}
	latency := make(map[sessionTransportKey]latencyDistribution, len(m.wakeLatency))
	for k, v := range m.wakeLatency {
		latency[k] = *v
	}
	supersedes, fallbacks := map[SessionKind]uint64{}, map[SessionKind]uint64{}
	for k, v := range m.supersedes {
		supersedes[k] = v
	}
	for k, v := range m.fallbacks {
		fallbacks[k] = v
	}
	up := m.listenerUp
	m.mu.Unlock()

	out.family("goroutines", "gauge", "Goroutines in this Gateway process.")
	out.sample("goroutines", "", runtime.NumGoroutine())
	out.family("sessions_active", "gauge", "Sessions with an open WebSocket or a hanging long poll on this instance.")
	for _, kind := range sessionKinds {
		for _, transport := range []string{"websocket", "long_poll"} {
			out.sample("sessions_active", fmt.Sprintf(`{kind=%q,transport=%q}`, kind, transport), max(0, sessions[sessionTransportKey{kind, transport}]))
		}
	}
	out.family("poll_waiters", "gauge", "Long polls currently hanging on this instance.")
	for _, kind := range sessionKinds {
		out.sample("poll_waiters", fmt.Sprintf(`{kind=%q}`, kind), max(0, polls[kind]))
	}
	out.family("session_wake_total", "counter", "State messages sent to sessions by wake reason.")
	keys := make([]sessionWakeKey, 0, len(wakes))
	for k := range wakes {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		return keys[i].kind+"/"+SessionKind(keys[i].reason) < keys[j].kind+"/"+SessionKind(keys[j].reason)
	})
	for _, k := range keys {
		out.sample("session_wake_total", fmt.Sprintf(`{kind=%q,reason=%q}`, k.kind, k.reason), wakes[k])
	}
	out.family("wake_latency_seconds", "histogram", "Time from receiving a committed notification to sending the state message.")
	for _, kind := range sessionKinds {
		for _, transport := range []string{"websocket", "long_poll"} {
			out.histogram("wake_latency_seconds", fmt.Sprintf(`kind=%q,transport=%q`, kind, transport), latency[sessionTransportKey{kind, transport}])
		}
	}
	out.family("session_superseded_total", "counter", "Requests and connections ended because a newer session exists.")
	out.family("transport_fallback_total", "counter", "Transport switches reported by clients when opening a session.")
	for _, kind := range sessionKinds {
		out.sample("session_superseded_total", fmt.Sprintf(`{kind=%q}`, kind), supersedes[kind])
		out.sample("transport_fallback_total", fmt.Sprintf(`{kind=%q}`, kind), fallbacks[kind])
	}
	listener := 0
	if up != nil && up() {
		listener = 1
	}
	out.gauge("notify_listener_up", "Whether this instance's PostgreSQL LISTEN connection is established.", listener)
}
