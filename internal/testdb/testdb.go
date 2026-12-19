// Package testdb gives PostgreSQL tests an isolated database cloned from a
// Flyway-built template. The template is named after the migration contents,
// built once under an advisory lock, and never touched again.
package testdb

import (
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"
	schema "github.com/whippet/corgi/db"
)

const (
	// envTemplate names an existing, already Flyway-migrated database to clone
	// instead of building a template (used where compose's flyway service ran).
	envTemplate = "GATEWAY_TEST_TEMPLATE_DATABASE"
	envURL      = "GATEWAY_TEST_DATABASE_URL"
	lockKey     = 7430911 // serializes template builds and clones across test processes
)

// New returns the URL of a fresh database whose schema was applied by Flyway.
// It skips the test when GATEWAY_TEST_DATABASE_URL is unset and drops the
// database when the test ends. The base URL needs CREATEDB.
func New(t testing.TB) string {
	t.Helper()
	raw := os.Getenv(envURL)
	if raw == "" {
		t.Skip("set GATEWAY_TEST_DATABASE_URL to a PostgreSQL test database (needs CREATEDB)")
	}
	base, err := url.Parse(raw)
	if err != nil || (base.Scheme != "postgres" && base.Scheme != "postgresql") {
		t.Fatalf("%s must be a PostgreSQL URL", envURL)
	}
	hash, err := schema.Hash()
	if err != nil {
		t.Fatal(err)
	}
	adminURL, template := raw, "corgi_tpl_"+hash
	if existing := os.Getenv(envTemplate); existing != "" {
		// The template must not be the database this connection is using.
		adminURL, template = withDatabase(base, "postgres"), existing
	}
	admin, err := sql.Open("pgx", adminURL)
	if err != nil {
		t.Fatal(err)
	}
	admin.SetMaxOpenConns(1)
	// One connection holds the session advisory lock for the whole call.
	if _, err := admin.Exec(`SELECT pg_advisory_lock($1)`, lockKey); err != nil {
		admin.Close()
		t.Fatal(err)
	}
	name, err := clone(admin, base, template)
	admin.Exec(`SELECT pg_advisory_unlock($1)`, lockKey)
	admin.Close()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db, err := sql.Open("pgx", adminURL)
		if err != nil {
			t.Error(err)
			return
		}
		defer db.Close()
		if _, err := db.Exec(`DROP DATABASE IF EXISTS "` + name + `" WITH (FORCE)`); err != nil {
			t.Error(err)
		}
	})
	return withDatabase(base, name)
}

func clone(admin *sql.DB, base *url.URL, template string) (string, error) {
	var exists bool
	if err := admin.QueryRow(`SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname=$1)`, template).Scan(&exists); err != nil {
		return "", err
	}
	if !exists && os.Getenv(envTemplate) != "" {
		return "", fmt.Errorf("%s=%s does not exist", envTemplate, template)
	}
	if !exists {
		build := template + "_build"
		if _, err := admin.Exec(`DROP DATABASE IF EXISTS "` + build + `" WITH (FORCE)`); err != nil {
			return "", err
		}
		if _, err := admin.Exec(`CREATE DATABASE "` + build + `"`); err != nil {
			return "", err
		}
		if err := flyway(withDatabase(base, build)); err != nil {
			admin.Exec(`DROP DATABASE IF EXISTS "` + build + `" WITH (FORCE)`)
			return "", err
		}
		if _, err := admin.Exec(`ALTER DATABASE "` + build + `" RENAME TO "` + template + `"`); err != nil {
			return "", err
		}
	}
	var random string
	if err := admin.QueryRow(`SELECT 'corgi_test_' || substr(md5(random()::text || clock_timestamp()::text), 1, 16)`).Scan(&random); err != nil {
		return "", err
	}
	if _, err := admin.Exec(`CREATE DATABASE "` + random + `" TEMPLATE "` + template + `"`); err != nil {
		return "", err
	}
	return random, nil
}

func withDatabase(base *url.URL, name string) string {
	u := *base
	u.Path = "/" + name
	return u.String()
}

// flyway applies db/migrations to the database at dsn with scripts/flyway.sh.
func flyway(dsn string) error {
	u, err := url.Parse(dsn)
	if err != nil {
		return err
	}
	password, _ := u.User.Password()
	jdbc := fmt.Sprintf("jdbc:postgresql://%s%s", u.Host, u.Path)
	if sslmode := u.Query().Get("sslmode"); sslmode != "" {
		jdbc += "?sslmode=" + sslmode
	}
	root, err := repoRoot()
	if err != nil {
		return err
	}
	cmd := exec.Command(filepath.Join(root, "scripts", "flyway.sh"), "migrate", "validate")
	cmd.Env = append(os.Environ(), "FLYWAY_URL="+jdbc, "FLYWAY_USER="+u.User.Username(), "FLYWAY_PASSWORD="+password)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("flyway migrate/validate failed: %v\n%s", err, redact(string(out), password))
	}
	return nil
}

func redact(s, secret string) string {
	if secret == "" {
		return s
	}
	return strings.ReplaceAll(s, secret, "***")
}

func repoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("go.mod not found above the test directory")
		}
		dir = parent
	}
}
