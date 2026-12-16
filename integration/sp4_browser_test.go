package integration

import (
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
)

// Run separately with CORGI_SUBPROJECT_BROWSER=chromium and webkit.
func TestSubprojectBrowserTransfers(t *testing.T) {
	python := os.Getenv("GATEWAY_TEST_BROWSER_PYTHON")
	if python == "" {
		t.Skip("set GATEWAY_TEST_BROWSER_PYTHON with Playwright and build ui/admin")
	}
	for _, width := range []int{1440, 390} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			f := newSPExecutionFixture(t)
			sp4Target(t, f)
			p := f.create(t, "ac14-browser")
			f.enable(t, p, "writer")
			active := func() availabilityAgent {
				return f.state(t, p, "PARTIALLY_AVAILABLE", 1, 1, "writer", "reviewer")["writer"]
			}
			initial := active()
			original := f.proposal(t, p, "writer", "writer", true)
			// Cross-person acceptance must resolve the original requester in the same directory.
			paired, closePair := reviewDirectoryRole(t, f.h.cfg, "", "superadmin", f.hosts...)
			defer closePair()
			run := func(ws, phase string) {
				t.Helper()
				t.Log(phase, ws)
				cfg := object{"width": width, "project": f.parent.id, "child": p.id, "target": otherWorkspace, "ws": ws}
				if phase == "configure" {
					local := p
					local.workspace = ws
					writer := f.proposal(t, local, "writer", "writer", true)
					if ws == workspace && writer["publicationRevision"].(int64) <= original["publicationRevision"].(int64) {
						t.Fatal("expected a fresh publication on return")
					}
					cfg["writer"] = writer
				}
				role := "workspace admin"
				if phase == "reader" {
					role = "business manager"
				}
				if phase == "return" {
					ws, role = "", "superadmin"
				}
				var actor api
				switch phase {
				case "request-accept":
					actor = sp4NamedAdmin(t, paired("reviewer"), paired("third"), workspace)
				case "accept":
					actor = sp4NamedAdmin(t, paired("reviewer"), paired("second"), otherWorkspace)
				default:
					login, closeDirectory := reviewDirectoryRole(t, f.h.cfg, ws, role, f.hosts...)
					defer closeDirectory()
					actor = login("reviewer")
					if phase == "return" {
						actor = sp4NamedAdmin(t, actor, login("second"), workspace, otherWorkspace)
					}
				}
				if phase == "revoke" {
					grant := sp4DirectoryGrant(t, actor)
					actor.client.Transport = sp4RevokeOnAccept{actor.client.Transport, f.h.admin, grant}
				}
				session := registrationBrowserSession(t, actor, "/v1/admin/session")
				runSubprojectScript(t, python, "sp4.py", session, cfg)(phase)
			}
			run(workspace, "reader")
			run(workspace, "request-reject")
			run(otherWorkspace, "reject")
			expect(t, "reject preserves binding", active().BindingID, initial.BindingID)
			f.renewProvider()
			run(workspace, "cancel")
			expect(t, "cancel preserves binding", active().BindingID, initial.BindingID)
			run(workspace, "request-accept")
			run(otherWorkspace, "revoke")
			expect(t, "lost authority preserves binding", active().BindingID, initial.BindingID)
			run(otherWorkspace, "accept")
			run(workspace, "denied")
			for _, ws := range []string{otherWorkspace, workspace} {
				if ws == workspace {
					run(otherWorkspace, "return")
				}
				f.state(t, p, "PENDING_CONFIGURATION", 0, 0, "writer", "reviewer")
				// Keep the test provider online across the separate browser sessions.
				f.renewProvider()
				sp4Publish(t, f, p, ws)
				run(ws, "configure")
				pin := active()
				if pin.BindingID == initial.BindingID {
					t.Fatal("old binding revived")
				}
			}
		})
	}
}

func sp4DirectoryGrant(t *testing.T, actor api) string {
	t.Helper()
	view := readJSON[struct{ Assignments []struct{ ID string } }](t, actor.want(t, 200, "GET", "/v1/admin/session", nil))
	expect(t, "isolated group assignment", len(view.Assignments), 1)
	return view.Assignments[0].ID
}

// Only the setup account keeps its directory-wide role. The browser uses
// the second account with only the selected named Workspace assignments.
func sp4NamedAdmin(t *testing.T, setup, actor api, scopes ...string) api {
	t.Helper()
	group := sp4DirectoryGrant(t, actor)
	view := readJSON[struct{ Actor struct{ ID string } }](t, actor.want(t, 200, "GET", "/v1/admin/session", nil))
	for _, ws := range scopes {
		setup.want(t, 201, "PUT", "/v1/admin/role-assignments/sp4-"+view.Actor.ID+"-"+ws, object{"actor_id": view.Actor.ID, "role": "workspace admin", "scope": object{"workspace_id": ws}, "reason": "dual workspace review"})
	}
	setup.want(t, 204, "PUT", "/v1/admin/actors/"+view.Actor.ID+"/role-assignments/"+group+"/revocation", object{"revoked": true, "reason": "workspace roles only"})
	return actor
}

type sp4RevokeOnAccept struct {
	http.RoundTripper
	admin api
	grant string
}

func (tr sp4RevokeOnAccept) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/accept") {
		result, err := tr.admin.request(r.Context(), "POST", "/v1/admin/role-assignments/"+tr.grant+"/revoke", object{"reason": "review authority withdrawn"})
		if err != nil || result.status != 204 {
			return nil, fmt.Errorf("revoke before acceptance: HTTP %d (%v)", result.status, err)
		}
	}
	return tr.RoundTripper.RoundTrip(r)
}
