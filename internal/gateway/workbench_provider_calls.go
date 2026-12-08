package gateway

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"time"

	"github.com/lib/pq"
)

// The outbound call machine (node-sessions v1, "呼叫狀態"):
//
//	queued ─offer→ offered ─accept→ accepted ─result→ succeeded | failed | unknown | not_sent
//	  │              └ 5 s unaccepted → queued          └ deadline, session superseded or expired → unknown
//	  └ no slot for 2 s, or deadline → not_sent
//
// Every transition runs in a Gateway transaction, which already serializes on
// the global advisory lock, so each UPDATE below can rely on the state it names.

const (
	callQueued   = "queued"
	callOffered  = "offered"
	callAccepted = "accepted"

	providerOfferWindow = 5 * time.Second // offered → queued when not accepted
	providerSlotWait    = 2 * time.Second // queued → not_sent when no slot opens
	// A result body that nobody collected (the dispatching instance died) is
	// dropped after this long; the attempt's own reclaim marks the receipt.
	providerResultGrace = time.Minute
	providerCallKeep    = 7 * 24 * time.Hour // metadata retention (D8)
	providerCallMethod  = "corgi/models/chat"
)

// providerCallTick is how often the sweeper applies the time-based rules.
var providerCallTick = time.Second

func callKey(callID string) SessionKey {
	// A "/" never appears in a Provider or node ID, so this cannot collide.
	return SessionKey{Kind: SessionKindModelProvider, ID: "call/" + callID}
}

func modelKey(attemptID, requestID string) SessionKey {
	return SessionKey{Kind: SessionKindNode, ID: "model/" + attemptID + "/" + requestID}
}

func (op *operation) notifyCall(callID string) error {
	return op.gateway.sessions.Notifier().Notify(op.ctx, op.tx, Notification{Key: callKey(callID), Reason: WakeCall})
}

// ---- sealed bodies ---------------------------------------------------------

func (g *Gateway) sealCallBody(providerID, callID, label string, plain []byte) ([]byte, error) {
	nonce := make([]byte, g.cipher.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return g.cipher.Seal(nonce, nonce, plain, []byte(providerID+"\x00"+callID+"\x00"+label)), nil
}

func (g *Gateway) openCallBody(providerID, callID, label string, sealed []byte) ([]byte, error) {
	size := g.cipher.NonceSize()
	if len(sealed) < size {
		return nil, errors.New("stored call body is invalid")
	}
	return g.cipher.Open(nil, sealed[:size], sealed[size:], []byte(providerID+"\x00"+callID+"\x00"+label))
}

// ---- reading calls ---------------------------------------------------------

type providerCall struct {
	id, providerID, attemptID, requestID string
	state, reason, errorCode             string
	sessionID                            string
	epoch                                int64
	request, result, resultHash          []byte
	deadline, createdAt                  time.Time
	offeredAt                            *time.Time
}

func (c providerCall) terminal() bool {
	return c.state != callQueued && c.state != callOffered && c.state != callAccepted
}

const providerCallFields = `call_id,provider_id,attempt_id,request_id,state,reason,error_code,COALESCE(session_id,''),
	COALESCE(epoch,0),request_ciphertext,result_ciphertext,result_hash,deadline,created_at,offered_at`

func scanProviderCall(row scanner) (providerCall, error) {
	var c providerCall
	err := row.Scan(&c.id, &c.providerID, &c.attemptID, &c.requestID, &c.state, &c.reason, &c.errorCode, &c.sessionID,
		&c.epoch, &c.request, &c.result, &c.resultHash, &c.deadline, &c.createdAt, &c.offeredAt)
	return c, missing(err)
}

func (op *operation) providerCall(providerID, callID string) (providerCall, error) {
	if !validID(callID) {
		return providerCall{}, errNotFound
	}
	return scanProviderCall(op.row(`SELECT `+providerCallFields+` FROM gateway_model_provider_calls
		WHERE provider_id=$1 AND call_id=$2`, providerID, callID))
}

// ---- transitions -----------------------------------------------------------

// nullableBytes sends an absent value as SQL NULL; lib/pq would send a nil
// slice as an empty bytea.
func nullableBytes(b []byte) any {
	if b == nil {
		return nil
	}
	return b
}

// finishCall ends one open call. It reports false when the call was already
// terminal, in which case nothing changes.
func (op *operation) finishCall(callID, state, reason, errorCode string, result, resultHash []byte) (bool, error) {
	res, err := op.exec(`UPDATE gateway_model_provider_calls SET state=$2,reason=$3,error_code=$4,request_ciphertext=NULL,
		result_ciphertext=$5,result_hash=COALESCE($6,result_hash),finished_at=$7
		WHERE call_id=$1 AND state IN ('queued','offered','accepted')`, callID, state, reason, errorCode,
		nullableBytes(result), nullableBytes(resultHash), op.now)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil || n == 0 {
		return false, err
	}
	return true, op.notifyCall(callID)
}

// finishCallsOfSessions makes the calls those sessions accepted unknown: the
// provider may or may not have reached the upstream.
func (op *operation) finishCallsOfSessions(providerID string, sessions []string, reason string) error {
	if len(sessions) == 0 {
		return nil
	}
	rows, err := op.rows(`UPDATE gateway_model_provider_calls SET state='unknown',reason=$3,request_ciphertext=NULL,finished_at=$4
		WHERE provider_id=$1 AND state='accepted' AND session_id=ANY($2) RETURNING call_id`,
		providerID, pq.Array(sessions), reason, op.now)
	if err != nil {
		return err
	}
	ids, err := collect(rows, func(row scanner) (string, error) {
		var id string
		err := row.Scan(&id)
		return id, err
	})
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := op.notifyCall(id); err != nil {
			return err
		}
	}
	return nil
}

