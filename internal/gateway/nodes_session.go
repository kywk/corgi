package gateway

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"
	"github.com/whippet/corgi/internal/modelmeter"
)

// Node sessions (contracts/node-sessions-v1.md, OS03).
//
// A node keeps one session row. The session id embeds the epoch
// ("sess-<epoch>-<random>"), so a request for an older session is told apart
// from a request for an unknown one without keeping history: older epoch means
// session_superseded, anything else not_found.

const (
	// nodeSessionRetention is how long a silent session still answers
	// session_expired before it becomes not_found.
	nodeSessionRetention  = 10 * time.Minute
	nodeSessionLabelLimit = 64
	notifyWorkNodeLimit   = 500
)

var (
	errSessionSuperseded = &apiError{http.StatusConflict, "session_superseded", "session has been superseded by a newer session"}
	errSessionExpired    = &apiError{http.StatusConflict, "session_expired", "session expired without heartbeat"}
)

func (g *Gateway) nodeSessionRoutes() {
	handler := nodeSessionHandler{g}
	g.route("POST /v1/nodes/{node_id}/sessions", gateNode, "node.session.open", openNodeSession)
	g.route("DELETE /v1/nodes/{node_id}/sessions/{session_id}", gateNode, "node.session.close", closeNodeSession)
	g.mux.HandleFunc("GET /v1/nodes/{node_id}/sessions/{session_id}/stream", func(w http.ResponseWriter, r *http.Request) {
		g.sessions.ServeStream(w, r, handler)
	})
	g.mux.HandleFunc("POST /v1/nodes/{node_id}/sessions/{session_id}/poll", func(w http.ResponseWriter, r *http.Request) {
		g.sessions.ServePoll(w, r, handler)
	})
}

// nodeSession is the stored session of one node.
type nodeSession struct {
	SessionID       string
	Epoch           int64
	Transport       *string
	OpenedAt        time.Time
	LastSeenAt      time.Time
	ClosedAt        *time.Time
	CredentialID    *string
	ModelAccounting bool
}

func (op *operation) nodeSession(nodeID string) (nodeSession, bool, error) {
	var s nodeSession
	err := op.row(`SELECT session_id,epoch,transport,opened_at,last_seen_at,closed_at,credential_id,model_accounting
		FROM gateway_node_sessions WHERE node_id=$1`, nodeID).
		Scan(&s.SessionID, &s.Epoch, &s.Transport, &s.OpenedAt, &s.LastSeenAt, &s.ClosedAt, &s.CredentialID, &s.ModelAccounting)
	if errors.Is(err, sql.ErrNoRows) {
		return s, false, nil
	}
	s.OpenedAt, s.LastSeenAt = s.OpenedAt.UTC(), s.LastSeenAt.UTC()
	return s, err == nil, err
}

// sessionEpoch reads the epoch out of a session id made by newNodeSessionID.
func sessionEpoch(id string) int64 {
	rest, ok := strings.CutPrefix(id, "sess-")
	if !ok {
		return 0
	}
	digits, _, ok := strings.Cut(rest, "-")
	if !ok {
		return 0
	}
	epoch, err := strconv.ParseInt(digits, 10, 64)
	if err != nil || epoch <= 0 {
		return 0
	}
	return epoch
}

func newNodeSessionID(epoch int64) (string, error) {
	var raw [10]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return fmt.Sprintf("sess-%d-%s", epoch, hex.EncodeToString(raw[:])), nil
}

// expiresAt is when silence ends the session.
func (s nodeSession) expiresAt(ttl time.Duration) time.Time { return s.LastSeenAt.Add(ttl) }

// connected reports an open session that is not silent beyond the lease.
func (s nodeSession) connected(now time.Time, ttl time.Duration) bool {
	return s.ClosedAt == nil && !now.After(s.expiresAt(ttl))
}

