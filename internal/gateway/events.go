package gateway

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/lib/pq"
)

const eventRetryWindow = 24 * time.Hour
const eventSecretOverlap = 24 * time.Hour

var consumerEventTypes = [...]string{
	"budget.warning", "budget.exhausted", "key.cost_warning", "key.expiring", "key.idle",
	"key.suspended", "key.resumed", "key.revoked", "key.rotation_completed", "key.leaked",
	"key.pending_approval", "key.request_decided", "key.handover_pending", "review.due",
	"review.overdue", "project.status_changed",
}

type eventSubject struct {
	Kind      string `json:"kind"`
	ID        string `json:"id"`
	LineageID string `json:"lineage_id,omitempty"`
}

type governanceEvent struct {
	Type         string       `json:"type"`
	ProjectID    string       `json:"project_id"`
	WorkspaceIDs []string     `json:"workspace_ids"`
	Subject      eventSubject `json:"subject"`
	Data         any          `json:"data"`
}

// emit records a v1 envelope and its matching deliveries in the caller's transaction.
// Data must contain only the governance metadata defined for the event type.
func (op *operation) emit(event governanceEvent) error {
	if !slices.Contains(consumerEventTypes[:], event.Type) || !validID(event.ProjectID) ||
		!validID(event.Subject.Kind) || !validID(event.Subject.ID) {
		return errors.New("invalid consumer event")
	}
	id, err := randomID("evt-")
	if err != nil {
		return err
	}
	if event.WorkspaceIDs == nil {
		event.WorkspaceIDs = []string{}
	}
	body, err := json.Marshal(struct {
		ID         string    `json:"id"`
		Version    int       `json:"version"`
		OccurredAt time.Time `json:"occurred_at"`
		governanceEvent
	}{id, 1, op.now.UTC(), event})
	if err != nil {
		return err
	}
	if _, err := op.exec(`INSERT INTO gateway_event_outbox (id, event_type, project_id, body)
		VALUES ($1, $2, $3, $4)`, id, event.Type, event.ProjectID, body); err != nil {
		return err
	}
	_, err = op.exec(`INSERT INTO gateway_event_deliveries (subscription_id, event_id, next_attempt_at, queued_at)
		SELECT id, $1, $4, $4 FROM gateway_event_subscriptions
		WHERE enabled AND $2 = ANY(event_types) AND (project_id IS NULL OR project_id = $3)`,
		id, event.Type, event.ProjectID, op.now)
	return err
}

type eventLoopbackHTTPKey struct{}

// WithEventLoopbackHTTP allows literal HTTP loopback endpoints when opening a
// Gateway for an isolated test. The default requires HTTPS.
func WithEventLoopbackHTTP(ctx context.Context) context.Context {
	return context.WithValue(ctx, eventLoopbackHTTPKey{}, true)
}

func (g *Gateway) eventRoutes(allowLoopbackHTTP bool) {
	g.route("PUT /v1/admin/event-subscriptions/{id}", workbenchEventSubscriptionWrite, "event.subscription.write", func(op *operation) (reply, error) {
		return putEventSubscription(op, allowLoopbackHTTP)
	})
	g.route("POST /v1/admin/event-subscriptions/{id}/rotate-secret", workbenchEventSubscriptionWrite, "event.subscription.rotate_secret", rotateEventSecret)
	g.route("GET /v1/admin/event-subscriptions/{id}/deliveries", workbenchEventSubscriptionWrite, "", listEventDeliveries)
	g.route("POST /v1/admin/event-deliveries/{id}/redeliver", workbenchEventSubscriptionWrite, "event.delivery.redeliver", redeliverEvent)
}

func (op *operation) eventSubscriptionScopes() ([]Scope, error) {
	if slices.ContainsFunc(op.actor.Assignments, func(assignment RoleAssignment) bool {
		return assignment.Role == workbenchSuperadmin && assignment.Scope == (Scope{})
	}) {
		return []Scope{{}}, nil
	}
	var scopes []Scope
	for _, grant := range op.actor.Assignments {
		if grant.Role == workbenchSuperadmin {
			scopes = append(scopes, grant.Scope)
		}
	}
	if len(scopes) == 0 {
		return nil, errForbidden
	}
	return scopes, nil
}

func authorizeEventProject(scopes []Scope, projectID *string) error {
	var target Scope
	if projectID != nil {
		target.ProjectID = *projectID
	}
	if !slices.ContainsFunc(scopes, func(scope Scope) bool { return scope.covers(target) }) {
		return errNotFound
	}
	return nil
}

type eventSubscription struct {
	ID         string   `json:"id"`
	URL        string   `json:"url"`
	EventTypes []string `json:"event_types"`
	ProjectID  *string  `json:"project_id"`
	Enabled    bool     `json:"enabled"`
	Secret     string   `json:"secret,omitempty"`
}

