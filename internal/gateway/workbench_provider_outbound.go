package gateway

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/whippet/corgi/runtime"
)

// Outbound inference providers (node-sessions v1): the provider service opens
// a session, the Gateway offers calls, and the service accepts and answers
// them over HTTP. This file holds the connection mode, credentials, sessions
// and the SessionHandler; workbench_provider_calls.go holds the call machine.

const (
	providerInbound  = "inbound"
	providerOutbound = "outbound"

	providerTokenPrefix = "gw_provider_"
	// A heartbeat keeps the provider available for this long (available_until).
	providerAvailableFor = 60 * time.Second
	// A closed session answers 409 for this long, then 404.
	providerSessionRetention = 10 * time.Minute
	// Rotation keeps the old token for overlap_seconds, default one hour.
	providerRotateOverlap = 3600
	providerRotateMax     = 604800
)

var (
	errSessionSuperseded = &apiError{409, "session_superseded", "A newer session replaced this session"}
	errSessionExpired    = &apiError{409, "session_expired", "Session expired without a heartbeat"}
	errManagerRevision   = &apiError{409, "manager_revision_conflict", "Manager catalog revision conflicts with the stored catalog"}
)

func (g *Gateway) outboundProviderRoutes() {
	g.route("POST /v1/admin/workbench/providers/{provider_id}/credentials", adminSession, "provider.credential.issue", issueProviderCredential)
	g.route("POST /v1/admin/workbench/providers/{provider_id}/credentials/{credential_id}/rotate", adminSession, "provider.credential.rotate", rotateProviderCredential)
	g.route("DELETE /v1/admin/workbench/providers/{provider_id}/credentials/{credential_id}", adminSession, "provider.credential.revoke", revokeProviderCredential)
	g.mux.HandleFunc("POST /v1/model-providers/{provider_id}/sessions", routeHandler(g.openProviderSession))
	g.mux.HandleFunc("GET /v1/model-providers/{provider_id}/sessions/{session_id}/stream", func(w http.ResponseWriter, r *http.Request) {
		g.sessions.ServeStream(w, r, providerSessions{g})
	})
	g.mux.HandleFunc("POST /v1/model-providers/{provider_id}/sessions/{session_id}/poll", func(w http.ResponseWriter, r *http.Request) {
		g.sessions.ServePoll(w, r, providerSessions{g})
	})
	g.mux.HandleFunc("DELETE /v1/model-providers/{provider_id}/sessions/{session_id}", routeHandler(g.closeProviderSession))
	g.mux.HandleFunc("POST /v1/model-providers/{provider_id}/calls/{call_id}/accept", routeHandler(g.acceptProviderCall))
	g.mux.HandleFunc("POST /v1/model-providers/{provider_id}/calls/{call_id}/result", routeHandler(g.resultProviderCall))
}