// promoteProviderCalls offers queued calls while the provider has room: at most
// min(free_slots, max_workers − accepted) calls are outstanding as offers (D3).
func (op *operation) promoteProviderCalls(providerID string) (int, error) {
	var maxWorkers, free, accepted, offered int64
	err := op.row(`SELECT s.max_workers,s.free_slots,
		(SELECT count(*) FROM gateway_model_provider_calls c WHERE c.provider_id=s.provider_id AND c.state='accepted'),
		(SELECT count(*) FROM gateway_model_provider_calls c WHERE c.provider_id=s.provider_id AND c.state='offered')
		FROM gateway_model_provider_sessions s JOIN gateway_workbench_providers p ON p.id=s.provider_id
		WHERE s.provider_id=$1 AND s.closed_at IS NULL AND p.enabled AND p.available_until>$2`, providerID, op.now).
		Scan(&maxWorkers, &free, &accepted, &offered)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	room := min(free, maxWorkers-accepted) - offered
	if room <= 0 {
		return 0, nil
	}
	res, err := op.exec(`UPDATE gateway_model_provider_calls SET state='offered',offered_at=$2,offer_count=offer_count+1
		WHERE call_id IN (SELECT call_id FROM gateway_model_provider_calls WHERE provider_id=$1 AND state='queued' AND deadline>$2
			ORDER BY created_at,call_id LIMIT $3)`, providerID, op.now, room)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil || n == 0 {
		return 0, err
	}
	return int(n), op.notifyProvider(providerID, WakeCall)
}

// ---- accept and result -----------------------------------------------------

func replyFault(fault *apiError) reply {
	return respond(fault.status, map[string]*apiError{"error": fault})
}

