package gateway

import (
	"context"
	"database/sql"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/testdb"
)

func TestOpenChecksFlywayVersion(t *testing.T) {
	dsn := testdb.New(t)
	open := func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		app, err := Open(ctx, Config{DatabaseURL: dsn, BootstrapToken: testAdmin, EncryptionKey: make([]byte, 32)})
		if err == nil {
			app.Close()
		}
		return err
	}
	if err := open(); err != nil {
		t.Fatalf("migrated database refused: %v", err)
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`UPDATE flyway_schema_history SET version='99' WHERE version IS NOT NULL`); err != nil {
		t.Fatal(err)
	}
	if err := open(); err == nil || !strings.Contains(err.Error(), "99") || !strings.Contains(err.Error(), "expected Flyway version") {
		t.Fatalf("mismatched version was accepted or unclear: %v", err)
	}
	// Hide the application schema from this connection without running DDL.
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", "pg_catalog")
	u.RawQuery = q.Encode()
	dsn = u.String()
	if err := open(); err == nil || !strings.Contains(err.Error(), "flyway_schema_history") {
		t.Fatalf("database without Flyway history was accepted: %v", err)
	}
}
