package gateway

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"log"
	"net/http"
	"strconv"
	"time"
)

const (
	eventDelivered = "delivered"
	eventPending   = "pending"
	eventDead      = "dead"
	eventRetry     = "retry"

	eventDeliveryTimeout = 10 * time.Second
	eventPollInterval    = time.Second
)

type eventDelivery struct {
	ID            string     `json:"id"`
	EventID       string     `json:"event_id"`
	Status        string     `json:"status"`
	Attempts      int        `json:"attempts"`
	LastStatus    *int       `json:"last_status"`
	NextAttemptAt *time.Time `json:"next_attempt_at"`
}

const eventDeliveryFields = `d.id, d.event_id, d.status, d.attempts, d.last_status, d.next_attempt_at`
const eventDeliveryScopePredicate = `(s.workspace_id IS NULL OR s.workspace_id=e.workspace_id)
	AND (s.project_id IS NULL OR s.project_id=e.project_id)`

func scanEventDelivery(row scanner) (eventDelivery, error) {
	var d eventDelivery
	err := row.Scan(&d.ID, &d.EventID, &d.Status, &d.Attempts, &d.LastStatus, &d.NextAttemptAt)
	asUTC(d.NextAttemptAt)
	return d, missing(err)
}

func listEventDeliveries(op *operation) (reply, error) {
	id := op.request.PathValue("id")
	scope, err := op.authorizedEventSubscription(id, false)
	if err != nil {
		return reply{}, err
	}
	rows, err := op.rows(`SELECT `+eventDeliveryFields+` FROM gateway_event_deliveries d
		JOIN gateway_event_outbox e ON e.id=d.event_id
		WHERE d.subscription_id=$1 AND ($2='' OR e.workspace_id=$2) AND ($3='' OR e.project_id=$3)
		ORDER BY d.queued_at DESC, d.id DESC`, id, scope.WorkspaceID, scope.ProjectID)
	if err != nil {
		return reply{}, err
	}
	defer rows.Close()
	deliveries := []eventDelivery{}
	for rows.Next() {
		delivery, err := scanEventDelivery(rows)
		if err != nil {
			return reply{}, err
		}
		deliveries = append(deliveries, delivery)
	}
	if err := rows.Err(); err != nil {
		return reply{}, err
	}
	return respond(http.StatusOK, struct {
		Deliveries []eventDelivery `json:"deliveries"`
	}{deliveries}), nil
}

func redeliverEvent(op *operation) (reply, error) {
	id := op.request.PathValue("id")
	if !validID(id) {
		return reply{}, errNotFound
	}
	var subscription, event Scope
	err := op.row(`SELECT COALESCE(s.workspace_id,''), COALESCE(s.project_id,''), e.workspace_id, e.project_id
		FROM gateway_event_deliveries d
		JOIN gateway_event_subscriptions s ON s.id=d.subscription_id
		JOIN gateway_event_outbox e ON e.id=d.event_id
		WHERE d.id=$1 AND `+eventDeliveryScopePredicate+` FOR SHARE OF s`, id).
		Scan(&subscription.WorkspaceID, &subscription.ProjectID, &event.WorkspaceID, &event.ProjectID)
	if err != nil {
		return reply{}, missing(err)
	}
	if err := op.authorizeWholeScope(workbenchEventSubscriptionWrite, subscription); err != nil {
		return reply{}, err
	}
	delivery, err := scanEventDelivery(op.row(`UPDATE gateway_event_deliveries d
		SET status='pending', first_attempt_at=NULL, retry_attempts=0, next_attempt_at=$2, queued_at=$2
		WHERE d.id=$1 RETURNING `+eventDeliveryFields, id, op.now))
	if err != nil {
		return reply{}, err
	}
	op.event.ResourceID = id
	op.event.WorkspaceID, op.event.ProjectID = event.WorkspaceID, event.ProjectID
	return respond(http.StatusAccepted, delivery), nil
}

type eventOutlet struct {
	gateway           *Gateway
	client            *http.Client
	allowLoopbackHTTP bool
}

func (g *Gateway) startEventOutlet(ctx, openCtx context.Context) {
	allowLoopbackHTTP := openCtx.Value(eventLoopbackHTTPKey{}) == true
	g.eventRoutes(allowLoopbackHTTP)
	outlet := eventOutlet{g, newEventHTTPClient(), allowLoopbackHTTP}
	g.background.Add(1)
	go outlet.run(ctx)
}

