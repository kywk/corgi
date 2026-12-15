package gateway

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func pa13Project(t *testing.T, f fixture, w, slug string) string {
	t.Helper()
	p := unpack[Project](t, f.releaseWant(201, "POST", "/admin/workspaces/"+w+"/projects", policyTestAuthor, map[string]any{"name": slug, "slug": slug, "policy": basicPolicy(), "limits": basicPolicy()}))
	if !strings.HasPrefix(p.ID, "prj_") || len(p.ID) != 40 {
		t.Fatalf("invalid ID %q", p.ID)
	}
	return p.ID
}

func TestPostgresPA13Slug(t *testing.T) {
	f := newPostgresFixture(t).withReleaseAdmin(releaseTestAdmin(map[string][]RoleAssignment{policyTestAuthor: superadmin}))
	f.project("team", basicPolicy(), basicPolicy())
	f.project("other", basicPolicy(), basicPolicy())
	id := pa13Project(t, f, "team", "alpha")
	other := pa13Project(t, f, "other", "alpha")
	if other == id {
		t.Fatal("reused ID")
	}
	const base = "/admin/workspaces/team/projects"
	for _, slug := range []string{"aa", "ABc", "a--b", "-abc", "abc-", id, " abc", strings.Repeat("x", 64)} {
		f.releaseWant(400, "POST", base, policyTestAuthor, map[string]string{"name": "invalid", "slug": slug})
	}
	f.releaseWant(400, "POST", base, policyTestAuthor, map[string]string{"name": "invalid", "id": id})
	f.releaseWant(409, "POST", base, policyTestAuthor, map[string]string{"name": "duplicate", "slug": "alpha"})
	f.releaseWant(404, "GET", base+"/alpha", policyTestAuthor, nil)
	resolve := func(workspace, ref, want string) {
		t.Helper()
		err := f.app.evaluationTx(t.Context(), func(op *operation) error {
			p, err := op.resolveProjectRef(workspace, ref)
			if want == "" && err == errNotFound {
				return nil
			}
			if err == nil && (p.ID != want || p.WorkspaceID != workspace || want == "") {
				t.Fatalf("%s/%s resolved to %s", workspace, ref, p.ID)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	resolve("team", id, id)
	resolve("team", "alpha", id)
	resolve("other", "alpha", other)
	resolve("team", other, "")
	pa13Project(t, f, "team", "taken")
	f.releaseWant(409, "PATCH", base+"/"+id, policyTestAuthor, map[string]string{"slug": "taken", "name": "uncommitted"})
	f.releaseWant(400, "PATCH", base+"/"+id, policyTestAuthor, map[string]string{"id": other})
	f.releaseWant(400, "PATCH", base+"/"+id, policyTestAuthor, map[string]string{"slug": "BAD"})
	f.want(403, "PATCH", base+"/"+id, testAdmin, "", map[string]string{"slug": "bravo"})
	updated := unpack[Project](t, f.releaseWant(200, "PATCH", base+"/"+id, policyTestAuthor, map[string]string{"slug": "bravo"}))
	if updated.Name != "alpha" || updated.Slug == nil || *updated.Slug != "bravo" {
		t.Fatal(updated)
	}
	resolve("team", "alpha", "")
	resolve("team", "bravo", id)
	resolve("other", "alpha", other)
	clear := unpack[Project](t, f.releaseWant(200, "PATCH", base+"/"+id, policyTestAuthor, map[string]any{"slug": nil}))
	if clear.Slug != nil || clear.Revision != updated.Revision+1 {
		t.Fatal(clear)
	}
	resolve("team", "bravo", "")
	resolve("team", id, id)
}

func TestPostgresPA13RevisionRaceAndRollback(t *testing.T) {
	f := newPostgresFixture(t).withReleaseAdmin(releaseTestAdmin(map[string][]RoleAssignment{policyTestAuthor: superadmin, policyTestReviewer: superadmin}))
	f.project("team", basicPolicy(), basicPolicy())
	a, b := pa13Project(t, f, "team", "alpha"), pa13Project(t, f, "team", "bravo")
	path := func(id string) string { return "/admin/workspaces/team/projects/" + id + "/availability" }
	get := func(id string) availabilityState {
		return unpack[availabilityState](t, f.releaseWant(200, "GET", path(id), policyTestAuthor, nil))
	}
	before := get(a)
	change := map[string]any{"enabled": false, "revision": before.Revision}
	// Fail the audit INSERT after the handler has updated both rows.
	raw, _ := json.Marshal(change)
	req := httptest.NewRequest("PUT", "/v1"+path(a), bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	releaseTestActor(policyTestAuthor)(req)
	req.SetPathValue("workspace_id", "team")
	req.SetPathValue("project_id", a)
	handled := false
	_, err := f.app.execute(req, workbenchProjectWrite, "project.availability.update", func(op *operation) (reply, error) {
		out, err := projectAvailability(op)
		handled = err == nil
		op.event.Reason = "\x00"
		return out, err
	})
	if !handled || err == nil || !reflect.DeepEqual(get(a), before) {
		t.Fatalf("audit failure did not roll back: %v", err)
	}
	type result struct {
		out wireResponse
		err error
		id  string
	}
	start := make(chan struct{})
	done := make(chan result, 2)
	for id, actor := range map[string]string{a: policyTestAuthor, b: policyTestReviewer} {
		go func() {
			<-start
			out, err := f.exchange("PUT", path(id), "", "", change, releaseTestActor(actor))
			done <- result{out, err, id}
		}()
	}
	close(start)
	first, second := <-done, <-done
	if first.out.code == 409 {
		first, second = second, first
	}
	if first.err != nil || second.err != nil || first.out.code != 200 || second.out.code != 409 {
		t.Fatalf("writes: %d %v, %d %v", first.out.code, first.err, second.out.code, second.err)
	}
	winner, loser := get(first.id), get(second.id)
	if winner.Enabled || !loser.Enabled || winner.Revision != before.Revision+1 || winner.Revision != loser.Revision {
		t.Fatalf("race: %+v %+v", winner, loser)
	}
}
