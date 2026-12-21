package a2a

import (
	"context"
	"errors"
	"net/http"

	sdk "github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/whippet/corgi/internal/protocol"
)

// ChildCanceler cascades cancellation from a parent task to non-terminal descendant tasks.
type ChildCanceler interface {
	CancelChildren(ctx context.Context, workspaceID, projectID, parentTaskID string) error
}

// ChildCancelerFunc adapts a function to ChildCanceler.
type ChildCancelerFunc func(ctx context.Context, workspaceID, projectID, parentTaskID string) error

func (f ChildCancelerFunc) CancelChildren(ctx context.Context, workspaceID, projectID, parentTaskID string) error {
	return f(ctx, workspaceID, projectID, parentTaskID)
}

// CancelCascade invokes canceler when configured.
func CancelCascade(ctx context.Context, canceler ChildCanceler, workspaceID, projectID, parentTaskID string) error {
	if canceler == nil || workspaceID == "" || projectID == "" || parentTaskID == "" {
		return nil
	}
	return canceler.CancelChildren(ctx, workspaceID, projectID, parentTaskID)
}

// WithCancelCascade wraps a Session so canceling a parent task cascades to all child tasks.
func WithCancelCascade(session Session, workspaceID string, canceler ChildCanceler) Session {
	if canceler == nil || session.Service == nil || workspaceID == "" {
		return session
	}
	session.Service = cancelCascadeService{
		TargetService: session.Service,
		workspaceID:   workspaceID,
		projectID:     session.ProjectID,
		canceler:      canceler,
	}
	return session
}

// SessionWithCancelCascade opens a project-scoped session with child cancel cascade enabled.
func (d Dispatcher) SessionWithCancelCascade(ctx context.Context, c Caller, canceler ChildCanceler) (Session, error) {
	session, err := d.Session(ctx, c)
	if err != nil {
		return Session{}, err
	}
	return WithCancelCascade(session, c.WorkspaceID, canceler), nil
}

// WrapBindCancelCascade wraps a Bind function so HTTP A2A/MCP Cancel calls cascade to child tasks.
func WrapBindCancelCascade(bind Bind, workspace func(*http.Request) string, canceler ChildCanceler) Bind {
	if bind == nil || canceler == nil || workspace == nil {
		return bind
	}
	return func(r *http.Request, project string) (Session, error) {
		session, err := bind(r, project)
		if err != nil {
			return session, err
		}
		return WithCancelCascade(session, workspace(r), canceler), nil
	}
}

type cancelCascadeService struct {
	protocol.TargetService
	workspaceID string
	projectID   string
	canceler    ChildCanceler
}

func (s cancelCascadeService) Cancel(ctx context.Context, alias, id string) (protocol.Task, error) {
	t, err := s.TargetService.Cancel(ctx, alias, id)
	if err != nil {
		return t, err
	}
	if cascadeErr := CancelCascade(ctx, s.canceler, s.workspaceID, s.projectID, id); cascadeErr != nil {
		return t, errors.Join(err, cascadeErr)
	}
	return t, nil
}

func (s cancelCascadeService) SendStream(ctx context.Context, m protocol.Message, attach attachFunc, yield func(sdk.Event, error) bool) bool {
	if ss, ok := s.TargetService.(streamingService); ok {
		return ss.SendStream(ctx, m, attach, yield)
	}
	return false
}

func (s cancelCascadeService) SubscribeStream(ctx context.Context, alias, id string, attach attachFunc, yield func(sdk.Event, error) bool) bool {
	if ss, ok := s.TargetService.(streamingService); ok {
		return ss.SubscribeStream(ctx, alias, id, attach, yield)
	}
	return false
}