// providerTx runs fn in a Gateway transaction that has no request actor.
// Returning an error rolls back; handlers that must persist a change and still
// answer with an error return nil and report the error through a variable.
func (g *Gateway) providerTx(ctx context.Context, fn func(op *operation) error) error {
	tx, now, err := g.transaction(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	op := operation{ctx: ctx, tx: tx, now: now, gateway: g}
	if err := fn(&op); err != nil {
		return err
	}
	return op.commit()
}

// providerRequestTx is providerTx for HTTP handlers: fn also sees the request.
func (g *Gateway) providerRequestTx(r *http.Request, fn func(op *operation) (reply, error)) (reply, error) {
	var out reply
	err := g.providerTx(r.Context(), func(op *operation) error {
		op.request = r
		var err error
		out, err = fn(op)
		return err
	})
	return out, err
}

func shortID(prefix string) (string, error) {
	var raw [12]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return prefix + base64.RawURLEncoding.EncodeToString(raw[:]), nil
}

// ---- credentials -----------------------------------------------------------

// ProviderCredential is the issue and rotate response. The token appears only
// in that response; the Gateway keeps its SHA-256 hash.
type ProviderCredential struct {
	CredentialID      string     `json:"credential_id"`
	CredentialType    string     `json:"credential_type"`
	Token             string     `json:"token"`
	CreatedAt         time.Time  `json:"created_at"`
	ExpiresAt         *time.Time `json:"expires_at"`
	PreviousExpiresAt *time.Time `json:"previous_expires_at,omitempty"`
}

func (op *operation) outboundProvider(id string) (workbenchProvider, error) {
	p, err := op.workbenchProvider(id)
	if err != nil {
		return p, err
	}
	if p.ConnectionMode != providerOutbound {
		return p, errState
	}
	return p, nil
}

func (op *operation) createProviderCredential(providerID string) (ProviderCredential, error) {
	secret, err := randomID(providerTokenPrefix)
	if err != nil {
		return ProviderCredential{}, err
	}
	id, err := shortID("cred-")
	if err != nil {
		return ProviderCredential{}, err
	}
	if _, err := op.exec(`INSERT INTO gateway_provider_credentials (credential_id,provider_id,credential_type,token_hash,created_at)
		VALUES ($1,$2,'bearer',$3,$4)`, id, providerID, tokenHash(secret), op.now); err != nil {
		return ProviderCredential{}, err
	}
	return ProviderCredential{CredentialID: id, CredentialType: "bearer", Token: secret, CreatedAt: op.now}, nil
}

func issueProviderCredential(op *operation) (reply, error) {
	if err := op.authorizeProviderAction(providerSettingsWrite, ""); err != nil {
		return reply{}, err
	}
	var body struct {
		CredentialType string `json:"credential_type"`
	}
	if err := decode(op.request, &body, true); err != nil {
		return reply{}, err
	}
	if body.CredentialType != "" && body.CredentialType != "bearer" {
		return reply{}, invalid("Only bearer credentials are supported; mtls is reserved")
	}
	id := op.request.PathValue("provider_id")
	if _, err := op.outboundProvider(id); err != nil {
		return reply{}, err
	}
	credential, err := op.createProviderCredential(id)
	if err != nil {
		return reply{}, err
	}
	op.event.ResourceID, op.event.CredentialID, op.event.ReasonCode = id, credential.CredentialID, "issued"
	return respond(http.StatusCreated, credential), nil
}

func rotateProviderCredential(op *operation) (reply, error) {
	if err := op.authorizeProviderAction(providerSettingsWrite, ""); err != nil {
		return reply{}, err
	}
	var body struct {
		OverlapSeconds *int64 `json:"overlap_seconds"`
	}
	if err := decode(op.request, &body, true); err != nil {
		return reply{}, err
	}
	overlap := int64(providerRotateOverlap)
	if body.OverlapSeconds != nil {
		overlap = *body.OverlapSeconds
	}
	if overlap < 0 || overlap > providerRotateMax {
		return reply{}, invalid("overlap_seconds must be between 0 and 604800")
	}
	id, credentialID := op.request.PathValue("provider_id"), op.request.PathValue("credential_id")
	if _, err := op.outboundProvider(id); err != nil {
		return reply{}, err
	}
	var revoked *time.Time
	var expires *time.Time
	if err := op.row(`SELECT revoked_at,expires_at FROM gateway_provider_credentials WHERE provider_id=$1 AND credential_id=$2`,
		id, credentialID).Scan(&revoked, &expires); err != nil {
		return reply{}, missing(err)
	}
	if revoked != nil || expires != nil && !expires.After(op.now) {
		return reply{}, errState
	}
	previousExpires := op.now.Add(time.Duration(overlap) * time.Second)
	if expires != nil && expires.Before(previousExpires) {
		previousExpires = *expires
	}
	credential, err := op.createProviderCredential(id)
	if err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`UPDATE gateway_provider_credentials SET expires_at=$3 WHERE provider_id=$1 AND credential_id=$2`,
		id, credentialID, previousExpires); err != nil {
		return reply{}, err
	}
	asUTC(&previousExpires)
	credential.PreviousExpiresAt = &previousExpires
	op.event.ResourceID, op.event.CredentialID, op.event.ReasonCode = id, credential.CredentialID, "rotated"
	return respond(http.StatusCreated, credential), nil
}

