package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/whippet/corgi"
	"github.com/whippet/corgi/runtime"
)

const (
	projectID     = "embedded-example"
	workspaceID   = "notes"
	ownerID       = "local-owner"
	poolID        = "local"
	capability    = "notes.summarize"
	toolID        = "notes.read"
	noteName      = "read_note"
	providerID    = "embedded-notes-provider"
	agentID       = "embedded-notes"
	localURL      = "http://gateway.local"
	workspacePath = "/v1/admin/workspaces/" + workspaceID
	projectPath   = workspacePath + "/projects/" + projectID
)

var resourceCapabilities = []string{"layered_load", "gateway_tools_only"}

var notesTool = runtime.ToolDefinition{
	ID: toolID, Name: noteName, Description: "Read the welcome note by ID",
	Parameters: json.RawMessage(`{"type":"object","properties":{"note_id":{"type":"string","enum":["welcome"]}},"required":["note_id"],"additionalProperties":false}`),
}

type adminKey struct{}

// hostAdminIdentity grants the host's own setup calls a superadmin assignment.
// Only the host sets the context value; request headers cannot assert it.
func hostAdminIdentity(req *http.Request) (gateway.AdminIdentity, error) {
	actor, _ := req.Context().Value(adminKey{}).(string)
	if actor == "" {
		return gateway.AdminIdentity{}, nil
	}
	return gateway.AdminIdentity{
		Actor:       gateway.Actor{Kind: "human", ID: actor},
		Assignments: []gateway.RoleAssignment{{ID: actor, Role: "superadmin"}},
	}, nil
}

func asAdmin(ctx context.Context, actor string) context.Context {
	return context.WithValue(ctx, adminKey{}, actor)
}

// This transport keeps the host's Gateway requests in-process.
type localTransport struct{ handler http.Handler }

func (t localTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body != nil {
		defer req.Body.Close()
	}
	if err := req.Context().Err(); err != nil {
		return nil, err
	}
	response := httptest.NewRecorder()
	t.handler.ServeHTTP(response, req)
	if err := req.Context().Err(); err != nil {
		return nil, err
	}
	return response.Result(), nil
}

type host struct {
	dir    string
	local  state
	client *http.Client
}

type modelConfig struct {
	Endpoint   string
	Model      string
	Credential string
}

func (h *host) bootstrap(ctx context.Context, model modelConfig) error {
	admin := asAdmin(ctx, "embedded-host")
	var project gateway.Project
	if err := h.call(admin, http.MethodGet, projectPath, nil, &project, ""); err != nil {
		var fault *runtime.APIError
		if !errors.As(err, &fault) || fault.Status != http.StatusNotFound {
			return err
		}
		if err := h.call(admin, http.MethodGet, workspacePath, nil, nil, ""); err != nil {
			if !errors.As(err, &fault) || fault.Status != http.StatusNotFound {
				return err
			}
			if err := h.call(admin, http.MethodPost, "/v1/admin/workspaces", map[string]string{"id": workspaceID, "name": "Notes"}, nil, ""); err != nil {
				return err
			}
		}
		policy := gateway.Policy{
			Capabilities: []string{capability}, Tools: []string{toolID},
			ResourcePools: []string{poolID}, ModelIDs: []string{model.Model}, MaxConcurrency: 1, ModelRequestBudget: 1000,
		}
		if err := h.call(admin, http.MethodPost, workspacePath+"/projects", map[string]any{
			"id": projectID, "name": "Embedded notes", "background": "The host owns a read-only collection of notes.",
			"limits": policy, "policy": policy,
		}, nil, ""); err != nil {
			return err
		}
	} else if !slices.Contains(project.Policy.ModelIDs, model.Model) {
		return errors.New("the embedded Project was initialized with a different model")
	}
	if err := h.configureProvider(admin, model); err != nil {
		return err
	}
	if err := h.publishAgent(ctx, admin, model.Model); err != nil {
		return err
	}
	if h.local.ProjectToken == "" {
		var issued struct {
			Token string `json:"token"`
		}
		if err := h.call(admin, http.MethodPost, projectPath+"/keys", map[string]any{
			"name": "Notes consumer and tools", "environment": "non_prod", "owner_actor_id": ownerID, "owning_team": "notes",
		}, &issued, ""); err != nil {
			return err
		}
		h.local.ProjectToken = issued.Token
		if err := saveState(h.dir, h.local); err != nil {
			return err
		}
	}
	if h.local.NodeToken != "" {
		return nil
	}
	var issued struct {
		Token string `json:"token"`
	}
	if err := h.call(admin, http.MethodPost, "/v1/admin/nodes", map[string]any{
		"id": h.local.NodeID, "name": "Embedded notes worker", "kind": "worker", "mode": "managed",
		"pool_id": poolID, "capacity": 1, "model_route": "gateway",
		"projects": []gateway.Scope{{WorkspaceID: workspaceID, ProjectID: projectID}},
	}, &issued, ""); err != nil {
		return err
	}
	h.local.NodeToken = issued.Token
	return saveState(h.dir, h.local)
}

