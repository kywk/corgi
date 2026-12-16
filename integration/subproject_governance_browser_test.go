package integration

import (
	"database/sql"
	"fmt"
	"net/http"
	"os"
	"testing"
)

// AC12. Run once per CORGI_SUBPROJECT_BROWSER (chromium, webkit) with a built
// admin bundle and GATEWAY_TEST_BROWSER_PYTHON pointing to Playwright.
func TestSubprojectBrowserGovernance(t *testing.T) {
	python := os.Getenv("GATEWAY_TEST_BROWSER_PYTHON")
	if python == "" {
		t.Skip("set GATEWAY_TEST_BROWSER_PYTHON with Playwright and build ui/admin")
	}
	for _, width := range []int{1440, 390} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			f := newSPExecutionFixture(t)
			first := f.create(t, "ac12-first")
			second := f.create(t, "ac12-second")
			f.prepare(t, first, "writer")
			f.prepare(t, second, "writer")
			f.renew(t)

			login, closeAdmin := reviewDirectory(t, f.h.cfg, workspace, f.hosts...)
			defer closeAdmin()
			reader, closeReader := reviewDirectoryRole(t, f.h.cfg, workspace, "business manager", f.hosts...)
			defer closeReader()
			path := projectPath(workspace, f.parent.id) + "/subprojects"
			run := func(actor api, phase string) {
				t.Helper()
				session := registrationBrowserSession(t, actor, path)
				runSubprojectScript(t, python, "subproject_governance.py", session, object{
					"width": width, "project": f.parent.id, "client": spSource, "other": "ac_audit",
					"first": first.id, "second": second.id,
					"writers": map[string]object{
						first.id:  f.proposal(t, first, "writer", "writer", true),
						second.id: f.proposal(t, second, "writer", "writer", true),
					},
				})(phase)
			}
			limited := reader("second")
			session := readJSON[struct{ Actor struct{ ID string } }](t, limited.want(t, 200, "GET", "/v1/admin/session", nil))
			f.mutate(t, `INSERT INTO gateway_admin_grant_revocations(actor_id,permission,workspace_id,project_id)
				VALUES ($1,'settings.read',$2,$3)`, session.Actor.ID, workspace, second.id)
			run(limited, "reader")
			run(login("reviewer"), "admin")
			actor := login("reviewer")
			identity := readJSON[struct{ Actor struct{ ID string } }](t, actor.want(t, 200, "GET", "/v1/admin/session", nil))
			actor.client.Transport = spRevokeBeforeRename{actor.client.Transport, f.db, projectPath(workspace, second.id) + "/subproject", identity.Actor.ID}
			run(actor, "revoked")
			detail := readJSON[object](t, f.caller.want(t, 200, "GET", spDetail(second), nil))
			expect(t, "revoked rename left child unchanged", detail["name"], "並行更名")
		})
	}
}

// Revoke the isolated directory grant after the user submits the form but
// before the real Gateway authorizes it. No response is synthesized.
type spRevokeBeforeRename struct {
	http.RoundTripper
	db    *sql.DB
	path  string
	actor string
}

func (tr spRevokeBeforeRename) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method == http.MethodPatch && r.URL.Path == tr.path {
		res, err := tr.db.ExecContext(r.Context(), `UPDATE gateway_role_assignments SET revoked_at=now(),revision=revision+1
			WHERE workspace_id=$1 AND group_id='reviewers' AND role='workspace admin' AND revoked_at IS NULL
 AND issuer=(SELECT issuer FROM gateway_admin_actors WHERE id=$2)`, workspace, tr.actor)
		if err != nil {
			return nil, err
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return nil, fmt.Errorf("expected one active directory grant, got %d (%v)", n, err)
		}
	}
	return tr.RoundTripper.RoundTrip(r)
}
