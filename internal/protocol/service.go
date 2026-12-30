// Package protocol is the request-scoped boundary shared by the A2A and MCP
// adapters. The gateway binds the caller before constructing a Service and
// rechecks permissions on each operation. No credentials cross this boundary.
package protocol

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/whippet/corgi/internal/artifact"
)

var (
	ErrInvalid = errors.New("invalid request")
	ErrDenied  = errors.New("permission denied")
	ErrMissing = errors.New("not found")
	ErrState   = errors.New("invalid task state")
	ErrAuth    = errors.New("authentication required")
)

type Publication struct {
	Recovery   bool   `json:"-"`
	Resolution string `json:"-"`
	// Resolved lets the service that answered Resolve skip repeating the lookup
	// when the same request sends right after. Adapters pass it on unread.
	Resolved                                          any `json:"-"`
	Alias, ToolName, Capability, Version              string
	Input, Output                                     json.RawMessage
	Streaming, Cancel, MultiTurn, InputRequired, Push bool
	Timeout                                           time.Duration
}
type Message struct {
	Resolution                          string `json:"-"`
	Resolved                            any    `json:"-"`
	Alias, MessageID, ContextID, TaskID string
	Input                               json.RawMessage
}
type Task struct {
	Claim, Stop                          json.RawMessage `json:"-"`
	ID, ContextID, Alias, Status, Reason string
	CreatedAt, UpdatedAt                 time.Time
	Version                              int64
	Artifacts                            []artifact.Result
}

func (t Task) Terminal() bool {
	switch t.Status {
	case "succeeded", "failed", "cancelled", "rejected":
		return true
	}
	return false
}
func (t Task) Interrupted() bool { return t.Status == "waiting_input" || t.Status == "waiting_auth" }

type Query struct {
	Alias, ContextID, Status, Cursor string
	Limit                            int
	Since                            time.Time
}
type Page struct {
	Tasks []Task
	Next  string
	Total int
}
type PushConfig struct{ ID, URL string }

// Empty alias is allowed for catalog discovery and MCP task operations.
// Get with results=false returns metadata only. List never consumes artifacts.
// Watch emits the latest snapshot followed by changes until terminal state,
// interruption, context cancellation or a callback error.
type Service interface {
	Discover(context.Context, string) ([]Publication, error)
	Send(context.Context, Message) (Task, error)
	Get(ctx context.Context, alias, id string, results bool) (Task, error)
	List(context.Context, Query) (Page, error)
	Cancel(ctx context.Context, alias, id string) (Task, error)
	Watch(ctx context.Context, alias, id string, emit func(Task) error) error
	Push(ctx context.Context, alias, id, action string, cfg PushConfig) ([]PushConfig, error) // create,get,list,delete
}
