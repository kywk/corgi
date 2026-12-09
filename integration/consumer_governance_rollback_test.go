package integration

import (
	"context"
	"database/sql"
	_ "embed"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/whippet/corgi"
)

//go:embed consumer-governance-suspended-keys.sql
var suspendedKeysQuery string

func TestGA19ConsumerGovernanceRollback(t *testing.T) {
	if os.Getenv("CORGI_GOVERNANCE_ROLLBACK") != "1" {
		t.Skip("run integration/pw10.sh governance-rollback with isolated PostgreSQL")
	}
	db, err := sql.Open("postgres", pw10Database)
	if err != nil {
		t.Fatal("open rollback fixture database")
	}
	t.Cleanup(func() { db.Close() })
	var fresh bool
	if err := db.QueryRow(`SELECT NOT EXISTS (SELECT 1 FROM pg_catalog.pg_tables WHERE schemaname='public')`).Scan(&fresh); err != nil || !fresh {
		t.Fatal("rollback rehearsal requires a fresh database")
	}

	fixture := loadPTFixture(t)
	sample := fixture.Tenants[0]
	sample.Project, sample.Agent, sample.Pool = "sample-project", "sample-agent", "sample-pool"
	var owner, peer ptTenant
	var legacyID, candidateID string
	var candidateRequest ptTaskRequest
	var backfilledExpiry time.Time
	var migrations []int64
	if !t.Run("before_G1", func(t *testing.T) {
		h, process := startPW10Gateway(t, "legacy")
		defer process.stop(t)
		if slices.Contains(pw10MigrationVersions(t, db), 45) {
			t.Fatal("rollback baseline already contains the G1 lineage migration")
		}
		legacyFixture := fixture
		legacyFixture.preLineageKeys = true
		owner = legacyFixture.provision(t, h, sample, gateway.AgentPricing{Kind: "free"})
		peer = owner
		peer.issueKey(t, h.admin, legacyFixture)
		request := owner.newRequest(fixture, "before-governance")
		legacyID = owner.submit(t, request)
		expect(t, "legacy reads by Project and user", peer.task(t, legacyID).ID, legacyID)
		expect(t, "legacy idempotency by Project", peer.submit(t, request), legacyID)
		if _, err := db.Exec(`UPDATE gateway_keys SET expires_at=NULL WHERE id=$1`, owner.keyID); err != nil {
			t.Fatal("prepare Key without expiry for migration 048")
		}
	}) {
		return
	}

	if !t.Run("governance_candidate", func(t *testing.T) {
		h, process := startPW10Gateway(t, "candidate")
		defer process.stop(t)
		migrations = pw10MigrationVersions(t, db)
		for _, version := range []int64{45, 48, 53} {
			if !slices.Contains(migrations, version) {
				t.Fatalf("governance migration %03d was not applied", version)
			}
		}
		owner, peer = pw10At(h.admin, owner), pw10At(h.admin, peer)
		expect(t, "old client reads a legacy task", owner.task(t, legacyID).ID, legacyID)
		candidateRequest = owner.newRequest(fixture, "on-governance")
		candidateID = owner.submit(t, candidateRequest)
		expect(t, "old client reads its new task", owner.task(t, candidateID).ID, candidateID)
		ptError(t, peer.consumer, 404, "not_found", "GET", "/v1/tasks/"+candidateID, nil)
		if err := db.QueryRow(`SELECT expires_at FROM gateway_keys WHERE id=$1`, owner.keyID).Scan(&backfilledExpiry); err != nil || backfilledExpiry.IsZero() {
			t.Fatal("migration 048 did not backfill the legacy Key expiry")
		}

		h.admin.want(t, 200, "POST", peer.projectPath()+"/keys/"+peer.keyID+"/suspend", object{"reason": "Rollback inventory fixture"})
		ptError(t, peer.consumer, 401, "credential_suspended", "GET", "/v1/tasks/"+candidateID, nil)
		checkRollbackSuspendedKey(t, db, peer)
	}) {
		return
	}

	t.Run("after_G1_rollback", func(t *testing.T) {
		h, process := startPW10Gateway(t, "legacy")
		defer process.stop(t)
		if !slices.Equal(pw10MigrationVersions(t, db), migrations) {
			t.Fatal("starting the legacy Gateway changed the migration ledger")
		}
		owner, peer = pw10At(h.admin, owner), pw10At(h.admin, peer)
		expect(t, "same Project and user can read across Key lineages again", peer.task(t, candidateID).ID, candidateID)
		expect(t, "Project idempotency is restored", peer.submit(t, candidateRequest), candidateID)
		otherUser := peer.consumer
		otherUser.user = "sample-other-user"
		ptError(t, otherUser, 404, "not_found", "GET", "/v1/tasks/"+candidateID, nil)
		resumed := peer.submit(t, peer.newRequest(fixture, "after-governance"))
		expect(t, "old client submits and reads after rollback", owner.task(t, resumed).ID, resumed)

		var expiry time.Time
		if err := db.QueryRow(`SELECT expires_at FROM gateway_keys WHERE id=$1`, owner.keyID).Scan(&expiry); err != nil || !expiry.Equal(backfilledExpiry) {
			t.Fatal("rollback did not retain the backfilled expiry")
		}
		fixtureExpireKey(t, db, owner.keyID)
		ptError(t, owner.consumer, 401, "unauthenticated", "GET", "/v1/tasks/"+resumed, nil)
	})
}

func checkRollbackSuspendedKey(t *testing.T, db *sql.DB, peer ptTenant) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal("open read-only rollback inventory")
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, suspendedKeysQuery)
	if err != nil {
		t.Fatal("read suspended Key inventory")
	}
	defer rows.Close()
	var project, id, reason string
	var suspendedAt time.Time
	if !rows.Next() || rows.Scan(&project, &id, &suspendedAt, &reason) != nil ||
		project != peer.Project || id != peer.keyID || suspendedAt.IsZero() || reason == "" || rows.Next() || rows.Err() != nil {
		t.Fatal("inventory should contain exactly the one suspended fixture Key")
	}
	if err := tx.Commit(); err != nil {
		t.Fatal("finish read-only rollback inventory")
	}
}
