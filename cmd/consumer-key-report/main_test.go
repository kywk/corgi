package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"reflect"
	"testing"
	"time"
)

func TestPostgresConsumerKeyReport(t *testing.T) {
	dsn := os.Getenv("GATEWAY_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set GATEWAY_TEST_DATABASE_URL to an isolated PostgreSQL database")
	}
	dsnURL, err := url.Parse(dsn)
	if err != nil {
		t.Fatal("invalid test database URL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal("could not configure test database")
	}
	defer db.Close()
	schema := fmt.Sprintf("consumer_key_report_%d", time.Now().UnixNano())
	if _, err := db.ExecContext(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := db.Exec("DROP SCHEMA " + schema + " CASCADE"); err != nil {
			t.Error(err)
		}
	}()
	params := dsnURL.Query()
	params.Set("search_path", schema)
	dsnURL.RawQuery = params.Encode()
	scoped, err := sql.Open("postgres", dsnURL.String())
	if err != nil {
		t.Fatal("could not configure test schema")
	}
	defer scoped.Close()
	if _, err := scoped.ExecContext(ctx, `CREATE TABLE gateway_keys
		(id text PRIMARY KEY, project_id text, purpose text, expires_at timestamptz, revoked_at timestamptz);
		INSERT INTO gateway_keys VALUES
			('key-b','sample','consumer',now()+interval '1 day',NULL),
			('key-a','sample','consumer',NULL,NULL),
			('key-revoked','sample','consumer',NULL,now()),
			('key-expired','sample','consumer',now()-interval '1 day',NULL),
			('key-single','single','consumer',NULL,NULL),
			('key-admin','single','project_admin',NULL,NULL)`); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run(ctx, dsnURL.String(), &out); err != nil {
		t.Fatal(err)
	}
	var report []projectKeys
	decoder := json.NewDecoder(&out)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&report); err != nil {
		t.Fatal(err)
	}
	want := []projectKeys{{ProjectID: "sample", ActiveKeyCount: 2, KeyIDs: []string{"key-a", "key-b"}}}
	if !reflect.DeepEqual(report, want) {
		t.Fatalf("report mismatch: %#v", report)
	}
}