func revokeProviderCredential(op *operation) (reply, error) {
	if err := op.authorizeProviderAction(providerSettingsWrite, ""); err != nil {
		return reply{}, err
	}
	id, credentialID := op.request.PathValue("provider_id"), op.request.PathValue("credential_id")
	if !validID(id) || !validID(credentialID) {
		return reply{}, errNotFound
	}
	var found string
	if err := op.row(`UPDATE gateway_provider_credentials SET revoked_at=COALESCE(revoked_at,$3)
		WHERE provider_id=$1 AND credential_id=$2 RETURNING credential_id`, id, credentialID, op.now).Scan(&found); err != nil {
		return reply{}, missing(err)
	}
	// Sessions opened with this credential end now; the client sees 4001 or 401.
	rows, err := op.rows(`UPDATE gateway_model_provider_sessions SET closed_at=$3,close_reason='revoked'
		WHERE provider_id=$1 AND credential_id=$2 AND closed_at IS NULL RETURNING session_id`, id, credentialID, op.now)
	if err != nil {
		return reply{}, err
	}
	closed, err := collect(rows, func(row scanner) (string, error) {
		var s string
		err := row.Scan(&s)
		return s, err
	})
	if err != nil {
		return reply{}, err
	}
	if len(closed) != 0 {
		if err := op.sessionEnded(id, closed, "session_revoked"); err != nil {
			return reply{}, err
		}
	}
	op.event.ResourceID, op.event.CredentialID, op.event.ReasonCode = id, found, "revoked"
	return respond(http.StatusNoContent, nil), nil
}

// sessionEnded finishes the consequences of closing provider sessions: calls
// they had accepted become unknown and connected sessions are told to look again.
//
// Only revocation ends availability at once. After a close or an expiry the
// model stays eligible until available_until (last heartbeat + 60s), so a
// restarting service does not get running tasks canceled by the policy check;
// calls made meanwhile find no open session and end as not_sent.
func (op *operation) sessionEnded(providerID string, sessions []string, reason string) error {
	if reason == "session_revoked" {
		if _, err := op.exec(`UPDATE gateway_workbench_providers SET available_until=LEAST(COALESCE(available_until,$2),$2)
			WHERE id=$1 AND NOT EXISTS (SELECT 1 FROM gateway_model_provider_sessions WHERE provider_id=$1 AND closed_at IS NULL)`,
			providerID, op.now); err != nil {
			return err
		}
	}
	if err := op.finishCallsOfSessions(providerID, sessions, reason); err != nil {
		return err
	}
	return op.notifyProvider(providerID, WakePolicy)
}

func (op *operation) notifyProvider(providerID string, reason WakeReason) error {
	return op.gateway.sessions.Notifier().Notify(op.ctx, op.tx,
		Notification{Key: SessionKey{Kind: SessionKindModelProvider, ID: providerID}, Reason: reason})
}

// ---- authentication --------------------------------------------------------

type providerCredentialRef struct{ id, providerID string }

type rowQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func bearerToken(r *http.Request) (string, bool) {
	scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || token == "" || strings.ContainsAny(token, " \t") {
		return "", false
	}
	return token, true
}

// authenticateProvider resolves the Bearer token to a live credential. A token
// that is valid for another Provider answers 404, any other failure 401.
func authenticateProvider(ctx context.Context, q rowQuerier, r *http.Request) (providerCredentialRef, error) {
	token, ok := bearerToken(r)
	if !ok || !strings.HasPrefix(token, providerTokenPrefix) {
		return providerCredentialRef{}, errUnauthenticated
	}
	var c providerCredentialRef
	err := q.QueryRowContext(ctx, `SELECT credential_id,provider_id FROM gateway_provider_credentials
		WHERE token_hash=$1 AND credential_type='bearer' AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at>clock_timestamp())`,
		tokenHash(token)).Scan(&c.id, &c.providerID)
	if errors.Is(err, sql.ErrNoRows) {
		return c, errUnauthenticated
	}
	if err != nil {
		return c, err
	}
	if c.providerID != r.PathValue("provider_id") {
		return c, errNotFound
	}
	return c, nil
}

type providerSession struct {
	id, providerID, credentialID string
	epoch                        int64
	revision                     int64
	maxWorkers, busy, free       int64
	transport                    *string
	lastSeen                     time.Time
	closedAt                     *time.Time
	closeReason                  string
	now                          time.Time
}

const providerSessionFields = `session_id,provider_id,credential_id,epoch,revision,max_workers,busy_workers,free_slots,
	transport,last_seen_at,closed_at,COALESCE(close_reason,''),clock_timestamp()`

