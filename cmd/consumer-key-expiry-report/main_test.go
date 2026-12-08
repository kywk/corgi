package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/whippet/corgi"
)

func TestPostgresLegacyKeyExpiryGA4(t *testing.T) {
	raw := os.Getenv("GATEWAY_TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("set GATEWAY_TEST_DATABASE_URL to an isolated PostgreSQL database")
	}
	data, err := os.ReadFile("../../contracts/fixtures/consumer-governance/http.json")
	if err != nil {
		t.Fatal(err)
	}
	var contract struct {
		Keys     []gateway.ProjectKey
		Settings struct {
			Days int `json:"legacy_expiry_backfill_days"`
		}
	}
	if json.Unmarshal(data, &contract) != nil {
		t.Fatal("could not decode the governance HTTP fixture")
	}
	var legacy gateway.ProjectKey
	for _, key := range contract.Keys {
		if key.ID == "key-legacy" {
			legacy = key
			break
		}
	}
	if legacy.ExpiresAt == nil || contract.Settings.Days < 1 {
		t.Fatal("missing legacy expiry fixture")
	}
	for _, tc := range []struct {
		name       string
		setting    string
		days       int
		deployment time.Time
		expires    time.Time
	}{
		{"default", "", contract.Settings.Days, legacy.CreatedAt, *legacy.ExpiresAt},
		{"configured", "45", 45, time.Date(2027, 3, 13, 12, 0, 0, 0, time.UTC), time.Date(2027, 4, 27, 12, 0, 0, 0, time.UTC)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			dsn, db := expiryTestDatabase(t, ctx, raw)
			connectionURL := func(days string) string {
				configured := *dsn
				params := configured.Query()
				if days != "" {
					params.Set("gateway.legacy_expiry_backfill_days", days)
				}
				configured.RawQuery = params.Encode()
				return configured.String()
			}
			migrate := func(days string) {
				t.Helper()
				app, err := gateway.Open(ctx, gateway.Config{
					DatabaseURL: connectionURL(days), EncryptionKey: make([]byte, 32),
					Identity: func(*http.Request) (gateway.Identity, error) {
						return gateway.Identity{Role: gateway.RolePlatformAdmin}, nil
					},
				})
				if err != nil {
					t.Fatal("could not migrate the expiry fixture")
				}
				app.Close()
			}
			exec := func(query string, args ...any) {
				t.Helper()
				if _, err := db.ExecContext(ctx, query, args...); err != nil {
					t.Fatal(err)
				}
			}
			migrate("")
			const removeMigration = `DELETE FROM gateway_schema_migrations WHERE version=48`
			exec(removeMigration)
			exec(`INSERT INTO gateway_projects(id,name,background,policy_version,limits,policy) VALUES
				('sample-project','Example','',1,'{}','{}'), ('other-project','Other Example','',1,'{}','{}')`)
			created := legacy.CreatedAt.Add(-24 * time.Hour).UTC()
			exec(`INSERT INTO gateway_keys(id,project_id,name,role,workspace_ids,token_hash,created_at,expires_at,revoked_at,lineage_id)
				SELECT id,project_id,id,role,'{}',convert_to(id,'UTF8'),$1,expires_at,revoked_at,id FROM (VALUES
					('key-legacy','sample-project','project',NULL::timestamptz,NULL::timestamptz),
					('key-admin','other-project','project_admin',NULL,NULL),
					('key-revoked','sample-project','project',NULL,CURRENT_TIMESTAMP),
					('key-dated','sample-project','project',CURRENT_TIMESTAMP + INTERVAL '1 day',NULL),
					('key-expired','sample-project','project',CURRENT_TIMESTAMP - INTERVAL '1 day',NULL)
				) AS fixture(id,project_id,role,expires_at,revoked_at)`, created)
			before := readExpiryState(t, ctx, db)
			var out bytes.Buffer
			if err := run(ctx, connectionURL(tc.setting), &tc.deployment, &out); err != nil {
				t.Fatal(err)
			}
			var report []keyExpiry
			decoder := json.NewDecoder(&out)
			decoder.DisallowUnknownFields()
			expected := []keyExpiry{
				{ProjectID: "other-project", KeyID: "key-admin", CreatedAt: created, PlannedExpiresAt: tc.expires},
				{ProjectID: "sample-project", KeyID: "key-legacy", CreatedAt: created, PlannedExpiresAt: tc.expires},
			}
			if decoder.Decode(&report) != nil || !reflect.DeepEqual(report, expected) {
				t.Fatal("preview fields, scope or planned expiry do not match")
			}
			if !reflect.DeepEqual(before, readExpiryState(t, ctx, db)) {
				t.Fatal("preview changed the database")
			}

			migrate(tc.setting)
			var deployedAt time.Time
			if err := db.QueryRowContext(ctx, `SELECT applied_at FROM gateway_schema_migrations WHERE version=48`).Scan(&deployedAt); err != nil {
				t.Fatal("migration 048 was not recorded")
			}
			after := readExpiryState(t, ctx, db)
			for _, key := range expected {
				got := after[key.KeyID]
				if got.count != 1 || got.auditedAt == nil || got.expiresAt == nil ||
					!got.auditedAt.Equal(deployedAt) || !got.expiresAt.Equal(deployedAt.Add(time.Duration(tc.days)*24*time.Hour)) {
					t.Fatalf("GA4: %s did not receive the deployment-based expiry and one audit record", key.KeyID)
				}
				before[key.KeyID] = got
			}
			if !reflect.DeepEqual(before, after) {
				t.Fatal("migration changed a revoked, already expiring or expired Key")
			}
			exec(removeMigration)
			migrate(strconv.Itoa(tc.days + 1))
			if !reflect.DeepEqual(after, readExpiryState(t, ctx, db)) {
				t.Fatal("migration 048 replay changed Key expiries or audit records")
			}
			out.Reset()
			if err := run(ctx, connectionURL(tc.setting), nil, &out); err != nil || out.String() != "[]\n" {
				t.Fatal("post-upgrade preview still contains eligible Keys")
			}
		})
	}
}