func (g *Gateway) acceptProviderCall(r *http.Request) (reply, error) {
	providerID, callID := r.PathValue("provider_id"), r.PathValue("call_id")
	return g.providerRequestTx(r, func(op *operation) (reply, error) {
		if _, err := authenticateProvider(op.ctx, op.tx, r); err != nil {
			return reply{}, err
		}
		var body struct {
			SessionID string `json:"session_id"`
		}
		if err := decode(r, &body, false); err != nil {
			return reply{}, err
		}
		if !validID(body.SessionID) {
			return reply{}, invalid("session_id is required")
		}
		call, err := op.providerCall(providerID, callID)
		if err != nil {
			return reply{}, err
		}
		session, err := op.providerSession(providerID, body.SessionID)
		if err != nil {
			return reply{}, err
		}
		if fault := session.fault(op.gateway.leaseTTL, op.now); fault != nil {
			return reply{}, fault
		}
		switch call.state {
		case callAccepted:
			if call.sessionID != session.id {
				return reply{}, errState
			}
		case callOffered:
			// Past the window or the deadline the offer is already void: put it
			// back (or end it) and keep that change while refusing this accept.
			if call.offeredAt == nil || !op.now.Before(call.offeredAt.Add(providerOfferWindow)) || !op.now.Before(call.deadline) {
				if err := op.voidOffer(call); err != nil {
					return reply{}, err
				}
				return replyFault(errState), nil
			}
			if _, err := op.exec(`UPDATE gateway_model_provider_calls SET state='accepted',session_id=$2,epoch=$3,accepted_at=$4
				WHERE call_id=$1`, call.id, session.id, session.epoch, op.now); err != nil {
				return reply{}, err
			}
			if err := op.notifyCall(call.id); err != nil {
				return reply{}, err
			}
		default:
			return reply{}, errState
		}
		params, err := op.gateway.openCallBody(providerID, call.id, "request", call.request)
		if err != nil {
			return reply{}, err
		}
		return respond(http.StatusOK, map[string]any{
			"call_id": call.id, "method": providerCallMethod, "params": json.RawMessage(params),
			"deadline": call.deadline.UTC().Format(time.RFC3339),
		}), nil
	})
}

// voidOffer applies the 5 second and deadline rules to one offered call.
func (op *operation) voidOffer(call providerCall) error {
	if !op.now.Before(call.deadline) {
		_, err := op.finishCall(call.id, modelNotSent, "deadline", "", nil, nil)
		return err
	}
	if _, err := op.exec(`UPDATE gateway_model_provider_calls SET state='queued',queued_at=$2,offered_at=NULL
		WHERE call_id=$1 AND state='offered'`, call.id, op.now); err != nil {
		return err
	}
	_, err := op.promoteProviderCalls(call.providerID)
	return err
}

var providerResultStates = map[string]string{"not_sent": modelNotSent, "upstream_failed": modelFailed, "unknown": modelUnknown}

type providerChatResult struct {
	ManagerID string          `json:"manager_id"`
	Revision  int64           `json:"revision"`
	Response  json.RawMessage `json:"response"`
}