func scanProviderSession(row scanner) (providerSession, error) {
	var s providerSession
	err := row.Scan(&s.id, &s.providerID, &s.credentialID, &s.epoch, &s.revision, &s.maxWorkers, &s.busy, &s.free,
		&s.transport, &s.lastSeen, &s.closedAt, &s.closeReason, &s.now)
	return s, missing(err)
}

// fault reports why a request on this session must be refused: nil when the
// session is open and its last heartbeat is within the lease.
func (s providerSession) fault(leaseTTL time.Duration, now time.Time) *apiError {
	if s.closedAt != nil {
		if now.Sub(*s.closedAt) > providerSessionRetention && s.closeReason != "closed" {
			return errNotFound
		}
		switch s.closeReason {
		case "superseded":
			return errSessionSuperseded
		case "expired":
			return errSessionExpired
		case "revoked":
			return errUnauthenticated
		}
		return errNotFound
	}
	if now.Sub(s.lastSeen) > leaseTTL {
		return errSessionExpired
	}
	return nil
}

func (op *operation) providerSession(providerID, sessionID string) (providerSession, error) {
	return scanProviderSession(op.row(`SELECT `+providerSessionFields+` FROM gateway_model_provider_sessions
		WHERE provider_id=$1 AND session_id=$2`, providerID, sessionID))
}

