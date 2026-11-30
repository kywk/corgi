package integration

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	callbackToken = "n6-fixture-callback"
	readTool      = "notes.read"
	deleteTool    = "notes.delete"
	noteText      = "A node can summarize this fixture note."
)

type storedResult struct {
	ProjectID   string `json:"project_id"`
	WorkspaceID string `json:"workspace_id"`
	UserID      string `json:"user_id"`
	TaskID      string `json:"task_id"`
	AttemptID   string `json:"attempt_id"`
	Output      string `json:"output"`
}

type grant struct {
	ID          string `json:"grant_id"`
	ProjectID   string `json:"project_id"`
	WorkspaceID string `json:"workspace_id"`
	UserID      string `json:"user_id"`
	TaskID      string `json:"task_id"`
	AttemptID   string `json:"attempt_id"`
	ToolID      string `json:"tool_id"`
}

type domainCounts struct {
	ResultPosts, ResultWrites int
	ToolPosts, ToolRuns       int
	OutstandingTools          int
}

// domainService stands in for a domain backend. A write is keyed by attempt;
// GET checks the current task owner and published reference with real Gateway.
type domainService struct {
	url        string
	gateway    api
	projectID  string
	serviceKey api

	mu             sync.Mutex
	results        map[string]storedResult
	stats          domainCounts
	dropResult     bool
	disconnectTool bool
}

func newDomain(t *testing.T, h harness, projectID string, toolKey api, disconnectTool bool) *domainService {
	t.Helper()
	d := &domainService{
		gateway:   api{client: h.admin.client, base: h.admin.base},
		projectID: projectID, serviceKey: toolKey, results: make(map[string]storedResult),
		disconnectTool: disconnectTool,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /results", d.store)
	mux.HandleFunc("GET /results/{attempt}", d.read)
	mux.HandleFunc("POST /tools/{tool}", d.tool)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	d.url = server.URL
	return d
}

func (d *domainService) config() object {
	return object{"result_url": d.url + "/results", "token_env": "N6_CALLBACK_TOKEN"}
}

func (d *domainService) counts() domainCounts {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.stats
}

func (d *domainService) dropNextResult() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.dropResult = true
}

func (d *domainService) store(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	d.stats.ResultPosts++
	d.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer "+callbackToken {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	var value storedResult
	if !decodeRequest(w, r, &value) || value.ProjectID != d.projectID ||
		value.WorkspaceID != workspace || value.UserID != owner || value.TaskID == "" || value.AttemptID == "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	d.mu.Lock()
	old, exists := d.results[value.AttemptID]
	if exists && old != value {
		d.mu.Unlock()
		w.WriteHeader(http.StatusConflict)
		return
	}
	if !exists {
		d.results[value.AttemptID] = value
		d.stats.ResultWrites++
	}
	drop := d.dropResult
	d.dropResult = false
	d.mu.Unlock()
	if drop {
		panic(http.ErrAbortHandler)
	}
	writeJSON(w, object{"result_ref": "results/" + value.AttemptID})
}

func (d *domainService) read(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	value, found := d.results[r.PathValue("attempt")]
	d.mu.Unlock()
	if !found {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	reader := d.gateway
	var bearer bool
	reader.token, bearer = strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !bearer || reader.token == "" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	reader.user = r.Header.Get("X-Gateway-User-ID")
	result, err := reader.request(r.Context(), "GET", "/v1/tasks/"+value.TaskID, nil)
	var current task
	if err != nil || result.status != http.StatusOK || json.Unmarshal(result.body, &current) != nil ||
		current.Status != "succeeded" || current.ResultRef != "results/"+value.AttemptID ||
		current.Project != value.ProjectID || current.Workspace != value.WorkspaceID || current.User != value.UserID {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	writeJSON(w, value)
}

func (d *domainService) tool(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	d.stats.ToolPosts++
	d.mu.Unlock()
	var call struct {
		Grant     grant           `json:"grant"`
		Arguments json.RawMessage `json:"arguments"`
	}
	var args struct {
		NoteID string `json:"note_id"`
	}
	if r.Header.Get("Authorization") != "Bearer "+callbackToken || !decodeRequest(w, r, &call) ||
		json.Unmarshal(call.Arguments, &args) != nil || args.NoteID != "welcome" ||
		call.Grant.ID == "" || call.Grant.ProjectID != d.projectID || call.Grant.WorkspaceID != workspace ||
		call.Grant.UserID != owner || call.Grant.ToolID != readTool || r.PathValue("tool") != readTool {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	consumed, err := d.serviceKey.request(r.Context(), "POST", "/v1/tool-grants/"+call.Grant.ID+"/consume", object{"arguments": call.Arguments})
	var checked grant
	if err != nil || consumed.status != http.StatusOK || json.Unmarshal(consumed.body, &checked) != nil || checked != call.Grant {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	d.mu.Lock()
	d.stats.ToolRuns++
	if d.disconnectTool {
		// The operation has started. Losing its HTTP connection does not stop it.
		d.stats.OutstandingTools++
	}
	d.mu.Unlock()
	if d.disconnectTool {
		panic(http.ErrAbortHandler)
	}
	writeJSON(w, object{"text": noteText})
}

func (d *domainService) verifyOwnerRead(t *testing.T, p project, finished task, output string) {
	t.Helper()
	if finished.Attempt == nil || finished.ResultRef == "" {
		t.Fatal("completed task has no attempt or result reference")
	}
	reader := p.consumers[workspace]
	reader.base = d.url
	reader.client = &http.Client{Timeout: 3 * time.Second}
	path := "/" + finished.ResultRef
	value := readJSON[storedResult](t, reader.want(t, 200, "GET", path, nil))
	if value != (storedResult{p.id, workspace, owner, finished.ID, finished.Attempt.ID, output}) {
		t.Fatal("owner result does not match the task, attempt, scope and output")
	}
	reader.user = "fixture-other-user"
	reader.want(t, 404, "GET", path, nil)
	other := p.consumers[workspace]
	other.user = reader.user
	other.want(t, 404, "GET", "/v1/tasks/"+finished.ID, nil)
}

func decodeRequest(w http.ResponseWriter, r *http.Request, target any) bool {
	return json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(target) == nil
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}
