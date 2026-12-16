package gateway

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/whippet/corgi/internal/artifact"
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
	registerRunWorker(t, f.base, scope)
	snapshot := pa21Request(t, f.g, f.owner.Token, "/v1/projects/"+f.parent+"/subprojects/"+f.child, "", 200)
	task := f.call(f.send(snapshot, "file"), 200)
	ref := artifact.Ref{Task: regString(task, "taskId"), Artifact: "file"}
	cfg := f.base.config
	cfg.PublicBaseURL = "https://example.invalid"
	cfg.Artifacts = &ArtifactConfig{Backend: "local", LocalDir: t.TempDir(), InlineBytes: 1}
	g := openEnterprise(t, cfg, AdminConfig{})
	// Stage the external object outside the transaction, then attach it with the terminal transition.
	releaseExec(t, g.db, "UPDATE gateway_tasks SET status='running' WHERE id=$1", ref.Task)
	content := []byte("fixture file")
	prepared, err := g.prepareArtifact(t.Context(), g.db, ref, []artifact.Part{{Kind: "file", MediaType: "application/octet-stream", Body: content}})
	if err != nil {
		t.Fatal(err)
	}
	if err := g.evaluationTx(t.Context(), func(op *operation) error {
		if err := prepared.Attach(op.ctx, op.tx); err != nil {
			return err
		}
		_, err := op.exec("UPDATE gateway_tasks SET status='succeeded' WHERE id=$1", ref.Task)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest("GET", "/v1/projects/"+f.child+"/agents/direct/http/tasks/"+ref.Task, nil)
	request.SetPathValue("project", f.child)
	request.Header.Set("Authorization", "Bearer "+f.owner.Token)
	var link string
	if err := g.DeliverArtifacts(request, "direct", ref.Task, func(results []artifact.Result) error {
		if len(results) != 1 || len(results[0].Parts) != 1 {
			return artifact.ErrInvalid
		}
		link = results[0].Parts[0].URL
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