func (g *Gateway) resultProviderCall(r *http.Request) (reply, error) {
	providerID, callID := r.PathValue("provider_id"), r.PathValue("call_id")
	return g.providerRequestTx(r, func(op *operation) (reply, error) {
		if _, err := authenticateProvider(op.ctx, op.tx, r); err != nil {
			return reply{}, err
		}
		var body struct {
			SessionID string          `json:"session_id"`
			Result    json.RawMessage `json:"result"`
			Error     *struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if err := decode(r, &body, false); err != nil {
			return reply{}, err
		}
		if !validID(body.SessionID) || (body.Result != nil) == (body.Error != nil) {
			return reply{}, invalid("Send session_id with exactly one of result or error")
		}
		var state, code string
		var hash []byte
		var result providerChatResult
		if body.Error != nil {
			var ok bool
			if state, ok = providerResultStates[body.Error.Code]; !ok {
				return reply{}, invalid("error.code must be not_sent, upstream_failed or unknown")
			}
			code = body.Error.Code
			hash = tokenHash("error\x00" + code)
		} else {
			canonical, err := canonicalJSON(body.Result)
			if err != nil || len(canonical) == 0 || canonical[0] != '{' || json.Unmarshal(body.Result, &result) != nil {
				return reply{}, invalid("result must be an object with manager_id, revision and response")
			}
			hash, state = tokenHash("result\x00"+string(canonical)), modelSucceeded
		}
		call, err := op.providerCall(providerID, callID)
		if err != nil {
			return reply{}, err
		}
		if call.sessionID == "" || call.sessionID != body.SessionID {
			return reply{}, errState
		}
		if call.terminal() {
			if bytes.Equal(call.resultHash, hash) {
				return respond(http.StatusOK, map[string]string{"call_id": call.id, "status": call.state}), nil
			}
			return reply{}, errConflict
		}
		if call.state != callAccepted {
			return reply{}, errState
		}
		if !op.now.Before(call.deadline) {
			if _, err := op.finishCall(call.id, modelUnknown, "deadline", "", nil, nil); err != nil {
				return reply{}, err
			}
			return replyFault(errConflict), nil
		}
		var sealed []byte
		var reason string
		if body.Error == nil {
			params, err := op.gateway.openCallBody(providerID, call.id, "request", call.request)
			if err != nil {
				return reply{}, err
			}
			var sent struct {
				Revision int64 `json:"revision"`
			}
			if err := json.Unmarshal(params, &sent); err != nil {
				return reply{}, err
			}
			// Like the inbound path: a reply that names another Manager or
			// revision, or has no response object, cannot be verified.
			if result.ManagerID != providerID || result.Revision != sent.Revision ||
				len(result.Response) == 0 || result.Response[0] != '{' {
				state, reason = modelUnknown, "result_invalid"
			} else if sealed, err = op.gateway.sealCallBody(providerID, call.id, "result", result.Response); err != nil {
				return reply{}, err
			}
		}
		if _, err := op.finishCall(call.id, state, reason, code, sealed, hash); err != nil {
			return reply{}, err
		}
		if _, err := op.promoteProviderCalls(providerID); err != nil {
			return reply{}, err
		}
		return respond(http.StatusOK, map[string]string{"call_id": call.id, "status": state}), nil
	})
}

// ---- the dispatching side --------------------------------------------------

// providerCallOutcome is what the dispatcher takes from a finished call.
type providerCallOutcome struct {
	state    string
	response []byte
}

// invokeOutboundModel sends one inference through an outbound provider's
// session and waits for its end. The upstream is contacted at most once: only
// the provider service can do that, after it accepted the call.
func (g *Gateway) invokeOutboundModel(ctx context.Context, d *modelDispatch) (json.RawMessage, modelObservation) {
	callID, err := g.startProviderCall(ctx, d)
	if err != nil {
		log.Printf("gateway: outbound model call could not start (%T)", err)
		return nil, modelObservation{Status: modelNotSent}
	}
	outcome := g.waitProviderCall(ctx, callID)
	switch outcome.state {
	case modelSucceeded:
		return observeModelResponse(outcome.response, "", http.StatusOK)
	case modelFailed:
		return nil, modelObservation{Status: modelFailed}
	case modelUnknown:
		return nil, modelObservation{Status: modelUnknown}
	}
	return nil, modelObservation{Status: modelNotSent}
}

// startProviderCall records the call and offers it. An unavailable provider
// yields an immediately terminal not_sent call, kept as metadata.
func (g *Gateway) startProviderCall(ctx context.Context, d *modelDispatch) (string, error) {
	id, err := shortID("call-")
	if err != nil {
		return "", err
	}
	params, err := json.Marshal(map[string]any{
		"manager_id": d.providerID, "revision": d.managerRevision, "request": json.RawMessage(d.body)})
	if err != nil {
		return "", err
	}
	sealed, err := g.sealCallBody(d.providerID, id, "request", params)
	if err != nil {
		return "", err
	}
	err = g.providerTx(ctx, func(op *operation) error {
		var available bool
		if err := op.row(`SELECT EXISTS (SELECT 1 FROM gateway_model_provider_sessions s
			JOIN gateway_workbench_providers p ON p.id=s.provider_id
			WHERE s.provider_id=$1 AND s.closed_at IS NULL AND p.enabled AND p.connection_mode='outbound'
			AND p.catalog_verified AND p.available_until>$2 AND s.revision=$3)`, d.providerID, op.now, d.managerRevision).Scan(&available); err != nil {
			return err
		}
		deadline := op.now.Add(op.gateway.callTimeout())
		if callerDeadline, ok := ctx.Deadline(); ok && callerDeadline.Before(deadline) {
			deadline = callerDeadline
		}
		state, finished, request := callQueued, any(nil), any(sealed)
		reason := ""
		if !available {
			state, finished, request, reason = modelNotSent, op.now, nil, "unavailable"
		}
		var existing string
		err := op.row(`INSERT INTO gateway_model_provider_calls (call_id,provider_id,attempt_id,request_id,state,reason,
			request_ciphertext,deadline,created_at,queued_at,finished_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$9,$10)
			ON CONFLICT (attempt_id,request_id) DO NOTHING RETURNING call_id`,
			id, d.providerID, d.attemptID, d.key.RequestID, state, reason, request, deadline, op.now, finished).Scan(&existing)
		if errors.Is(err, sql.ErrNoRows) {
			// The ledger allows one dispatch per request, so this is a replay.
			return op.row(`SELECT call_id FROM gateway_model_provider_calls WHERE attempt_id=$1 AND request_id=$2`,
				d.attemptID, d.key.RequestID).Scan(&id)
		}
		if err != nil || !available {
			return err
		}
		_, err = op.promoteProviderCalls(d.providerID)
		return err
	})
	return id, err
}

// waitProviderCall returns when the call is terminal. A canceled or expired
// context ends the call itself: not_sent before the provider accepted it,
// unknown after.
func (g *Gateway) waitProviderCall(ctx context.Context, callID string) providerCallOutcome {
	sub := g.sessions.Notifier().Subscribe(callKey(callID), "")
	defer sub.Close()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		call, err := g.readCall(ctx, callID)
		if err == nil && call.terminal() {
			return g.collectCall(call)
		}
		select {
		case <-sub.Ready():
			sub.Take()
		case <-tick.C:
		case <-ctx.Done():
			return g.abandonCall(ctx, callID)
		}
	}
}

