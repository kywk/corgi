package gateway

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/whippet/corgi/internal/testdb"
)

func TestNativeRequirementTask(t *testing.T) {
	f, g, s, other := invocationFixture(t)
	key := invocationKey(t, f, s, other)
	peer := invocationKey(t, f, s)
	pin := approvedBinding(t, g, testdb.BindingTarget{WorkspaceID: s.WorkspaceID, ProjectID: s.ProjectID, LineageID: key.Key.LineageID, Alias: "direct", Name: "writer"})
	base := "/v1/projects/" + s.ProjectID
	task := pa21Request(t, g, key.Token, base+"/messages:send", crWire(crObject{"name": "writer", "bindingId": pin.ID, "bindingRevision": pin.Revision, "messageId": "first", "input": crObject{"text": "hello"}}), 200)
	id := regString(task, "taskId")
	check := func(token, method, path string, want int, contains string) {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader("{}"))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("A2A-Version", "1.0")
		w := httptest.NewRecorder()
		g.mux.ServeHTTP(w, r)
		if w.Code != want || !strings.Contains(w.Body.String(), contains) {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
		}
	}
	check(key.Token, "GET", base+"/agents/writer/http/tasks/"+id, 404, "TASK_NOT_FOUND")
	check(key.Token, "POST", base+"/agents/writer/http/tasks/"+id+":cancel", 404, "TASK_NOT_FOUND")
	check(key.Token, "GET", base+"/agents/direct/http/tasks/"+id, 200, id)
	path := base + "/requirements/writer/tasks/" + id
	check(key.Token, "GET", path, 200, id)
	check(peer.Token, "POST", path+":cancel", 404, "task_not_found")
	check(key.Token, "GET", strings.Replace(path, s.ProjectID, other.ProjectID, 1), 404, "task_not_found")
	check(key.Token, "POST", strings.Replace(path, "writer", "direct", 1)+":cancel", 404, "task_not_found")
	check(key.Token, "POST", path, 404, "task_not_found")
	check(key.Token, "GET", path, 200, "queued")
	releaseExec(t, g.db, "UPDATE gateway_consumers SET actions='{read}' WHERE lineage_id=$1", key.Key.LineageID)
	check(key.Token, "POST", path+":cancel", 403, "task_action_denied")
	releaseExec(t, g.db, "UPDATE gateway_consumers SET actions='{read,cancel}',targets='{mixed}' WHERE lineage_id=$1", key.Key.LineageID)
	check(key.Token, "GET", path, 404, "task_not_found")
	check(key.Token, "POST", path+":cancel", 404, "task_not_found")
	releaseExec(t, g.db, "UPDATE gateway_consumers SET targets='{direct}' WHERE lineage_id=$1", key.Key.LineageID)
	check(key.Token, "GET", path, 200, "queued")
	for range 3 {
		check(key.Token, "POST", path+":cancel", 200, "canceled")
		check(key.Token, "GET", path, 200, "canceled")
	}
}