// check decides what a request for sessionID may do. It writes nothing, so the
// refusal can roll its transaction back.
func (s nodeSession) check(found bool, sessionID string, now time.Time, ttl time.Duration) error {
	if !found {
		return errNotFound
	}
	if sessionID != s.SessionID {
		if epoch := sessionEpoch(sessionID); epoch > 0 && epoch < s.Epoch {
			return errSessionSuperseded
		}
		return errNotFound
	}
	if s.ClosedAt != nil {
		return errNotFound
	}
	if now.After(s.expiresAt(ttl)) {
		if now.After(s.expiresAt(ttl).Add(nodeSessionRetention)) {
			return errNotFound
		}
		return errSessionExpired
	}
	return nil
}

// --- Endpoints -------------------------------------------------------------

func openNodeSession(op *operation) (reply, error) {
	var body struct {
		ProtocolVersion    *int   `json:"protocol_version"`
		ClientName         string `json:"client_name"`
		ClientVersion      string `json:"client_version"`
		TransportFallbacks *int   `json:"transport_fallbacks"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if body.ProtocolVersion == nil || *body.ProtocolVersion != 1 {
		return reply{}, invalid("protocol_version must be 1")
	}
	for _, label := range []string{body.ClientName, body.ClientVersion} {
		if label != "" && !validLabel(label, nodeSessionLabelLimit) {
			return reply{}, invalid("client_name and client_version must be 1 to 64 characters")
		}
	}
	if body.TransportFallbacks != nil && *body.TransportFallbacks < 0 {
		return reply{}, invalid("transport_fallbacks must not be negative")
	}
	n, err := op.node(op.actor.nodeID)
	if err != nil {
		return reply{}, err
	}
	if n.LastHeartbeatAt == nil {
		return reply{}, errState // the node has not registered yet
	}
	prior, hadPrior, err := op.nodeSession(n.ID)
	if err != nil {
		return reply{}, err
	}
	epoch := int64(1)
	if hadPrior {
		epoch = prior.Epoch + 1
	}
	sessionID, err := newNodeSessionID(epoch)
	if err != nil {
		return reply{}, err
	}
	accounting := op.request.Header.Get(modelmeter.AccountingHeader) == "1"
	if _, err := op.exec(`INSERT INTO gateway_node_sessions
		(node_id,session_id,epoch,protocol_version,transport,client_name,client_version,opened_at,last_seen_at,closed_at,credential_id,model_accounting)
		VALUES ($1,$2,$3,1,NULL,$4,$5,$6,$6,NULL,$7,$8)
		ON CONFLICT (node_id) DO UPDATE SET session_id=EXCLUDED.session_id,epoch=EXCLUDED.epoch,
			protocol_version=EXCLUDED.protocol_version,transport=NULL,client_name=EXCLUDED.client_name,
			client_version=EXCLUDED.client_version,opened_at=EXCLUDED.opened_at,last_seen_at=EXCLUDED.last_seen_at,
			closed_at=NULL,credential_id=EXCLUDED.credential_id,model_accounting=EXCLUDED.model_accounting`,
		n.ID, sessionID, epoch, body.ClientName, body.ClientVersion, op.now, nilID(op.actor.credentialID), accounting); err != nil {
		return reply{}, err
	}
	if hadPrior && prior.ClosedAt == nil {
		// The older session learns it was superseded when it reads its state.
		if err := op.notifySession(Notification{Key: SessionKey{SessionKindNode, n.ID}, SessionID: prior.SessionID, Reason: WakePolicy}); err != nil {
			return reply{}, err
		}
	}
	if body.TransportFallbacks != nil && *body.TransportFallbacks > 0 && op.gateway.sessions != nil {
		op.gateway.sessions.RecordTransportFallbacks(SessionKindNode, uint64(*body.TransportFallbacks))
	}
	op.event.NodeID = n.ID
	prefix := "/v1/nodes/" + n.ID + "/sessions/" + sessionID
	return respond(200, map[string]any{
		"session_id": sessionID,
		"epoch":      epoch,
		"transports": map[string]string{"websocket": prefix + "/stream", "long_poll": prefix + "/poll"},

		"heartbeat_interval_seconds": int64(op.gateway.heartbeat / time.Second),
		"lease_ttl_seconds":          int64(op.gateway.leaseTTL / time.Second),
		"poll_wait_max_seconds":      int64(op.gateway.sessions.pollWait(time.Hour) / time.Second),
		"model_call_timeout_seconds": int64(op.gateway.callTimeout() / time.Second),
	}), nil
}

func closeNodeSession(op *operation) (reply, error) {
	nodeID, sessionID := op.actor.nodeID, op.request.PathValue("session_id")
	s, found, err := op.nodeSession(nodeID)
	if err != nil {
		return reply{}, err
	}
	// A silent session may still be closed; only superseded or unknown ones may not.
	if err := s.check(found, sessionID, op.now, op.gateway.leaseTTL); err != nil && !errors.Is(err, errSessionExpired) {
		return reply{}, err
	}
	if _, err := op.exec(`UPDATE gateway_node_sessions SET closed_at=$2 WHERE node_id=$1`, nodeID, op.now); err != nil {
		return reply{}, err
	}
	op.event.NodeID = nodeID
	return respond(204, nil), nil
}

// --- Transport handler -----------------------------------------------------

// nodeSessionHandler plugs node sessions into the session transport.
type nodeSessionHandler struct{ g *Gateway }

func (nodeSessionHandler) Kind() SessionKind { return SessionKindNode }

// Authorize checks the Bearer token, the node in the path and the session.
func (h nodeSessionHandler) Authorize(r *http.Request) (SessionRef, error) {
	var ref SessionRef
	// The sweep expires leases every heartbeat interval and Authorize renews
	// nothing, so it takes part in the throttled expiry pass: when the pass is
	// not due it runs without the global lock and without expiring.
	if !h.g.sessionExpireDue() {
		r = r.WithContext(context.WithValue(r.Context(), lockFreeKey{}, true))
	}
	_, err := h.g.execute(r, gateNode, "", func(op *operation) (reply, error) {
		sessionID := r.PathValue("session_id")
		s, found, err := op.nodeSession(op.actor.nodeID)
		if err != nil {
			return reply{}, err
		}
		if err := s.check(found, sessionID, op.now, h.g.leaseTTL); err != nil {
			return reply{}, err
		}
		transport := "long_poll"
		if strings.HasSuffix(r.URL.Path, "/stream") {
			transport = "websocket"
		}
		accounting := r.Header.Get(modelmeter.AccountingHeader) == "1"
		if _, err := op.exec(`UPDATE gateway_node_sessions SET transport=$2,credential_id=$3,
			model_accounting=model_accounting OR $4 WHERE node_id=$1 AND session_id=$5`,
			op.actor.nodeID, transport, nilID(op.actor.credentialID), accounting, sessionID); err != nil {
			return reply{}, err
		}
		ref = SessionRef{Key: SessionKey{SessionKindNode, op.actor.nodeID}, SessionID: s.SessionID, Epoch: s.Epoch}
		return respond(200, nil), nil
	})
	return ref, err
}

// Heartbeat applies a session heartbeat to the node and its leases.
func (h nodeSessionHandler) Heartbeat(ctx context.Context, ref SessionRef, raw json.RawMessage) (SessionOutcome, error) {
	body, leases, err := sessionHeartbeatBody(raw)
	if err != nil {
		return SessionOutcome{}, err
	}
	return h.run(ctx, ref, body, true, len(leases) > 0 || bytes.Contains(body, []byte("agent_resource_capabilities")), func(op *operation) (SessionOutcome, error) {
		out, err := applyNodeHeartbeat(op)
		if err != nil {
			return SessionOutcome{}, err
		}
		state, hb, err := op.sessionState(out, false)
		if err != nil {
			return SessionOutcome{}, err
		}
		state.Wake = hasCancelRequest(hb.Assignments) || leasesDiffer(leases, hb.Assignments)
		return state, nil
	})
}

// State reads the current state after a notification, a timeout or a replacement.
func (h nodeSessionHandler) State(ctx context.Context, ref SessionRef, reason WakeReason) (SessionOutcome, error) {
	return h.run(ctx, ref, nil, false, false, func(op *operation) (SessionOutcome, error) {
		out, err := op.heartbeatReply()
		if err != nil {
			return SessionOutcome{}, err
		}
		state, hb, err := op.sessionState(out, reason == WakeWork)
		if err != nil {
			return SessionOutcome{}, err
		}
		if hasCancelRequest(hb.Assignments) {
			state.Wake, state.Reason = true, WakeLease
		}
		return state, nil
	})
}

// run opens a transaction for a session that already passed Authorize. The
// session, its epoch and its credential are checked again inside the
// transaction, so a heartbeat of a superseded session never renews a lease.
func (h nodeSessionHandler) run(ctx context.Context, ref SessionRef, body []byte, touch, needsLock bool, handle func(*operation) (SessionOutcome, error)) (SessionOutcome, error) {
	// An idle heartbeat or a state read touches only this node's rows, so it
	// skips the global lock. It takes it when it renews leases, reports resource
	// capabilities or is the one request per interval that runs the expiry pass,
	// and it retries with it when code that needs it asks (errNeedsLock).
	expireDue := touch && h.g.sessionExpireDue()
	lock := needsLock || expireDue
	out, err := h.runTx(ctx, ref, body, touch, lock, expireDue, handle)
	if errors.Is(err, errNeedsLock) && !lock {
		out, err = h.runTx(ctx, ref, body, touch, true, expireDue, handle)
	}
	return out, err
}

func (h nodeSessionHandler) runTx(ctx context.Context, ref SessionRef, body []byte, touch, lock, expireDue bool, handle func(*operation) (SessionOutcome, error)) (SessionOutcome, error) {
	g := h.g
	needsLock := lock // expire runs only under the lock
	tx, now, err := g.beginTransaction(ctx, lock)
	if err != nil {
		return SessionOutcome{}, err
	}
	defer tx.Rollback()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, "/v1/nodes/"+ref.Key.ID+"/heartbeat", bytes.NewReader(body))
	if err != nil {
		return SessionOutcome{}, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.SetPathValue("node_id", ref.Key.ID)
	op := operation{ctx: ctx, tx: tx, now: now, request: request, gateway: g, gate: gateNode,
		actor: principal{AdminIdentity: AdminIdentity{Actor: Actor{Kind: "node", ID: ref.Key.ID, Role: "node"}}, nodeID: ref.Key.ID}, lockFree: !lock}
	s, found, err := op.nodeSession(ref.Key.ID)
	if err != nil {
		return SessionOutcome{}, err
	}
	if found && s.CredentialID != nil {
		var active bool
		if err := op.row(`SELECT EXISTS (SELECT 1 FROM gateway_node_credentials WHERE id=$1 AND node_id=$2
			AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at>$3))`, *s.CredentialID, ref.Key.ID, now).Scan(&active); err != nil {
			return SessionOutcome{}, err
		}
		if !active {
			return SessionOutcome{}, errUnauthenticated
		}
		op.actor.credentialID = *s.CredentialID
	} else if found {
		return SessionOutcome{}, errUnauthenticated
	}
	if err := s.check(found, ref.SessionID, now, g.leaseTTL); err != nil {
		return SessionOutcome{}, err
	}
	if s.ModelAccounting {
		request.Header.Set(modelmeter.AccountingHeader, "1")
	}
	if touch {
		if _, err := op.exec(`UPDATE gateway_node_sessions SET last_seen_at=$2 WHERE node_id=$1`, ref.Key.ID, now); err != nil {
			return SessionOutcome{}, err
		}
		// A heartbeat that renews leases must see expired ones first. An idle
		// one shares the throttled pass; the sweep covers the rest.
		if needsLock {
			if err := op.expire(); err != nil {
				return SessionOutcome{}, err
			}
		}
	}
	out, err := handle(&op)
	if err != nil {
		return SessionOutcome{}, err
	}
	if err := op.commit(); err != nil {
		return SessionOutcome{}, err
	}
	return out, nil
}

// sessionHeartbeatBody removes the transport fields from a session heartbeat so
// it matches a /heartbeat body.
func sessionHeartbeatBody(raw json.RawMessage) ([]byte, []leaseReference, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	var fields map[string]json.RawMessage
	if raw[0] != '{' || json.Unmarshal(raw, &fields) != nil {
		return nil, nil, invalid("Expected a JSON object")
	}
	for _, name := range []string{"type", "seq", "wait_seconds"} {
		delete(fields, name)
	}
	clean, err := json.Marshal(fields)
	if err != nil {
		return nil, nil, invalid("Expected a JSON object")
	}
	var parsed struct {
		Leases []leaseReference `json:"leases"`
	}
	d := json.NewDecoder(bytes.NewReader(clean))
	if err := d.Decode(&parsed); err != nil && !errors.Is(err, io.EOF) {
		return nil, nil, invalid("Invalid heartbeat lease")
	}
	return clean, parsed.Leases, nil
}

func hasCancelRequest(assignments []assignment) bool {
	return slices.ContainsFunc(assignments, func(a assignment) bool { return a.CancelRequested })
}

// leasesDiffer reports whether the node's view of its leases differs from the Gateway's.
func leasesDiffer(reported []leaseReference, assignments []assignment) bool {
	if len(reported) != len(assignments) {
		return true
	}
	for _, a := range assignments {
		if !slices.Contains(reported, leaseReference{AttemptID: a.AttemptID, LeaseVersion: a.LeaseVersion}) {
			return true
		}
	}
	return false
}

// sessionState turns a heartbeat reply into the body of a state message.
func (op *operation) sessionState(out reply, work bool) (SessionOutcome, nodeHeartbeat, error) {
	hb, ok := out.body.(nodeHeartbeat)
	if !ok {
		return SessionOutcome{}, hb, errInternal
	}
	if !work || hb.Agent.ModelRoute == routeExternal {
		n, err := op.node(op.actor.nodeID)
		if err != nil {
			return SessionOutcome{}, hb, err
		}
		work, err = op.nodeWorkAvailable(n)
		if err != nil {
			return SessionOutcome{}, hb, err
		}
	}
	return SessionOutcome{Body: map[string]any{
		"agent":                      hb.Agent,
		"assignments":                hb.Assignments,
		"heartbeat_interval_seconds": hb.HeartbeatIntervalSeconds,
		"lease_ttl_seconds":          hb.LeaseTTLSeconds,
		"work_available":             work,
	}}, hb, nil
}

// nodeWorkAvailable is a cheap hint that a /claim might return work. It
// over-approximates: budgets and resource limits are left to /claim.
func (op *operation) nodeWorkAvailable(n Node) (bool, error) {
	if n.Status != "online" || n.AvailableSlots <= 0 {
		return false, nil
	}
	models, err := json.Marshal(n.freeWorkerModels())
	if err != nil {
		return false, err
	}
	var found bool
	err = op.row(`SELECT EXISTS (SELECT 1 FROM gateway_tasks t
		LEFT JOIN gateway_dispatches d ON d.task_id=t.id
		WHERE `+managedQueue+` AND `+managedDispatchableBinding+` AND EXISTS (SELECT 1 FROM gateway_node_projects np WHERE np.node_id=$1
			AND np.workspace_id=t.workspace_id AND np.project_id=t.project_id)
		AND (d.target_type='group' OR (t.capability=ANY($2)
			AND (t.agent_snapshot IS NULL OR t.agent_snapshot->>'model_route'=$4)))
		AND ($4<>'external' OR t.agent_snapshot IS NULL OR
			(t.agent_snapshot->>'model_route'='external' AND EXISTS (
				SELECT 1 FROM jsonb_to_recordset($3::jsonb) AS p(provider_id text, model_id text)
				WHERE (p.provider_id,p.model_id)=(t.agent_snapshot->>'provider_id',t.agent_snapshot->>'model_id')))))`,
		n.ID, pq.Array(n.Capabilities), string(models), n.ModelRoute).Scan(&found)
	return found, err
}

// --- Notifications ---------------------------------------------------------

// notifySession sends n inside the writing transaction; it is published on commit.
func (op *operation) notifySession(n Notification) error {
	if op.gateway.sessions == nil || op.gateway.sessions.Notifier() == nil {
		return nil
	}
	return op.gateway.sessions.Notifier().Notify(op.ctx, op.tx, n)
}

func (op *operation) notifyNode(nodeID string, reason WakeReason) error {
	if nodeID == "" {
		return nil
	}
	return op.notifySession(Notification{Key: SessionKey{SessionKindNode, nodeID}, Reason: reason})
}

// notifyNodes tells every listed node; the list is already deduplicated by the caller's query.
func (op *operation) notifyNodes(nodeIDs []string, reason WakeReason) error {
	for _, id := range nodeIDs {
		if err := op.notifyNode(id, reason); err != nil {
			return err
		}
	}
	return nil
}

// notifyQueuedTask wakes the connected nodes that may claim a task that just
// entered the queue: same Project, workspace scope, capability and model route.
func (op *operation) notifyQueuedTask(projectID, workspaceID, capability, modelRoute string) error {
	if op.gateway.sessions == nil || op.gateway.sessions.Notifier() == nil {
		return nil
	}
	rows, err := op.rows(`SELECT n.id FROM gateway_nodes n
		JOIN gateway_node_sessions s ON s.node_id=n.id AND s.closed_at IS NULL AND s.last_seen_at>$6
		WHERE n.enabled AND NOT n.draining AND EXISTS (SELECT 1 FROM gateway_node_projects np
			WHERE np.node_id=n.id AND np.workspace_id=$2 AND np.project_id=$1)
		AND ($3='' OR $3=ANY(n.capabilities)) AND ($4='' OR n.model_route=$4)
		ORDER BY n.id LIMIT $5`,
		projectID, workspaceID, capability, modelRoute, notifyWorkNodeLimit, op.now.Add(-op.gateway.leaseTTL))
	if err != nil {
		return err
	}
	nodes, err := collect(rows, func(row scanner) (string, error) {
		var id string
		return id, row.Scan(&id)
	})
	if err != nil {
		return err
	}
	return op.notifyNodes(nodes, WakeWork)
}

// sessionProjection is the connection view an admin sees on a node.
type sessionProjection struct {
	ConnectionState string
	Transport       *string
	LastSeenAt      *time.Time
	SessionEpoch    *int64
}

func projectSession(now time.Time, ttl time.Duration, transport *string, lastSeen *time.Time, epoch *int64, closed *time.Time) sessionProjection {
	p := sessionProjection{ConnectionState: "disconnected"}
	if lastSeen == nil {
		return p
	}
	seen := lastSeen.UTC()
	p.LastSeenAt = &seen
	if closed == nil && !now.After(seen.Add(ttl)) {
		p.ConnectionState, p.Transport, p.SessionEpoch = "connected", transport, epoch
	}
	return p
}

// lockFreeKey marks a session request that runs without the global advisory
// lock and without the lease expiry pass, because another session request ran
// the pass within sessionExpireEvery.
type lockFreeKey struct{}

const sessionExpireEvery = time.Second

// sessionExpireDue reports whether the caller should run the expiry pass. At
// most one session request per interval and instance does.
func (g *Gateway) sessionExpireDue() bool {
	now := time.Now().UnixNano()
	last := g.sessionExpireAt.Load()
	return now-last >= int64(sessionExpireEvery) && g.sessionExpireAt.CompareAndSwap(last, now)
}

var errNeedsLock = errors.New("gateway: session request needs the global lock")
