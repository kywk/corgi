package gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestPostgresAvailabilityBrowser(t *testing.T) {
	python := os.Getenv("GATEWAY_TEST_BROWSER_PYTHON")
	if python == "" {
		t.Skip("set GATEWAY_TEST_BROWSER_PYTHON")
	}
	if os.Getenv("GATEWAY_TEST_DATABASE_URL") == "" {
		t.Fatal("AT-34 requires an isolated test database")
	}
	if _, err := os.Stat("../../ui/admin/dist/index.html"); err != nil {
		t.Fatal("build the admin UI before running AT-34")
	}
	for _, engine := range []string{"chromium", "webkit"} {
		for _, width := range []string{"1440", "390"} {
			t.Run(engine+"/"+width, func(t *testing.T) {
				runAvailabilityBrowser(t, python, engine, width)
			})
		}
	}
}

func runAvailabilityBrowser(t *testing.T, python, engine, width string) {
	f, _, a, b := invocationFixture(t)
	c := pa13Project(t, f, "team", "third")
	f.project("outside", basicPolicy(), basicPolicy())
	pa13Project(t, f, "outside", "private-project")
	for slug, name := range map[string]string{"work": "專案A", "other": "專案B", "third": "專案C"} {
		releaseExec(t, f.app.db, "UPDATE gateway_projects SET name=$1 WHERE workspace_id='team' AND slug=$2", name, slug)
	}
	mux := http.NewServeMux()
	server := httptest.NewUnstartedServer(mux)
	origin := "http://" + server.Listener.Addr().String()
	app, _ := openTestLDAP(t, f.config, AdminConfig{}, origin)
	roles := map[string]string{
		"author":   workbenchWorkspaceAdmin,
		"reviewer": workbenchWorkspaceAdmin,
		"manager":  workbenchWorkspaceManager,
		"reader":   workbenchBusinessManager,
		"mixed":    workbenchBusinessManager,
	}

	password, err := randomID("browser-")
	if err != nil {
		t.Fatal(err)
	}
	app.ldap.authenticate = func(_ context.Context, user, pass string) (ldapIdentity, error) {
		if roles[user] == "" || pass != password {
			return ldapIdentity{}, errUnauthenticated
		}
		return ldapIdentity{subject: user, groups: []string{user}, issued: time.Now().UTC()}, nil
	}
	grants := map[string][]RoleAssignment{}
	for user, role := range roles {
		grants[user] = []RoleAssignment{{Role: role, Scope: Scope{WorkspaceID: "team"}}}
	}
	grants["mixed"] = append(grants["mixed"],
		RoleAssignment{Role: workbenchAudit, Scope: Scope{WorkspaceID: "team"}},
		RoleAssignment{Role: workbenchWorkspaceAdmin, Scope: Scope{WorkspaceID: "outside"}},
	)
	seedGroupAssignments(t, app, grants)
	mux.Handle("/v1/", app)
	mux.Handle("/", http.FileServer(http.Dir("../../ui/admin/dist")))
	server.Start()
	t.Cleanup(server.Close)
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, python, "-I", "-B", "../../ui/scripts/availability_live.py", engine, width, server.URL+"/", a.ProjectID, b.ProjectID, c)
	cmd.Stdin = strings.NewReader(password)
	cmd.Env = append(os.Environ(), "GATEWAY_TEST_DATABASE_URL=")
	output, err := cmd.CombinedOutput()
	t.Logf("%s", output)
	if err != nil {
		t.Fatal(err)
	}
}
