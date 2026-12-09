package gateway

import (
	"database/sql"
	"testing"
)

// seedScope creates a Workspace and a Project directly in the database for
// fixtures that need a scope without going through the admin API.
func seedScope(t testing.TB, db *sql.DB, workspaceID, projectID string) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO gateway_workspaces (id,name) VALUES ($1,$1) ON CONFLICT DO NOTHING`, workspaceID); err != nil {
		t.Fatal(err)
	}
	if projectID == "" {
		return
	}
	if _, err := db.Exec(`INSERT INTO gateway_projects (workspace_id,id,name,background,policy_version,limits,policy)
		VALUES ($1,$2,$2,'',1,'{}','{}') ON CONFLICT DO NOTHING`, workspaceID, projectID); err != nil {
		t.Fatal(err)
	}
}
