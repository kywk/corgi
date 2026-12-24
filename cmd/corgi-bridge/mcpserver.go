package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/whippet/corgi/internal/billing"
	"github.com/whippet/corgi/internal/mount"
	"github.com/whippet/corgi/internal/scheduler/outbound"
)

const managerDispatchExtURI = "https://corgi.internal/ext/manager-dispatch/v1"

type activeTask struct {
	ProjectID    string
	Claimed      bool
	Canceled     bool
	Stop         *stopObservation
	TaskID       string
	ContextID    string
	ParentTaskID string
	AttemptID    string
	Version      int64
}

type TaskPart struct {
	Kind      string `json:"kind"`
	Text      string `json:"text,omitempty"`
	Data      any    `json:"data,omitempty"`
	MediaType string `json:"mediaType,omitempty"`
	URL       string `json:"url,omitempty"`
	Filename  string `json:"filename,omitempty"`
}

type WaitTaskInput struct{}

type WaitTaskOutput struct {
	WorkspaceID  string     `json:"workspaceId"`
	ProjectID    string     `json:"projectId"`
	AgentID      string     `json:"agentId"`
	Alias        string     `json:"alias"`
	TaskID       string     `json:"taskId"`
	ContextID    string     `json:"contextId,omitempty"`
	ParentTaskID string     `json:"parentTaskId,omitempty"`
	AttemptID    string     `json:"attemptId"`
	Input        any        `json:"input,omitempty"`
	Parts        []TaskPart `json:"parts,omitempty"`
	// Resources holds the approved Harness and Skill texts, in reading order.
	Resources []mount.Resource `json:"resources,omitempty"`
}

type delivery struct {
	WaitTaskOutput
	err error
}

type ReportProgressInput struct {
	AttemptID  string `json:"attemptId"`
	TaskID     string `json:"taskId"`
	StatusText string `json:"statusText"`
	Artifact   any    `json:"artifact,omitempty"`
}

type RequestInputParams struct {
	AttemptID string         `json:"attemptId"`
	TaskID    string         `json:"taskId"`
	Prompt    string         `json:"prompt"`
	Schema    map[string]any `json:"schema,omitempty"`
}

type CompleteTaskInput struct {
	AttemptID string               `json:"attemptId"`
	TaskID    string               `json:"taskId"`
	Status    string               `json:"status"`
	Output    any                  `json:"output,omitempty"`
	Usage     *billing.UsageReport `json:"usage,omitempty"`
}

type ToolAckOutput struct {
	OK     bool   `json:"ok"`
	TaskID string `json:"taskId"`
	Status string `json:"status"`
}

type ListWorkersInput struct {
	AttemptID      string   `json:"attemptId"`
	ParentTaskID   string   `json:"parentTaskId"`
	RequiredSkills []string `json:"requiredSkills,omitempty"`
	PreferredModel string   `json:"preferredModel,omitempty"`
	IncludeOffline bool     `json:"includeOffline,omitempty"`
}

type DelegateTaskInput struct {
	AttemptID      string   `json:"attemptId"`
	ParentTaskID   string   `json:"parentTaskId"`
	TargetAgentID  string   `json:"targetAgentId,omitempty"`
	RequiredSkills []string `json:"requiredSkills,omitempty"`
	PreferredModel string   `json:"preferredModel,omitempty"`
	Input          any      `json:"input,omitempty"`
	TaskID         string   `json:"taskId,omitempty"`
	ContextID      string   `json:"contextId,omitempty"`
}

type DelegateTaskOutput struct {
	ChildTaskID string           `json:"childTaskId"`
	Status      string           `json:"status"`
	Artifacts   []map[string]any `json:"artifacts,omitempty"`
	Metadata    map[string]any   `json:"metadata,omitempty"`
}

type MCPBridge struct {
	tr       *Transport
	incoming chan delivery

	mu     sync.Mutex
	active map[string]activeTask
}

func RunMCP(ctx context.Context, tr *Transport) error {
	srv, _ := NewMCPServer(tr)
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	errCh := make(chan error, 1)
	go func() { errCh <- tr.Run(runCtx) }()

	mcpErr := srv.Run(runCtx, &mcp.StdioTransport{})
	cancel()
	<-errCh
	if mcpErr != nil && ctx.Err() == nil {
		return tr.SafeErr(mcpErr)
	}
	return nil
}