// sessionCredentialLive reports whether the credential that opened a session
// can still authenticate.
func sessionCredentialLive(ctx context.Context, q rowQuerier, credentialID string) (bool, error) {
	var live bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM gateway_provider_credentials WHERE credential_id=$1
		AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at>clock_timestamp()))`, credentialID).Scan(&live)
	return live, err
}

// ---- opening and closing sessions -----------------------------------------

type providerOpenRequest struct {
	ProtocolVersion   *int     `json:"protocol_version"`
	ClientName        string   `json:"client_name"`
	ClientVersion     string   `json:"client_version"`
	TransportFallback int64    `json:"transport_fallbacks"`
	ManagerID         string   `json:"manager_id"`
	Revision          int64    `json:"revision"`
	Models            []string `json:"models"`
	MaxWorkers        int64    `json:"max_workers"`
	BusyWorkers       *int64   `json:"busy_workers"`
}

func (b providerOpenRequest) valid(providerID string) bool {
	if b.ProtocolVersion == nil || *b.ProtocolVersion != 1 || b.ManagerID != providerID || b.Revision <= 0 ||
		b.Models == nil || len(b.Models) > 4096 || b.MaxWorkers <= 0 || b.BusyWorkers == nil ||
		*b.BusyWorkers < 0 || *b.BusyWorkers > b.MaxWorkers || b.TransportFallback < 0 {
		return false
	}
	for _, label := range []string{b.ClientName, b.ClientVersion} {
		if n := utf8.RuneCountInString(label); n < 1 || n > 64 || !validLabel(label, 256) {
			return false
		}
	}
	for _, model := range b.Models {
		if !validProviderModelID(model) {
			return false
		}
	}
	return true
}

func (g *Gateway) openProviderSession(r *http.Request) (reply, error) {
	providerID := r.PathValue("provider_id")
	var body providerOpenRequest
	var opened SessionOpenedProvider
	_, err := g.providerRequestTx(r, func(op *operation) (reply, error) {
		cred, err := authenticateProvider(op.ctx, op.tx, r)
		if err != nil {
			return reply{}, err
		}
		if err := decode(r, &body, false); err != nil {
			return reply{}, err
		}
		if !body.valid(providerID) {
			return reply{}, invalid("Invalid session request or Manager catalog")
		}
		p, err := op.outboundProvider(providerID)
		if err != nil {
			return reply{}, err
		}
		models := slices.Clone(body.Models)
		slices.Sort(models)
		models = slices.Compact(models)
		var prior *int64
		if err := op.row(`SELECT manager_revision FROM gateway_workbench_providers WHERE id=$1`, providerID).Scan(&prior); err != nil {
			return reply{}, err
		}
		if prior != nil && body.Revision <= *prior {
			code, err := op.checkManagerCatalogRevision(providerID, *prior, providerCatalog{revision: body.Revision, models: models})
			if err != nil {
				return reply{}, err
			}
			if code != "" {
				return reply{}, errManagerRevision
			}
		}
		// A newer session ends every older one; calls the older ones accepted become unknown.
		rows, err := op.rows(`UPDATE gateway_model_provider_sessions SET closed_at=$2,close_reason='superseded'
			WHERE provider_id=$1 AND closed_at IS NULL RETURNING session_id`, providerID, op.now)
		if err != nil {
			return reply{}, err
		}
		older, err := collect(rows, func(row scanner) (string, error) {
			var s string
			err := row.Scan(&s)
			return s, err
		})
		if err != nil {
			return reply{}, err
		}
		if err := op.finishCallsOfSessions(providerID, older, "session_superseded"); err != nil {
			return reply{}, err
		}
		busy := *body.BusyWorkers
		capacity := body.MaxWorkers
		if err := op.saveProviderCatalog(providerSyncJob{id: providerID, kind: providerManager},
			providerCatalog{models: models, revision: body.Revision, capacity: capacityOf(capacity, busy)}); err != nil {
			return reply{}, err
		}
		sessionID, err := shortID("msess-")
		if err != nil {
			return reply{}, err
		}
		var epoch int64
		if err := op.row(`UPDATE gateway_workbench_providers SET session_epoch=COALESCE(session_epoch,0)+1,last_seen_at=$2,
			available_until=$3 WHERE id=$1 RETURNING session_epoch`, providerID, op.now, op.now.Add(providerAvailableFor)).Scan(&epoch); err != nil {
			return reply{}, err
		}
		if _, err := op.exec(`INSERT INTO gateway_model_provider_sessions
			(session_id,provider_id,epoch,credential_id,protocol_version,client_name,client_version,revision,max_workers,busy_workers,
			 free_slots,opened_at,last_seen_at) VALUES ($1,$2,$3,$4,1,$5,$6,$7,$8,$9,$10,$11,$11)`,
			sessionID, providerID, epoch, cred.id, body.ClientName, body.ClientVersion, body.Revision, body.MaxWorkers, busy,
			body.MaxWorkers-busy, op.now); err != nil {
			return reply{}, err
		}
		// The older sessions find out on their next read.
		if len(older) != 0 {
			if err := op.notifyProvider(providerID, WakePolicy); err != nil {
				return reply{}, err
			}
		}
		if _, err := op.promoteProviderCalls(providerID); err != nil {
			return reply{}, err
		}
		prefix := "/v1/model-providers/" + providerID + "/sessions/" + sessionID
		opened = SessionOpenedProvider{
			SessionID: sessionID, Epoch: epoch,
			Transports:               SessionTransports{WebSocket: prefix + "/stream", LongPoll: prefix + "/poll"},
			HeartbeatIntervalSeconds: int64(op.gateway.heartbeat / time.Second),
			LeaseTTLSeconds:          int64(op.gateway.leaseTTL / time.Second),
			PollWaitMaxSeconds:       int64(op.gateway.sessions.cfg.PollWaitMax / time.Second),
			ModelCallTimeoutSeconds:  int64(op.gateway.modelCallTimeout / time.Second),
		}
		op.event.ResourceID = p.ID
		return reply{}, nil
	})
	if err != nil {
		return reply{}, err
	}
	g.sessions.RecordTransportFallbacks(SessionKindModelProvider, uint64(body.TransportFallback))
	return respond(http.StatusOK, opened), nil
}

func capacityOf(max, busy int64) *runtime.ManagerCapacity {
	return &runtime.ManagerCapacity{MaxWorkers: max, BusyWorkers: busy}
}

// SessionOpenedProvider is the 200 response that opens a session.
type SessionOpenedProvider struct {
	SessionID                string            `json:"session_id"`
	Epoch                    int64             `json:"epoch"`
	Transports               SessionTransports `json:"transports"`
	HeartbeatIntervalSeconds int64             `json:"heartbeat_interval_seconds"`
	LeaseTTLSeconds          int64             `json:"lease_ttl_seconds"`
	PollWaitMaxSeconds       int64             `json:"poll_wait_max_seconds"`
	ModelCallTimeoutSeconds  int64             `json:"model_call_timeout_seconds"`
}

// SessionTransports lists the paths a client connects to after opening.
type SessionTransports struct {
	WebSocket string `json:"websocket"`
	LongPoll  string `json:"long_poll"`
}

func (g *Gateway) closeProviderSession(r *http.Request) (reply, error) {
	providerID, sessionID := r.PathValue("provider_id"), r.PathValue("session_id")
	return g.providerRequestTx(r, func(op *operation) (reply, error) {
		if _, err := authenticateProvider(op.ctx, op.tx, r); err != nil {
			return reply{}, err
		}
		if !validID(sessionID) {
			return reply{}, errNotFound
		}
		s, err := op.providerSession(providerID, sessionID)
		if err != nil {
			return reply{}, err
		}
		if s.closedAt != nil && s.closeReason == "closed" {
			return reply{}, errNotFound
		}
		if s.closedAt == nil {
			if _, err := op.exec(`UPDATE gateway_model_provider_sessions SET closed_at=$2,close_reason='closed' WHERE session_id=$1`,
				sessionID, op.now); err != nil {
				return reply{}, err
			}
			// Calls this session accepted keep running until their result or deadline.
			if err := op.notifyProvider(providerID, WakePolicy); err != nil {
				return reply{}, err
			}
		}
		return respond(http.StatusNoContent, nil), nil
	})
}

// ---- SessionHandler --------------------------------------------------------

// providerSessions is the SessionHandler of inference provider sessions.
type providerSessions struct{ g *Gateway }

func (providerSessions) Kind() SessionKind { return SessionKindModelProvider }

func (h providerSessions) Authorize(r *http.Request) (SessionRef, error) {
	providerID, sessionID := r.PathValue("provider_id"), r.PathValue("session_id")
	if !validID(providerID) || !validID(sessionID) {
		return SessionRef{}, errNotFound
	}
	if _, err := authenticateProvider(r.Context(), h.g.db, r); err != nil {
		return SessionRef{}, err
	}
	s, err := scanProviderSession(h.g.db.QueryRowContext(r.Context(), `SELECT `+providerSessionFields+`
		FROM gateway_model_provider_sessions WHERE provider_id=$1 AND session_id=$2`, providerID, sessionID))
	if err != nil {
		return SessionRef{}, err
	}
	if fault := s.fault(h.g.leaseTTL, s.now); fault != nil {
		return SessionRef{}, fault
	}
	return SessionRef{Key: SessionKey{Kind: SessionKindModelProvider, ID: providerID}, SessionID: sessionID, Epoch: s.epoch}, nil
}

type providerHeartbeat struct {
	Type        string `json:"type"`
	Seq         *int64 `json:"seq"`
	WaitSeconds *int64 `json:"wait_seconds"`
	Revision    int64  `json:"revision"`
	MaxWorkers  int64  `json:"max_workers"`
	BusyWorkers *int64 `json:"busy_workers"`
	FreeSlots   *int64 `json:"free_slots"`
}

func parseProviderHeartbeat(body json.RawMessage) (providerHeartbeat, error) {
	var hb providerHeartbeat
	d := json.NewDecoder(strings.NewReader(string(body)))
	d.DisallowUnknownFields()
	if err := d.Decode(&hb); err != nil || hb.Revision <= 0 || hb.MaxWorkers <= 0 || hb.BusyWorkers == nil ||
		hb.FreeSlots == nil || *hb.BusyWorkers < 0 || *hb.BusyWorkers > hb.MaxWorkers ||
		*hb.FreeSlots < 0 || *hb.FreeSlots > hb.MaxWorkers {
		return hb, invalid("Invalid heartbeat")
	}
	return hb, nil
}

func (h providerSessions) Heartbeat(ctx context.Context, ref SessionRef, body json.RawMessage) (SessionOutcome, error) {
	hb, err := parseProviderHeartbeat(body)
	if err != nil {
		return SessionOutcome{}, err
	}
	transport := "long_poll"
	if hb.Seq != nil {
		transport = "websocket"
	}
	var out SessionOutcome
	var fault error
	err = h.g.providerTx(ctx, func(op *operation) error {
		s, err := op.providerSession(ref.Key.ID, ref.SessionID)
		if err != nil {
			return err
		}
		if f := s.fault(op.gateway.leaseTTL, op.now); f != nil {
			if s.closedAt == nil && f == errSessionExpired {
				if err := op.expireProviderSession(s); err != nil {
					return err
				}
			}
			fault = f
			return nil
		}
		if live, err := sessionCredentialLive(op.ctx, op.tx, s.credentialID); err != nil {
			return err
		} else if !live {
			if _, err := op.exec(`UPDATE gateway_model_provider_sessions SET closed_at=$2,close_reason='revoked' WHERE session_id=$1`,
				s.id, op.now); err != nil {
				return err
			}
			if err := op.sessionEnded(s.providerID, []string{s.id}, "session_revoked"); err != nil {
				return err
			}
			fault = errUnauthenticated
			return nil
		}
		if hb.Revision != s.revision {
			fault = errManagerRevision
			return nil
		}
		free := *hb.FreeSlots
		if _, err := op.exec(`UPDATE gateway_model_provider_sessions SET last_seen_at=$2,transport=$3,max_workers=$4,
			busy_workers=$5,free_slots=$6 WHERE session_id=$1`, s.id, op.now, transport, hb.MaxWorkers, *hb.BusyWorkers, free); err != nil {
			return err
		}
		if _, err := op.exec(`UPDATE gateway_workbench_providers SET last_seen_at=$2,session_transport=$3,available_until=$4,
			max_workers=$5,busy_workers=$6 WHERE id=$1`, s.providerID, op.now, transport, op.now.Add(providerAvailableFor),
			hb.MaxWorkers, *hb.BusyWorkers); err != nil {
			return err
		}
		if _, err := op.promoteProviderCalls(s.providerID); err != nil {
			return err
		}
		out, err = op.providerState(s.providerID, op.now)
		return err
	})
	if err != nil {
		return SessionOutcome{}, err
	}
	return out, fault
}

// expireProviderSession closes a session whose heartbeat stopped.
func (op *operation) expireProviderSession(s providerSession) error {
	if _, err := op.exec(`UPDATE gateway_model_provider_sessions SET closed_at=$2,close_reason='expired' WHERE session_id=$1 AND closed_at IS NULL`,
		s.id, op.now); err != nil {
		return err
	}
	return op.sessionEnded(s.providerID, []string{s.id}, "session_expired")
}

func (h providerSessions) State(ctx context.Context, ref SessionRef, _ WakeReason) (SessionOutcome, error) {
	s, err := scanProviderSession(h.g.db.QueryRowContext(ctx, `SELECT `+providerSessionFields+`
		FROM gateway_model_provider_sessions WHERE provider_id=$1 AND session_id=$2`, ref.Key.ID, ref.SessionID))
	if err != nil {
		return SessionOutcome{}, err
	}
	if fault := s.fault(h.g.leaseTTL, s.now); fault != nil {
		return SessionOutcome{}, fault
	}
	if live, err := sessionCredentialLive(ctx, h.g.db, s.credentialID); err != nil {
		return SessionOutcome{}, err
	} else if !live {
		return SessionOutcome{}, errUnauthenticated
	}
	rows, err := h.g.db.QueryContext(ctx, providerOffersQuery, ref.Key.ID)
	if err != nil {
		return SessionOutcome{}, err
	}
	return providerOutcome(rows, s.lastSeen)
}

// providerState reads the same state inside a transaction.
func (op *operation) providerState(providerID string, lastSeen time.Time) (SessionOutcome, error) {
	rows, err := op.rows(providerOffersQuery, providerID)
	if err != nil {
		return SessionOutcome{}, err
	}
	return providerOutcome(rows, lastSeen)
}

const providerOffersQuery = `SELECT call_id,deadline FROM gateway_model_provider_calls
	WHERE provider_id=$1 AND state='offered' ORDER BY created_at,call_id`

type providerOffer struct {
	CallID   string `json:"call_id"`
	Deadline string `json:"deadline"`
}

func providerOutcome(rows *sql.Rows, lastSeen time.Time) (SessionOutcome, error) {
	defer rows.Close()
	offers := []providerOffer{}
	for rows.Next() {
		var o providerOffer
		var deadline time.Time
		if err := rows.Scan(&o.CallID, &deadline); err != nil {
			return SessionOutcome{}, err
		}
		o.Deadline = deadline.UTC().Format(time.RFC3339)
		offers = append(offers, o)
	}
	if err := rows.Err(); err != nil {
		return SessionOutcome{}, err
	}
	out := SessionOutcome{Body: map[string]any{
		"available_until": lastSeen.Add(providerAvailableFor).UTC().Format(time.RFC3339),
		"offers":          offers,
	}}
	if len(offers) != 0 {
		out.Wake, out.Reason = true, WakeCall
	}
	return out, nil
}