func (h *host) configureProvider(admin context.Context, model modelConfig) error {
	const providers = "/v1/admin/providers"
	type provider struct {
		ID         string `json:"id"`
		Version    int64  `json:"version"`
		SyncStatus string `json:"sync_status"`
		SyncError  string `json:"sync_error_code"`
	}
	var list struct {
		Providers []provider `json:"providers"`
	}
	if err := h.call(admin, http.MethodGet, providers, nil, &list, ""); err != nil {
		return err
	}
	var version int64
	for _, entry := range list.Providers {
		if entry.ID == providerID {
			version = entry.Version
			break
		}
	}
	path := providers + "/" + providerID
	if err := h.call(admin, http.MethodPut, path, map[string]any{
		"kind": "openai_compatible", "name": "Embedded notes model", "enabled": true,
		"endpoint": model.Endpoint, "credential": model.Credential, "expected_version": version,
	}, nil, ""); err != nil {
		return err
	}
	var synced provider
	if err := h.call(admin, http.MethodPost, path+"/sync", nil, &synced, ""); err != nil {
		return err
	}
	if synced.SyncStatus != "succeeded" {
		return fmt.Errorf("embedded Provider sync: %s (%s)", synced.SyncStatus, synced.SyncError)
	}
	return h.call(admin, http.MethodPut, workspacePath+"/provider-grants/"+providerID,
		map[string]bool{"enabled": true}, nil, "")
}

func (h *host) publishAgent(ctx, admin context.Context, modelID string) error {
	publication := projectPath + "/publication"
	if err := h.call(admin, http.MethodGet, publication, nil, nil, ""); err == nil {
		return nil
	} else if !isNotFound(err) {
		return err
	}
	const catalog = "/v1/admin/company-agents"
	var agent gateway.CompanyAgent
	if err := h.call(admin, http.MethodGet, catalog+"/"+agentID, nil, &agent, ""); err != nil {
		if !isNotFound(err) {
			return err
		}
		if err := h.call(admin, http.MethodPost, catalog, map[string]any{
			"id": agentID, "name": "Notes assistant", "enabled": true, "capability": capability,
			"provider_id": providerID, "model_id": modelID, "model_route": "gateway", "model_requests": 2, "tools": []string{toolID},
			"harness": "", "skills": []string{},
			"pricing": map[string]any{"kind": "free", "amount_minor": 0, "currency": ""},
		}, nil, ""); err != nil {
			return err
		}
		if err := h.call(admin, http.MethodGet, catalog+"/"+agentID, nil, &agent, ""); err != nil {
			return err
		}
	}
	var assignment gateway.WorkspaceAgentAssignment
	if err := h.call(admin, http.MethodPut, projectPath+"/agents/"+agentID,
		map[string]bool{"allow_project_customization": false}, &assignment, ""); err != nil {
		return err
	}
	var draft struct {
		ID      string `json:"draft_id"`
		Version int64  `json:"draft_version"`
	}
	if err := h.call(admin, http.MethodPost, publication+"/drafts", map[string]any{
		"base_revision": 0, "change_reason_code": "initial",
		"settings": map[string]any{
			"direct_agent_ids": []string{agentID}, "groups": map[string]any{},
			"agents": map[string]map[string]int64{
				agentID: {"company_revision": agent.Revision, "assignment_revision": assignment.Revision},
			},
		},
	}, &draft, ""); err != nil {
		return err
	}
	path := publication + "/drafts/" + url.PathEscape(draft.ID)
	expected := map[string]int64{"expected_draft_version": draft.Version}
	var preflight struct {
		DraftVersion int64 `json:"draft_version"`
		Blocked      bool  `json:"blocked"`
	}
	if err := h.call(admin, http.MethodPost, path+"/preflight", expected, &preflight, ""); err != nil {
		return err
	}
	if preflight.Blocked {
		return errors.New("embedded publication preflight is blocked")
	}
	expected["expected_draft_version"] = preflight.DraftVersion
	if err := h.call(asAdmin(ctx, "embedded-reviewer"), http.MethodPost, path+"/approve", expected, nil, ""); err != nil {
		return err
	}
	return h.call(admin, http.MethodPost, path+"/publish", expected, nil, "")
}