func NewMCPServer(tr *Transport) (*mcp.Server, *MCPBridge) {
	b := &MCPBridge{
		tr:       tr,
		incoming: make(chan delivery, 64),
		active:   map[string]activeTask{},
	}
	tr.setRequestHandler(b.handleRequest, true)

	srv := mcp.NewServer(&mcp.Implementation{Name: "corgi-bridge", Version: "1.0.0-rc.1"}, nil)
	if tr.runtimeMeta.Role != "worker" && !b.isManager() {
		return srv, b
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "corgi_wait_task",
		Description: "Block until the next assigned task or input-required follow-up arrives from Gateway",
	}, b.waitTask)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "corgi_report_progress",
		Description: "Report working progress status and optional intermediate artifact for an active task",
	}, b.reportProgress)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "corgi_request_input",
		Description: "Pause an active task and request follow-up input from the caller",
	}, b.requestInput)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "corgi_complete_task",
		Description: "Finish an active task with completed or failed status, output, and optional usage/v1 metrics",
	}, b.completeTask)

	if tr.supervised {
		mcp.AddTool(srv, &mcp.Tool{Name: "corgi_check_cancel", Description: "Check for a Gateway cancellation of this exact execution"}, b.checkCancel)
		mcp.AddTool(srv, &mcp.Tool{Name: "corgi_report_stopped", Description: "Trusted supervisor only. Report observed process group exit after cancellation"}, b.reportStopped)
	}
	if b.isManager() {
		mcp.AddTool(srv, &mcp.Tool{
			Name:        "corgi_list_workers",
			Description: "Query available worker agents and live slot capacity in the authorized scope",
		}, b.listWorkers)
		mcp.AddTool(srv, &mcp.Tool{
			Name:        "corgi_delegate_task",
			Description: "Delegate a sub-task to a worker agent and block until terminal state or input-required",
		}, b.delegateTask)
	}
	return srv, b
}

func (b *MCPBridge) handleRequest(ctx context.Context, req outbound.A2ARequestPayload) {
	if req.Operation == "cancel" {
		b.cancelExecution(req)
		return
	}
	b.mu.Lock()
	if old, ok := b.active[req.TaskID]; ok && (old.Claimed || old.Canceled || old.AttemptID == req.AttemptID) {
		b.mu.Unlock()
		return
	}
	b.tr.AcquireSlot(req.TaskID)
	b.active[req.TaskID] = activeTask{
		ProjectID:    req.ProjectID,
		TaskID:       req.TaskID,
		ContextID:    req.ContextID,
		ParentTaskID: req.ParentTaskID,
		AttemptID:    req.AttemptID,
		Version:      req.Version,
	}
	b.mu.Unlock()

	next := delivery{WaitTaskOutput: WaitTaskOutput{
		WorkspaceID:  req.WorkspaceID,
		ProjectID:    req.ProjectID,
		AgentID:      req.AgentID,
		Alias:        req.Alias,
		TaskID:       req.TaskID,
		ContextID:    req.ContextID,
		ParentTaskID: req.ParentTaskID,
		AttemptID:    req.AttemptID,
		Input:        decodeRequestInput(req),
		Parts:        convertMessageParts(req.Message),
	}}
	if req.Message != nil {
		next.Resources, next.err = mount.Resources(req.Message.Metadata)
	}
	select {
	case b.incoming <- next:
	default:
		// A full queue must not block cancellation on the transport reader.
		go func() {
			select {
			case b.incoming <- next:
			case <-ctx.Done():
			}
		}()
	}
}

func (b *MCPBridge) waitTask(ctx context.Context, _ *mcp.CallToolRequest, _ WaitTaskInput) (*mcp.CallToolResult, WaitTaskOutput, error) {
	for {
		select {
		case task := <-b.incoming:
			att, err := b.getActiveTask(task.TaskID, task.AttemptID)
			if err != nil {
				continue
			}
			if task.err != nil { // Never hand unverified instructions to a model.
				b.fail(ctx, att, task.err)
				continue
			}
			if err = b.claim(ctx, att); err != nil {
				return nil, WaitTaskOutput{}, b.tr.SafeErr(err)
			}
			b.confirm(ctx, att, task.Resources)
			if _, err = b.getActiveTask(att.TaskID, att.AttemptID); err != nil {
				return nil, WaitTaskOutput{}, err
			}
			return nil, task.WaitTaskOutput, nil
		case <-ctx.Done():
			return nil, WaitTaskOutput{}, b.tr.SafeErr(ctx.Err())
		}
	}
}