func validEventURL(raw string, allowLoopbackHTTP bool) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.Opaque != "" {
		return false
	}
	return u.Scheme == "https" ||
		allowLoopbackHTTP && u.Scheme == "http" && net.ParseIP(u.Hostname()).IsLoopback()
}

func putEventSubscription(op *operation, allowLoopbackHTTP bool) (reply, error) {
	scopes, err := op.eventSubscriptionScopes()
	if err != nil {
		return reply{}, err
	}
	id := op.request.PathValue("id")
	var body struct {
		URL        string   `json:"url"`
		EventTypes []string `json:"event_types"`
		ProjectID  *string  `json:"project_id"`
		Enabled    *bool    `json:"enabled"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if !validID(id) || !validEventURL(body.URL, allowLoopbackHTTP) || body.EventTypes == nil || body.Enabled == nil ||
		(body.ProjectID != nil && !validID(*body.ProjectID)) {
		return reply{}, invalid("Provide a valid subscription ID, HTTPS URL, event_types and enabled")
	}
	seen := make(map[string]bool, len(consumerEventTypes))
	for _, eventType := range body.EventTypes {
		if !slices.Contains(consumerEventTypes[:], eventType) || seen[eventType] {
			return reply{}, invalid("Event types must be distinct v1 event types")
		}
		seen[eventType] = true
	}
	if err := authorizeEventProject(scopes, body.ProjectID); err != nil {
		return reply{}, err
	}
	if body.ProjectID != nil {
		if err := op.requireExistingScope(Scope{ProjectID: *body.ProjectID}); err != nil {
			return reply{}, err
		}
	}
	var existingProject *string
	err = op.row(`SELECT project_id FROM gateway_event_subscriptions WHERE id=$1 FOR NO KEY UPDATE`, id).Scan(&existingProject)
	creating := errors.Is(err, sql.ErrNoRows)
	if !creating {
		if err != nil {
			return reply{}, err
		}
		if err := authorizeEventProject(scopes, existingProject); err != nil {
			return reply{}, err
		}
	}
	if _, err := op.exec(`INSERT INTO gateway_event_subscriptions (id, url, event_types, project_id, enabled)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (id) DO UPDATE SET url=$2, event_types=$3, project_id=$4, enabled=$5`,
		id, body.URL, pq.Array(body.EventTypes), body.ProjectID, *body.Enabled); err != nil {
		return reply{}, err
	}
	subscription := eventSubscription{ID: id, URL: body.URL, EventTypes: body.EventTypes, ProjectID: body.ProjectID, Enabled: *body.Enabled}
	if creating {
		subscription.Secret, err = op.createEventSecret(id)
		if err != nil {
			return reply{}, err
		}
	}
	op.event.ResourceID = id
	if body.ProjectID != nil {
		op.event.ProjectID = *body.ProjectID
	}
	return respond(http.StatusOK, subscription), nil
}

// This namespace contains a NUL so model Project and model IDs cannot share it.
const eventSecretScope = "event-subscription\x00"

func (op *operation) createEventSecret(id string) (string, error) {
	secret, err := randomID("")
	if err != nil {
		return "", err
	}
	sealed, err := op.gateway.sealCredential(eventSecretScope, id, secret)
	if err != nil {
		return "", err
	}
	if _, err := op.exec(`INSERT INTO gateway_event_subscription_secrets (subscription_id, sealed_secret) VALUES ($1, $2)`,
		id, sealed); err != nil {
		return "", err
	}
	return secret, nil
}

func (op *operation) authorizedEventSubscription(id string, lock bool) (*string, error) {
	scopes, err := op.eventSubscriptionScopes()
	if err != nil {
		return nil, err
	}
	query := `SELECT project_id FROM gateway_event_subscriptions WHERE id=$1`
	if lock {
		query += ` FOR NO KEY UPDATE`
	}
	var projectID *string
	if err := op.row(query, id).Scan(&projectID); err != nil {
		return nil, missing(err)
	}
	return projectID, authorizeEventProject(scopes, projectID)
}

func rotateEventSecret(op *operation) (reply, error) {
	id := op.request.PathValue("id")
	projectID, err := op.authorizedEventSubscription(id, true)
	if err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`DELETE FROM gateway_event_subscription_secrets WHERE subscription_id=$1 AND expires_at <= $2`,
		id, op.now); err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`UPDATE gateway_event_subscription_secrets SET expires_at=$2 WHERE subscription_id=$1 AND expires_at IS NULL`,
		id, op.now.Add(eventSecretOverlap)); err != nil {
		return reply{}, err
	}
	secret, err := op.createEventSecret(id)
	if err != nil {
		return reply{}, err
	}
	op.event.ResourceID = id
	if projectID != nil {
		op.event.ProjectID = *projectID
	}
	return respond(http.StatusOK, struct {
		Secret string `json:"secret"`
	}{secret}), nil
}