func (g *Gateway) readCall(ctx context.Context, callID string) (providerCall, error) {
	return scanProviderCall(g.db.QueryRowContext(ctx, `SELECT `+providerCallFields+` FROM gateway_model_provider_calls WHERE call_id=$1`, callID))
}

func (g *Gateway) abandonCall(ctx context.Context, callID string) providerCallOutcome {
	reason := "canceled"
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		reason = "deadline"
	}
	settle, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = g.providerTx(settle, func(op *operation) error {
		var state string
		err := op.row(`SELECT state FROM gateway_model_provider_calls WHERE call_id=$1`, callID).Scan(&state)
		if err != nil {
			return err
		}
		end := modelNotSent
		if state == callAccepted {
			end = modelUnknown
		}
		_, err = op.finishCall(callID, end, reason, "", nil, nil)
		return err
	})
	call, err := g.readCall(settle, callID)
	if err != nil || !call.terminal() {
		return providerCallOutcome{state: modelUnknown}
	}
	return g.collectCall(call)
}

// collectCall decrypts a finished call's result once and clears it, so the
// sealed body does not outlive the dispatch that needed it.
func (g *Gateway) collectCall(call providerCall) providerCallOutcome {
	out := providerCallOutcome{state: call.state}
	if call.state != modelSucceeded {
		return out
	}
	if len(call.result) == 0 {
		return providerCallOutcome{state: modelUnknown}
	}
	plain, err := g.openCallBody(call.providerID, call.id, "result", call.result)
	if err != nil {
		return providerCallOutcome{state: modelUnknown}
	}
	out.response = plain
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := g.db.ExecContext(ctx, `UPDATE gateway_model_provider_calls SET result_ciphertext=NULL WHERE call_id=$1`, call.id); err != nil {
		log.Print("gateway: could not clear a collected model result")
	}
	return out
}

// ---- sweeper ---------------------------------------------------------------

