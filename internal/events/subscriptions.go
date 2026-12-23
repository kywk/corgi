// Package events provides project-scoped transactional webhook delivery.
package events

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/whippet/corgi/internal/platform/audit"
	"github.com/whippet/corgi/internal/platform/database"
	"github.com/whippet/corgi/internal/platform/httpkit"
)

type Store struct {
	Pool *pgxpool.Pool
	// Timeout limits one delivery. Zero means 10 seconds.
	Timeout time.Duration
}

type EventSubscription struct {
	WorkspaceID string
	ProjectID   string
	ID          string
	Endpoint    string
	SecretRef   string
	Enabled     bool
	EventTypes  []string
	CreatedAt   time.Time
}

// ErrEndpoint marks an address the Gateway will not deliver to.
var ErrEndpoint = errors.New("invalid HTTPS webhook endpoint")

func address(endpoint string) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.Contains(endpoint, "#") || strings.Contains(u.Host, "%") || strings.HasSuffix(u.Host, ":") {
		return "", ErrEndpoint
	}
	port := u.Port()
	if port == "" {
		port = "443"
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || n == 0 {
		return "", ErrEndpoint
	}
	return net.JoinHostPort(u.Hostname(), port), nil
}

// ValidateEndpoint requires a reachable public TCP endpoint. The transport
// checks the resolved destination again on every connection.
func ValidateEndpoint(ctx context.Context, endpoint string) error {
	addr, err := address(endpoint)
	if err != nil {
		return err
	}
	c, err := httpkit.SafeDialContext(ctx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrEndpoint, err)
	}
	return c.Close()
}

// A disabled subscription may keep an unreachable address, so a broken
// receiver can still be switched off.
func (sub EventSubscription) checkEndpoint(ctx context.Context) error {
	if sub.Enabled {
		return ValidateEndpoint(ctx, sub.Endpoint)
	}
	_, err := address(sub.Endpoint)
	return err
}

func (s Store) Create(ctx context.Context, sub EventSubscription) error {
	return s.save(ctx, sub, true)
}
func (s Store) Update(ctx context.Context, sub EventSubscription) error {
	return s.save(ctx, sub, false)
}

func (s Store) save(ctx context.Context, sub EventSubscription, create bool) error {
	if sub.WorkspaceID == "" || sub.ProjectID == "" || sub.ID == "" || sub.SecretRef == "" || len(sub.EventTypes) == 0 {
		return errors.New("incomplete event subscription")
	}
	for _, t := range sub.EventTypes {
		if strings.TrimSpace(t) == "" {
			return errors.New("empty event type")
		}
	}
	if err := sub.checkEndpoint(ctx); err != nil {
		return err
	}
	return database.WithTx(ctx, s.Pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		// An update leaves the key alone. Only RotateSecret replaces it.
		q := `UPDATE events_event_subscriptions SET endpoint=$4,enabled=$5 WHERE workspace_id=$1 AND project_id=$2 AND subscription_id=$3`
		args := []any{sub.WorkspaceID, sub.ProjectID, sub.ID, sub.Endpoint, sub.Enabled}
		if create {
			q = `INSERT INTO events_event_subscriptions(workspace_id,project_id,subscription_id,endpoint,enabled,secret_ref) VALUES($1,$2,$3,$4,$5,$6)`
			args = append(args, sub.SecretRef)
		}
		tag, err := tx.Exec(ctx, q, args...)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return pgx.ErrNoRows
		}
		if !create {
			if _, err = tx.Exec(ctx, `DELETE FROM events_subscription_types WHERE workspace_id=$1 AND project_id=$2 AND subscription_id=$3`, sub.WorkspaceID, sub.ProjectID, sub.ID); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `INSERT INTO events_subscription_types(workspace_id,project_id,subscription_id,event_type)
 SELECT $1,$2,$3,unnest($4::text[]) ON CONFLICT DO NOTHING`, sub.WorkspaceID, sub.ProjectID, sub.ID, sub.EventTypes)
		if err != nil {
			return err
		}
		return sub.record(ctx, tx, map[string]any{"enabled": sub.Enabled, "eventTypes": sub.EventTypes})
	})
}

// record keeps only the receiver's host. Webhook paths and queries often carry
// a secret of their own.
func (sub EventSubscription) record(ctx context.Context, tx pgx.Tx, details map[string]any) error {
	if u, err := url.Parse(sub.Endpoint); err == nil {
		details["host"] = u.Host
	}
	return audit.Record(ctx, tx, audit.Change{WorkspaceID: sub.WorkspaceID, ProjectID: sub.ProjectID, Subject: sub.ID, Details: details})
}

const subscriptionRows = `SELECT s.workspace_id,s.project_id,s.subscription_id,s.endpoint,s.secret_ref,s.enabled,
 ARRAY(SELECT event_type FROM events_subscription_types t WHERE (t.workspace_id,t.project_id,t.subscription_id)=(s.workspace_id,s.project_id,s.subscription_id) ORDER BY event_type),s.created_at
 FROM events_event_subscriptions s`
const subscriptions = subscriptionRows + ` WHERE s.workspace_id=$1 AND s.project_id=$2`

func (s Store) Get(ctx context.Context, w, p, id string) (EventSubscription, error) {
	rows, err := s.Pool.Query(ctx, subscriptions+" AND s.subscription_id=$3", w, p, id)
	if err != nil {
		return EventSubscription{}, err
	}
	return pgx.CollectOneRow(rows, pgx.RowToStructByPos[EventSubscription])
}
func (s Store) List(ctx context.Context, w, p string) ([]EventSubscription, error) {
	rows, err := s.Pool.Query(ctx, subscriptions+" ORDER BY s.subscription_id", w, p)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[EventSubscription])
}

// ProjectRef names one project whose subscriptions are listed.
type ProjectRef struct{ WorkspaceID, ProjectID string }

// ListProjects reads many projects in one query, keeping the caller's order.
func (s Store) ListProjects(ctx context.Context, refs []ProjectRef) ([]EventSubscription, error) {
	if len(refs) == 0 {
		return nil, nil
	}
	workspaces, projects := split(refs)
	rows, err := s.Pool.Query(ctx, subscriptionRows+` JOIN unnest($1::text[],$2::text[]) WITH ORDINALITY q(workspace_id,project_id,n)
 ON s.workspace_id=q.workspace_id AND s.project_id=q.project_id ORDER BY q.n,s.subscription_id`, workspaces, projects)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[EventSubscription])
}

// Delete removes delivery history too. Disable instead to retain records.
func (s Store) Delete(ctx context.Context, w, p, id string) error {
	return database.WithTx(ctx, s.Pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		const scope = " WHERE workspace_id=$1 AND project_id=$2 AND subscription_id=$3"
		var locked string
		if err := tx.QueryRow(ctx, "SELECT subscription_id FROM events_event_subscriptions"+scope+" FOR UPDATE", w, p, id).Scan(&locked); err != nil {
			return err
		}
		for _, q := range []string{"DELETE FROM events_subscription_types", "DELETE FROM events_event_deliveries", "DELETE FROM events_event_subscriptions"} {
			if _, err := tx.Exec(ctx, q+scope, w, p, id); err != nil {
				return err
			}
		}
		return nil
	})
}