func newEventHTTPClient() *http.Client {
	return &http.Client{
		Timeout:       eventDeliveryTimeout,
		Transport:     &http.Transport{IdleConnTimeout: 30 * time.Second, ForceAttemptHTTP2: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func (o eventOutlet) run(ctx context.Context) {
	defer o.gateway.background.Done()
	defer o.client.CloseIdleConnections()
	ticker := time.NewTicker(eventPollInterval)
	defer ticker.Stop()
	for ctx.Err() == nil {
		processed, err := o.deliverNext(ctx)
		if err != nil && ctx.Err() == nil {
			log.Print("gateway: event delivery could not commit")
		}
		if processed {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

type claimedEventDelivery struct {
	id, eventID, subscriptionID, url string
	retryAttempts                    int
	firstAttemptAt                   *time.Time
	body                             []byte
}

func (o eventOutlet) deliverNext(ctx context.Context) (bool, error) {
	// Hold the delivery lock through the bounded HTTP attempt. Other instances
	// skip this record. A crash after a remote 2xx can still cause a retry.
	tx, now, err := o.gateway.beginTransaction(ctx, false)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var d claimedEventDelivery
	err = tx.QueryRowContext(ctx, `SELECT d.id, d.event_id, d.subscription_id, s.url,
		d.retry_attempts, d.first_attempt_at, e.body
		FROM gateway_event_deliveries d
		JOIN gateway_event_outbox e ON e.id=d.event_id
		JOIN gateway_event_subscriptions s ON s.id=d.subscription_id
		WHERE d.status='pending' AND d.next_attempt_at <= $1
		AND (d.first_attempt_at <= $2 OR (s.enabled AND `+eventDeliveryScopePredicate+`))
		ORDER BY d.next_attempt_at, d.id LIMIT 1
		FOR UPDATE OF d SKIP LOCKED FOR SHARE OF s SKIP LOCKED`, now, now.Add(-eventRetryWindow)).
		Scan(&d.id, &d.eventID, &d.subscriptionID, &d.url, &d.retryAttempts, &d.firstAttemptAt, &d.body)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	result, err := o.attempt(ctx, tx, now, d)
	if err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	if o.gateway.metrics != nil {
		o.gateway.metrics.observeEventDelivery(result)
	}
	return true, nil
}

func (o eventOutlet) attempt(ctx context.Context, tx *sql.Tx, sentAt time.Time, d claimedEventDelivery) (string, error) {
	first := sentAt
	if d.firstAttemptAt != nil {
		first = *d.firstAttemptAt
	}
	deadline := first.Add(eventRetryWindow)
	if !sentAt.Before(deadline) {
		_, err := tx.ExecContext(ctx, `UPDATE gateway_event_deliveries SET status='dead', next_attempt_at=NULL WHERE id=$1`, d.id)
		return eventDead, err
	}
	signatures, err := o.signatures(ctx, tx, d, sentAt)
	if err != nil {
		return "", err
	}
	lastStatus := o.send(ctx, d, sentAt, signatures)
	finishedAt := sentAt
	if o.gateway.clock != nil {
		finishedAt = o.gateway.clock().UTC()
	} else if err := tx.QueryRowContext(ctx, `SELECT clock_timestamp()`).Scan(&finishedAt); err != nil {
		return "", err
	}
	status, result := eventPending, eventRetry
	var next *time.Time
	switch {
	case lastStatus != nil && *lastStatus >= 200 && *lastStatus < 300:
		status, result = eventDelivered, eventDelivered
	case !finishedAt.Before(deadline):
		status, result = eventDead, eventDead
	default:
		retryAt := finishedAt.Add(eventRetryDelay(d.retryAttempts))
		if deadline.Before(retryAt) {
			retryAt = deadline
		}
		next = &retryAt
	}
	_, err = tx.ExecContext(ctx, `UPDATE gateway_event_deliveries SET
		status=$2, attempts=attempts+1, retry_attempts=retry_attempts+1, first_attempt_at=$3,
		last_status=COALESCE($4, last_status), next_attempt_at=$5 WHERE id=$1`,
		d.id, status, first, lastStatus, next)
	return result, err
}

func eventRetryDelay(retries int) time.Duration {
	return min(30*time.Second<<min(retries, 7), time.Hour)
}

func (o eventOutlet) signatures(ctx context.Context, tx *sql.Tx, d claimedEventDelivery, sentAt time.Time) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT sealed_secret FROM gateway_event_subscription_secrets
		WHERE subscription_id=$1 AND (expires_at IS NULL OR expires_at > $2)
		ORDER BY expires_at DESC NULLS FIRST`, d.subscriptionID, sentAt)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var signatures []string
	for rows.Next() {
		var sealed []byte
		if err := rows.Scan(&sealed); err != nil {
			return nil, err
		}
		secret, err := o.gateway.openCredential(eventSecretScope, d.subscriptionID, sealed)
		if err != nil {
			continue
		}
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte(strconv.FormatInt(sentAt.Unix(), 10) + "."))
		mac.Write(d.body)
		signatures = append(signatures, "v1="+hex.EncodeToString(mac.Sum(nil)))
	}
	return signatures, rows.Err()
}

func (o eventOutlet) send(ctx context.Context, d claimedEventDelivery, sentAt time.Time, signatures []string) *int {
	if len(signatures) == 0 || !validEventURL(d.url, o.allowLoopbackHTTP) {
		return nil
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, d.url, bytes.NewReader(d.body))
	if err != nil {
		return nil
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Gateway-Event-ID", d.eventID)
	request.Header.Set("X-Gateway-Event-Timestamp", strconv.FormatInt(sentAt.Unix(), 10))
	for _, signature := range signatures {
		request.Header.Add("X-Gateway-Signature", signature)
	}
	response, err := o.client.Do(request)
	if err != nil {
		return nil
	}
	response.Body.Close()
	if response.StatusCode < 100 || response.StatusCode > 599 {
		return nil
	}
	return &response.StatusCode
}