func (b *MCPBridge) fail(ctx context.Context, att activeTask, cause error) {
	err := b.tr.SendEvent(ctx, att.AttemptID, outbound.A2AEventPayload{
		TaskID: att.TaskID, ContextID: att.ContextID, AttemptID: att.AttemptID, Version: att.Version, Final: true,
		Status: &outbound.EventStatus{State: "failed", Message: a2a.NewMessage(a2a.MessageRoleAgent, a2a.NewTextPart(cause.Error()))},
	})
	if err == nil {
		b.finishLocalTask(att.TaskID, att.AttemptID)
	}
}

// confirm reports what the host is about to read. The report is optional, so a
// failure does not stop the task.
func (b *MCPBridge) confirm(ctx context.Context, att activeTask, resources []mount.Resource) {
	if len(resources) == 0 {
		return
	}
	_ = b.tr.SendEvent(ctx, att.AttemptID, outbound.A2AEventPayload{
		TaskID: att.TaskID, ContextID: att.ContextID, AttemptID: att.AttemptID, Version: att.Version,
		Status: &outbound.EventStatus{State: "working"}, Metadata: mount.Report(nil, mount.Loading(resources)),
	})
}

func (b *MCPBridge) reportProgress(ctx context.Context, _ *mcp.CallToolRequest, in ReportProgressInput) (*mcp.CallToolResult, ToolAckOutput, error) {
	att, err := b.getActiveTask(in.TaskID, in.AttemptID)
	if err != nil {
		return nil, ToolAckOutput{}, err
	}
	ev := outbound.A2AEventPayload{
		TaskID:    att.TaskID,
		ContextID: att.ContextID,
		AttemptID: att.AttemptID,
		Version:   att.Version,
		Status: &outbound.EventStatus{
			State:   "working",
			Message: a2a.NewMessage(a2a.MessageRoleAgent, a2a.NewTextPart(in.StatusText)),
		},
		Artifact: buildArtifact(in.Artifact),
	}
	if err := b.tr.SendEvent(ctx, att.AttemptID, ev); err != nil {
		return nil, ToolAckOutput{}, b.tr.SafeErr(err)
	}
	return nil, ToolAckOutput{OK: true, TaskID: att.TaskID, Status: "working"}, nil
}

func (b *MCPBridge) requestInput(ctx context.Context, _ *mcp.CallToolRequest, in RequestInputParams) (*mcp.CallToolResult, ToolAckOutput, error) {
	att, err := b.getActiveTask(in.TaskID, in.AttemptID)
	if err != nil {
		return nil, ToolAckOutput{}, err
	}
	body := map[string]any{"prompt": in.Prompt}
	if len(in.Schema) > 0 {
		body["schema"] = in.Schema
	}
	outRaw, err := json.Marshal(body)
	if err != nil {
		return nil, ToolAckOutput{}, b.tr.SafeErr(err)
	}
	ev := outbound.A2AEventPayload{
		TaskID:    att.TaskID,
		ContextID: att.ContextID,
		AttemptID: att.AttemptID,
		Version:   att.Version,
		Status: &outbound.EventStatus{
			State:   "input-required",
			Message: a2a.NewMessage(a2a.MessageRoleAgent, a2a.NewTextPart(in.Prompt)),
		},
		Output: outRaw,
		Final:  true,
	}
	if err := b.tr.SendEvent(ctx, att.AttemptID, ev); err != nil {
		return nil, ToolAckOutput{}, b.tr.SafeErr(err)
	}
	b.finishLocalTask(att.TaskID, att.AttemptID)
	return nil, ToolAckOutput{OK: true, TaskID: att.TaskID, Status: "input-required"}, nil
}

