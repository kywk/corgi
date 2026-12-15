package integration

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

const (
	callbackToken = "n6-fixture-callback"
	readTool      = "notes.read"
	deleteTool    = "notes.delete"
	noteText      = "A node can summarize this fixture note."
)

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
	ResultPosts         int
	ToolPosts, ToolRuns int
	OutstandingTools    int
}

// The node callback is internal. Downstream consumers read the A2A Task.
type domainService struct {
	url        string
	projectID  string
	serviceKey api

	mu sync.Mutex

	stats domainCounts

	disconnectTool bool
}

func newDomain(t *testing.T, projectID string, toolKey api, disconnectTool bool) *domainService {
	t.Helper()
	d := &domainService{
		projectID: projectID, serviceKey: toolKey,
		disconnectTool: disconnectTool,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /results", d.store)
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

func (d *domainService) store(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.stats.ResultPosts++
	w.WriteHeader(http.StatusForbidden)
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
		call.Grant.UserID == "" || call.Grant.ToolID != readTool || r.PathValue("tool") != readTool {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	path := "/v1/projects/" + d.projectID + "/tool-grants/" + call.Grant.ID + "/consume"
	consumed, err := d.serviceKey.request(r.Context(), "POST", path, object{"arguments": call.Arguments})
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

func (d *domainService) verifyOwnerRead(t *testing.T, p project, target string, finished task, output string) {
	t.Helper()
	p.checkState(t, target, finished.ID, "TASK_STATE_COMPLETED")
	if finished.Attempt == nil || finished.User == "" || finished.ResultRef != "" {
		t.Fatal("missing service identity or attempt, or exposed result reference")
	}
	result := readJSON[struct {
		Artifacts []struct {
			Parts []struct{ Data json.RawMessage }
		}
	}](t, p.consumer.want(t, 200, "GET", p.httpPath(target)+"/tasks/"+finished.ID, nil))
	var want, got struct{ Summary string }
	if len(result.Artifacts) != 1 || len(result.Artifacts[0].Parts) != 1 || json.Unmarshal(result.Artifacts[0].Parts[0].Data, &got) != nil || json.Unmarshal([]byte(output), &want) != nil || got != want || got.Summary == "" {
		t.Fatal("unexpected A2A result artifact")
	}
	expect(t, "published tasks bypass host result store", d.counts().ResultPosts, 0)
}

func decodeRequest(w http.ResponseWriter, r *http.Request, target any) bool {
	return json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(target) == nil
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}