// sweepProviderCalls applies the time-based rules to outbound sessions and
// calls, and the retention rules to their records.
func (g *Gateway) sweepProviderCalls(ctx context.Context) {
	defer g.background.Done()
	ticker := time.NewTicker(providerCallTick)
	defer ticker.Stop()
	var rounds int
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			rounds++
			if err := g.providerTx(ctx, func(op *operation) error { return op.sweepProviderCalls(rounds%60 == 0) }); err != nil && ctx.Err() == nil {
				log.Print("gateway: outbound provider sweep could not commit")
			}
		}
	}
}

func (op *operation) sweepProviderCalls(retention bool) error {
	// Sessions whose heartbeat stopped.
	rows, err := op.rows(`UPDATE gateway_model_provider_sessions SET closed_at=$1,close_reason='expired'
		WHERE closed_at IS NULL AND last_seen_at<$2 RETURNING session_id,provider_id`, op.now, op.now.Add(-op.gateway.leaseTTL))
	if err != nil {
		return err
	}
	expired := make(map[string][]string)
	for rows.Next() {
		var session, provider string
		if err := rows.Scan(&session, &provider); err != nil {
			rows.Close()
			return err
		}
		expired[provider] = append(expired[provider], session)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for provider, sessions := range expired {
		if err := op.sessionEnded(provider, sessions, "session_expired"); err != nil {
			return err
		}
	}
	// Deadlines, the slot wait, and offers nobody accepted.
	for _, rule := range []struct {
		query string
		args  []any
	}{
		{`UPDATE gateway_model_provider_calls SET state='unknown',reason='deadline',request_ciphertext=NULL,finished_at=$1
			WHERE state='accepted' AND deadline<=$1 RETURNING call_id`, nil},
		{`UPDATE gateway_model_provider_calls SET state='not_sent',reason='deadline',request_ciphertext=NULL,finished_at=$1
			WHERE state IN ('queued','offered') AND deadline<=$1 RETURNING call_id`, nil},
		{`UPDATE gateway_model_provider_calls SET state='not_sent',reason='no_free_slot',request_ciphertext=NULL,finished_at=$1
			WHERE state='queued' AND queued_at<=$2 RETURNING call_id`, []any{op.now.Add(-providerSlotWait)}},
	} {
		if err := op.notifyReturned(rule.query, append([]any{op.now}, rule.args...)...); err != nil {
			return err
		}
	}
	rows, err = op.rows(`UPDATE gateway_model_provider_calls SET state='queued',queued_at=$1,offered_at=NULL
		WHERE state='offered' AND offered_at<=$2 RETURNING provider_id`, op.now, op.now.Add(-providerOfferWindow))
	if err != nil {
		return err
	}
	providers := make(map[string]bool)
	for rows.Next() {
		var provider string
		if err := rows.Scan(&provider); err != nil {
			rows.Close()
			return err
		}
		providers[provider] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	// Providers whose slots just opened, or that have waiting calls.
	rows, err = op.rows(`SELECT DISTINCT provider_id FROM gateway_model_provider_calls WHERE state='queued'`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var provider string
		if err := rows.Scan(&provider); err != nil {
			rows.Close()
			return err
		}
		providers[provider] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for provider := range providers {
		if _, err := op.promoteProviderCalls(provider); err != nil {
			return err
		}
	}
	if _, err := op.exec(`UPDATE gateway_model_provider_calls SET result_ciphertext=NULL
		WHERE state='succeeded' AND result_ciphertext IS NOT NULL AND finished_at<=$1`, op.now.Add(-providerResultGrace)); err != nil {
		return err
	}
	if retention {
		if _, err := op.exec(`DELETE FROM gateway_model_provider_calls WHERE finished_at<=$1`, op.now.Add(-providerCallKeep)); err != nil {
			return err
		}
		if _, err := op.exec(`DELETE FROM gateway_model_provider_sessions WHERE closed_at<=$1`, op.now.Add(-providerSessionRetention)); err != nil {
			return err
		}
	}
	return nil
}

// notifyReturned runs an UPDATE ... RETURNING call_id and wakes each call's waiter.
func (op *operation) notifyReturned(query string, args ...any) error {
	rows, err := op.rows(query, args...)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		if err := op.notifyCall(id); err != nil {
			return err
		}
	}
	return nil
}
