package protocol

import "context"

// Target distinguishes a known alias or MCP tool from catalog discovery.
// Task operations refer to the original publication revision.
type Target struct {
	Alias, Tool, Action, TaskID, MessageID string
}

type TargetService interface {
	Service
	Resolve(context.Context, Target) (Publication, error)
}

// TargetError carries only a public availability reason across adapters.
type TargetError struct {
	Reason string
	Err    error
}

func (e *TargetError) Error() string { return e.Reason }
func (e *TargetError) Unwrap() error { return e.Err }