func expiryTestDatabase(t *testing.T, ctx context.Context, raw string) (*url.URL, *sql.DB) {
	t.Helper()
	dsn, err := url.Parse(raw)
	if err != nil || (dsn.Scheme != "postgres" && dsn.Scheme != "postgresql") {
		t.Fatal("invalid test database URL")
	}
	admin, err := sql.Open("postgres", raw)
	if err != nil {
		t.Fatal("could not configure the test database")
	}
	t.Cleanup(func() { admin.Close() })
	schema := fmt.Sprintf("corgi_key_expiry_%d", time.Now().UnixNano())
	if _, err := admin.ExecContext(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal("could not create the test schema")
	}
	t.Cleanup(func() {
		if _, err := admin.Exec("DROP SCHEMA " + schema + " CASCADE"); err != nil {
			t.Error("could not remove the test schema")
		}
	})
	params := dsn.Query()
	params.Set("search_path", schema)
	params.Set("timezone", "America/New_York")
	params.Del("gateway.legacy_expiry_backfill_days")
	dsn.RawQuery = params.Encode()
	db, err := sql.Open("postgres", dsn.String())
	if err != nil {
		t.Fatal("could not configure the test schema")
	}
	t.Cleanup(func() { db.Close() })
	return dsn, db
}

type expiryState struct {
	expiresAt, auditedAt *time.Time
	count                int
}

func readExpiryState(t *testing.T, ctx context.Context, db *sql.DB) map[string]expiryState {
	t.Helper()
	rows, err := db.QueryContext(ctx, `SELECT k.id,k.expires_at,min(a.at),count(a.id)
		FROM gateway_keys k LEFT JOIN gateway_audit a ON a.credential_id=k.id AND a.project_id=k.project_id
		AND a.reason_code='expiry_backfilled' GROUP BY k.id,k.expires_at`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	state := map[string]expiryState{}
	for rows.Next() {
		var id string
		var row expiryState
		if err := rows.Scan(&id, &row.expiresAt, &row.auditedAt, &row.count); err != nil {
			t.Fatal(err)
		}
		state[id] = row
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return state
}