func (b *MCPBridge) completeTask(ctx context.Context, _ *mcp.CallToolRequest, in CompleteTaskInput) (*mcp.CallToolResult, ToolAckOutput, error) {
	if in.Status != "completed" && in.Status != "failed" {
		return nil, ToolAckOutput{}, fmt.Errorf("invalid status %q (must be completed or failed)", in.Status)
	}
	att, err := b.getActiveTask(in.TaskID, in.AttemptID)
	if err != nil {
		return nil, ToolAckOutput{}, err
	}
	outRaw, err := marshalOutput(in.Output)
	if err != nil {
		return nil, ToolAckOutput{}, b.tr.SafeErr(err)
	}
	ev := outbound.A2AEventPayload{
		TaskID:    att.TaskID,
		ContextID: att.ContextID,
		AttemptID: att.AttemptID,
		Version:   att.Version,
		Status:    &outbound.EventStatus{State: in.Status},
		Output:    outRaw,
		Final:     true,
	}
	if in.Status == "completed" {
		if art := buildArtifact(in.Output); art != nil {
			ev.Artifacts = []*a2a.Artifact{art}
		}
	}
	if in.Usage != nil {
		ev.Metadata = map[string]any{billing.UsageExtURI: in.Usage}
	}
	if err := b.tr.SendEvent(ctx, att.AttemptID, ev); err != nil {
		return nil, ToolAckOutput{}, b.tr.SafeErr(err)
	}
	b.finishLocalTask(att.TaskID, att.AttemptID)
	return nil, ToolAckOutput{OK: true, TaskID: att.TaskID, Status: in.Status}, nil
}

func (b *MCPBridge) isManager() bool {
	return b.tr.runtimeMeta.Role == "manager"
}

func (b *MCPBridge) authorizeDispatch(parent, attemptID string) error {
	if !b.isManager() {
		return errors.New("manager role required")
	}
	if parent == "" {
		return errors.New("parentTaskId is required")
	}
	_, err := b.getActiveTask(parent, attemptID)
	return err
}

func (b *MCPBridge) listWorkers(ctx context.Context, _ *mcp.CallToolRequest, in ListWorkersInput) (*mcp.CallToolResult, outbound.RosterResponsePayload, error) {
	if err := b.authorizeDispatch(in.ParentTaskID, in.AttemptID); err != nil {
		return nil, outbound.RosterResponsePayload{}, err
	}
	resp, err := b.tr.RequestRoster(ctx, outbound.RosterQueryPayload{
		ParentTaskID:   in.ParentTaskID,
		RequiredSkills: in.RequiredSkills,
		PreferredModel: in.PreferredModel,
		IncludeOffline: in.IncludeOffline,
	})
	if err != nil {
		return nil, outbound.RosterResponsePayload{}, b.tr.SafeErr(err)
	}
	return nil, resp, nil
}

func (b *MCPBridge) delegateTask(ctx context.Context, _ *mcp.CallToolRequest, in DelegateTaskInput) (*mcp.CallToolResult, DelegateTaskOutput, error) {
	if err := b.authorizeDispatch(in.ParentTaskID, in.AttemptID); err != nil {
		return nil, DelegateTaskOutput{}, err
	}
	inputRaw, err := marshalOutput(in.Input)
	if err != nil {
		return nil, DelegateTaskOutput{}, b.tr.SafeErr(err)
	}
	op := "send"
	if in.TaskID != "" {
		op = "input"
	}
	req := outbound.A2ARequestPayload{
		Operation:    op,
		TaskID:       in.TaskID,
		ContextID:    in.ContextID,
		ParentTaskID: in.ParentTaskID,
		Input:        inputRaw,
		Metadata: map[string]any{
			managerDispatchExtURI: map[string]any{
				"parentTaskId":   in.ParentTaskID,
				"targetAgentId":  in.TargetAgentID,
				"requiredSkills": in.RequiredSkills,
				"preferredModel": in.PreferredModel,
			},
		},
	}
	raw, err := b.tr.DelegateTask(ctx, req)
	if err != nil {
		return nil, DelegateTaskOutput{}, b.tr.SafeErr(err)
	}
	var out DelegateTaskOutput
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, DelegateTaskOutput{}, b.tr.SafeErr(err)
	}
	return nil, out, nil
}

func (b *MCPBridge) getActiveTask(taskID, attemptID string) (activeTask, error) {
	if taskID == "" {
		return activeTask{}, errors.New("taskId is required")
	}
	if attemptID == "" {
		return activeTask{}, errors.New("attemptId is required")
	}
	b.mu.Lock()
	att, ok := b.active[taskID]
	b.mu.Unlock()
	if !ok || att.Canceled {
		return activeTask{}, fmt.Errorf("unknown or inactive task %q", taskID)
	}
	if att.AttemptID != attemptID {
		return activeTask{}, errors.New("attemptId does not match the active task")
	}
	return att, nil
}

func (b *MCPBridge) finishLocalTask(taskID, attemptID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if attemptID == "" || b.active[taskID].AttemptID != attemptID || b.active[taskID].Canceled {
		return
	}
	delete(b.active, taskID)
	b.tr.ReleaseSlot(taskID)
}