func isNotFound(err error) bool {
	var fault *runtime.APIError
	return errors.As(err, &fault) && fault.Status == http.StatusNotFound
}

func (h *host) execute(ctx context.Context, modelID, idempotencyKey, input string, useMCP bool) (err error) {
	node, err := runtime.NewNodeClient(localURL, h.local.NodeID, h.local.NodeToken, h.client)
	if err != nil {
		return err
	}
	tools := []runtime.ToolDefinition{notesTool}
	var projects map[runtime.ProjectKey]runtime.MCPConfig
	if useMCP {
		config, closeMCP, err := startNotesMCP(h.local.ProjectToken)
		if err != nil {
			return err
		}
		defer closeMCP()
		tools = nil
		projects = map[runtime.ProjectKey]runtime.MCPConfig{{WorkspaceID: workspaceID, ProjectID: projectID}: config}
	}
	worker, err := runtime.NewMCPChatWorker(node, tools, h.readNote, h.storeResult, projects)
	if err != nil {
		return err
	}
	manager, err := runtime.NewManager(node, worker, runtime.ManagerConfig{
		Capacity: 1, Kind: "worker", ModelRoute: "gateway", Capabilities: []string{capability},
		ReadyModelIDs: []string{modelID}, RuntimeCapabilities: resourceCapabilities,
		OnControlError: func(err error) { log.Print(err) },
	})
	if err != nil {
		return err
	}
	taskID, err := h.submit(ctx, idempotencyKey, input)
	if err != nil {
		return err
	}
	workerCtx, stop := context.WithCancel(ctx)
	stopped := make(chan struct{})
	var workerErr error
	go func() {
		workerErr = manager.Run(workerCtx)
		close(stopped)
	}()
	defer func() {
		stop()
		<-stopped
		err = errors.Join(err, workerErr)
	}()
	poll := time.NewTicker(250 * time.Millisecond)
	defer poll.Stop()
	for {
		view, err := h.getTask(ctx, taskID)
		if err != nil {
			return err
		}
		switch view.Status {
		case "succeeded", "failed", "cancelled", "waiting_input":
			if err := h.print(view); err != nil {
				return err
			}
			if view.Status != "succeeded" {
				return fmt.Errorf("task %s ended in %s", view.ID, view.Status)
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("wait for task %s (%s, %s): %w", taskID, view.Status, view.ReasonCode, ctx.Err())
		case <-stopped:
			return errors.New("node stopped before the task finished")
		case <-poll.C:
		}
	}
}

func (h *host) submit(ctx context.Context, idempotencyKey, input string) (string, error) {
	target := gateway.WorkbenchTaskTarget{Type: "agent", ID: agentID}
	var discovery struct {
		Targets []gateway.WorkbenchTaskTarget `json:"targets"`
	}
	if err := h.call(ctx, http.MethodGet, "/v1/targets", nil, &discovery, h.local.ProjectToken); err != nil {
		return "", submissionError(err)
	}
	if !slices.Contains(discovery.Targets, target) {
		return "", errors.New("embedded notes Agent is unavailable in the published targets")
	}
	var submitted struct {
		TaskID string `json:"task_id"`
	}
	err := h.call(ctx, http.MethodPost, "/v1/tasks", map[string]any{
		"target": target, "input": map[string]string{"task": input},
		"idempotency_key": idempotencyKey,
	}, &submitted, h.local.ProjectToken)
	return submitted.TaskID, submissionError(err)
}

func submissionError(err error) error {
	var fault *runtime.APIError
	if errors.As(err, &fault) && fault.Status == http.StatusUnauthorized && fault.Code == "credential_suspended" {
		return fmt.Errorf("Project Key 已暫停。請聯絡管理者，恢復後沿用原冪等鍵重新送件（%w）", err)
	}
	return err
}

func (h *host) readNote(ctx context.Context, grant runtime.ToolGrant, arguments json.RawMessage) (json.RawMessage, error) {
	if !noteAccess(grant, arguments) {
		return nil, errors.New("note access denied")
	}
	var consumed runtime.ToolGrant
	path := "/v1/tool-grants/" + url.PathEscape(grant.ID) + "/consume"
	if err := h.call(ctx, http.MethodPost, path, map[string]json.RawMessage{"arguments": arguments}, &consumed, h.local.ProjectToken); err != nil {
		return nil, err
	}
	if consumed.ID != grant.ID || consumed.ToolID != toolID || consumed.AttemptID != grant.AttemptID || consumed.TaskID != grant.TaskID ||
		consumed.ProjectID != projectID || consumed.WorkspaceID != workspaceID || consumed.UserID != ownerID {
		return nil, errors.New("consumed grant does not authorize this note")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return json.Marshal(welcomeNote())
}

func noteAccess(grant runtime.ToolGrant, arguments json.RawMessage) bool {
	var input map[string]string
	return grant.ProjectID == projectID && grant.WorkspaceID == workspaceID && grant.UserID == ownerID && grant.ToolID == toolID &&
		json.Unmarshal(arguments, &input) == nil && len(input) == 1 && input["note_id"] == "welcome"
}

func welcomeNote() map[string]string {
	return map[string]string{"text": "The notes stay in the host's local collection."}
}

func (h *host) storeResult(ctx context.Context, a runtime.Assignment, text string) (string, error) {
	if a.ProjectID != projectID || a.WorkspaceID != workspaceID || a.UserID != ownerID {
		return "", errors.New("result access denied")
	}
	ref := "result-" + a.AttemptID
	if !filepath.IsLocal(ref) || filepath.Base(ref) != ref {
		return "", errors.New("invalid result reference")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return ref, writePrivateFile(h.dir, ref, []byte(text))
}

func (h *host) getTask(ctx context.Context, id string) (gateway.Task, error) {
	var view struct {
		Task gateway.Task `json:"task"`
	}
	err := h.call(ctx, http.MethodGet, "/v1/tasks/"+url.PathEscape(id), nil, &view, h.local.ProjectToken)
	if err == nil && view.Task.ID != id {
		err = errors.New("unexpected task response")
	}
	return view.Task, err
}

func (h *host) print(view gateway.Task) error {
	var text string
	if ref := view.ResultRef; ref != "" {
		if !strings.HasPrefix(ref, "result-") || !filepath.IsLocal(ref) || filepath.Base(ref) != ref {
			return errors.New("invalid result reference")
		}
		output, err := os.ReadFile(filepath.Join(h.dir, ref))
		if err != nil {
			return err
		}
		text = string(output)
	}
	return json.NewEncoder(os.Stdout).Encode(struct {
		gateway.Task
		Output string `json:"output,omitempty"`
	}{view, text})
}

func (h *host) call(ctx context.Context, method, path string, body, result any, projectToken string) error {
	var payload []byte
	if body != nil {
		var err error
		payload, err = json.Marshal(body)
		if err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, localURL+path, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if projectToken != "" {
		req.Header.Set("Authorization", "Bearer "+projectToken)
		req.Header.Set("X-Gateway-User-ID", ownerID)
	}
	response, err := h.client.Do(req)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	decoder := json.NewDecoder(response.Body)
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		var fault struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		_ = decoder.Decode(&fault)
		return fmt.Errorf("%s %s: %w", method, path, &runtime.APIError{Status: response.StatusCode, Code: fault.Error.Code})
	}
	if result != nil {
		return decoder.Decode(result)
	}
	return nil
}
