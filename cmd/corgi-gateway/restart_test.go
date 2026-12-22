package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/catalog"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/platform/config"
	"github.com/whippet/corgi/internal/platform/database"
	"github.com/whippet/corgi/internal/scheduler"
	corgi "github.com/whippet/corgi/sdks/go"
)

type restartFixture struct {
	DSN, APIKey, TaskID string
	Key                 ed25519.PrivateKey
	Agent               corgi.Agent
}

func (f restartFixture) run(t *testing.T) {
	t.Helper()
	payload, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestGatewaySeam2And3E2E$", "-test.v")
	cmd.Env = append(os.Environ(), "CORGI_TEST_RECOVERY_CHILD=1")
	cmd.Stdin = bytes.NewReader(payload)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("restarted data plane: %v %s", err, output)
	}
	if !bytes.Contains(output, []byte("recovered and revoked")) {
		t.Fatal("recovery check did not execute")
	}
}

// A separate process can rely only on the shared database and signing key.
// Never pass test credentials in command arguments or record them on disk.
func recoverAfterRestart(t *testing.T) {
	var f restartFixture
	if err := json.NewDecoder(os.Stdin).Decode(&f); err != nil {
		t.Fatal(err)
	}
	db, err := database.Open(t.Context(), f.DSN)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	srv := httptest.NewUnstartedServer(nil)
	ids := identity.New(db)
	g := gateway{pool: db, ids: ids, catalog: catalog.Store{Pool: db}, redis: openTestRedis(t),
		engine: &scheduler.Engine{DB: db, KeyID: "gw-k1", Key: f.Key, TaskTimeout: time.Hour},
		public: "http://" + srv.Listener.Addr().String()}
	if os.Getenv("CORGI_TEST_RECOVERY_CHILD") == "drop" {
		holdAcceptedReply(t, srv, g)
		return
	}
	srv.Config.Handler, err = g.handler(config.DataPlane)
	if err != nil {
		t.Fatal(err)
	}
	srv.Start()
	defer srv.Close()
	client := corgi.NewClient(srv.URL, f.APIKey)
	agent := f.Agent
	agent.CardURL = srv.URL + agent.CardURL
	checkRecovery(t, client, agent, f.TaskID)
	err = ids.RevokeKey(t.Context(), identity.ClientRef{WorkspaceID: "w", ClientID: "c1"}, "k1")
	if err != nil {
		t.Fatal(err)
	}
	task, err := client.GetTaskByMessageID(t.Context(), agent, "mm-1")
	var p *corgi.ProblemDetail
	if task != nil || !errors.As(err, &p) || (p.Status != 401 && p.Status != 403) {
		t.Fatalf("revoked key: expected denial, got %v", err)
	}
	t.Log("recovered and revoked")
}
