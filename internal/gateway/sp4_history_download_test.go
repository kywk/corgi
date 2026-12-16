package gateway

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/whippet/corgi/internal/artifact"
	"github.com/whippet/corgi/internal/modelmeter"
)

func TestSP4HistoryDownload(t *testing.T) {
	f := newSP4Fixture(t)
	scope := Scope{WorkspaceID: "team", ProjectID: f.child}
	// Publish a file-capable contract. Managed integration workers only return inline data.
	contract := aliasTestContract()
	contract.Version++
	contract.Semantics["artifact_media_types"] = json.RawMessage(`{"file":["application/octet-stream"]}`)
	contract.Retention = map[string]json.RawMessage{"mode": json.RawMessage(`"timed"`), "seconds": json.RawMessage("600")}
	settings := workbenchPublicationSettings{
		DirectAgentIDs: []string{"local"}, Groups: map[string]workbenchGroup{},
		Agents:  map[string]workbenchAgentPin{"local": {CompanyRevision: 1, AssignmentRevision: 1, Contract: &contract}},
		Aliases: []publicationBinding{{WorkbenchTarget{"agent", "local"}, "direct", "direct", contract}},
	}
	path := pw07PublicationPath(scope)
	draft := unpack[ReleaseDraft](t, f.base.releaseWant(201, "POST", path+"/drafts", policyTestAuthor, releaseBody(1, "publish", settings)))
	pw07Publish(t, f.base, draft, path, policyTestAuthor, policyTestReviewer)
	f.call(f.preview(1), 200)
	// The publication server predates the worker host approval. Retire its
	// background sweeper before handing execution to the approved Gateways.
	f.base.app.stop()
	f.base.app.background.Wait()
	worker := f.base.withResourceHosts(routeNodeDirect, []Scope{scope}, "worker")
	worker.config.PublicBaseURL = "https://example.invalid"
	worker.config.Artifacts = &ArtifactConfig{Backend: "local", LocalDir: t.TempDir(), InlineBytes: 1}
	worker.base = worker.start()
	token := registerRunWorker(t, worker, scope)
	snapshot := pa21Request(t, f.g, f.owner.Token, "/v1/projects/"+f.parent+"/subprojects/"+f.child, "", 200)
	task := f.call(f.send(snapshot, "file"), 200)
	ref := artifact.Ref{Task: regString(task, "taskId"), Artifact: "file"}
	g := worker.app
	claim, err := worker.exchange("POST", "/nodes/worker/claim", token, "", crObject{"request_id": "file-attempt", "task_id": ref.Task}, func(r *http.Request) { r.Header.Set(modelmeter.AccountingHeader, "1") })
	if err != nil || claim.code != 200 {
		t.Fatalf("claim: %d, %v", claim.code, err)
	}
	work := unpack[map[string]assignment](t, claim)["assignment"]
	// Both transfer Gateways must still accept the worker's resource policy.
	for _, app := range []*Gateway{f.g, f.second} {
		if err := app.evaluationTx(t.Context(), func(op *operation) error { return op.expire() }); err != nil {
			t.Fatal(err)
		}
	}
	worker.loadTaskResources("worker", token, work)
	if work.TaskID != ref.Task {
		t.Fatal("wrong assignment")
	}
	// Add a binary part through the artifact store during an actual worker lease.
	content := []byte("fixture file")
	prepared, err := g.prepareArtifact(t.Context(), g.db, ref, []artifact.Part{{Kind: "file", MediaType: "application/octet-stream", Body: content}})
	if err != nil {
		t.Fatal(err)
	}
	if err := g.evaluationTx(t.Context(), func(op *operation) error {
		return prepared.Attach(op.ctx, op.tx)
	}); err != nil {
		t.Fatal(err)
	}
	worker.finishPublished("worker", token, work, "succeeded", `{"result":"ok"}`)
	request := httptest.NewRequest("GET", "/v1/projects/"+f.child+"/agents/direct/http/tasks/"+ref.Task, nil)
	request.SetPathValue("project", f.child)
	request.Header.Set("Authorization", "Bearer "+f.owner.Token)
	var link string
	if err := g.DeliverArtifacts(request, "direct", ref.Task, func(results []artifact.Result) error {
		if len(results) != 2 {
			return artifact.ErrInvalid
		}
		for _, result := range results {
			if result.Ref == ref && len(result.Parts) == 1 {
				link = result.Parts[0].URL
			}
		}
		return nil
	}); err != nil || link == "" {
		t.Fatalf("missing signed file: %v", err)
	}
	download := func(want int) {
		t.Helper()
		r := httptest.NewRequest("GET", link, nil)
		r.Header.Set("Authorization", "Bearer "+f.owner.Token)
		w := httptest.NewRecorder()
		g.Handler().ServeHTTP(w, r)
		if w.Code != want || want == 200 && !bytes.Equal(w.Body.Bytes(), content) || want == 404 && w.Body.Len() != 0 {
			t.Fatalf("unexpected file response HTTP %d, bytes %d", w.Code, w.Body.Len())
		}
	}
	download(200)
	f.call(f.proposal("dual", "team", "dest", "out", true), 200)
	download(200)
	releaseExec(t, g.db, "UPDATE gateway_consumers SET actions='{invoke}' WHERE lineage_id=$1", f.owner.Key.LineageID)
	download(404)
	releaseExec(t, g.db, "UPDATE gateway_consumers SET actions='{read}' WHERE lineage_id=$1", f.owner.Key.LineageID)
	download(200)
	f.call(f.proposal("dual", "dest", "team", "back", true), 200)
	download(200)
	releaseExec(t, g.db, "UPDATE gateway_subproject_access SET denied=true WHERE project_id=$1", f.child)
	download(404)
}
