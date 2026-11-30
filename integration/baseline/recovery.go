package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/whippet/corgi"
)

const (
	recoveryProject = "recovery-fixture"
	recoveryAgent   = "recovery-model"
	providerModel   = "local-fixture"
	modelCredential = "synthetic-ea4-model-credential"
	modelReply      = "ea4-local-provider-ok"
	resultReference = "fixture:model-verified"

	beforeUpgrade = "recovery-before-upgrade"
	beforeDump    = "recovery-before-dump"
	afterDump     = "recovery-after-dump"
)

type recoverySeed struct {
	token   string
	history string
}

func prepareRecovery(ctx context.Context, a *api) (recoverySeed, error) {
	if err := a.admin(ctx, http.MethodPost, "company-agents", object{
		"id": recoveryAgent, "name": recoveryAgent, "enabled": true, "capability": recoveryAgent,
		"model_route": "gateway", "model_id": recoveryAgent, "model_requests": 1,
		"pricing": gateway.AgentPricing{Kind: "fixed", AmountMinor: 1, Currency: "TWD"},
	}, nil, http.StatusCreated); err != nil {
		return recoverySeed{}, err
	}
	token, err := a.createProject(ctx, recoveryProject, recoveryAgent, gateway.Policy{
		WorkspaceIDs: []string{workspace}, Capabilities: []string{recoveryAgent}, ResourcePools: []string{pool},
		ModelIDs: []string{recoveryAgent}, MaxConcurrency: 1, ModelRequestBudget: 12,
	})
	if err != nil {
		return recoverySeed{}, err
	}
	if err := a.admin(ctx, http.MethodPut, "projects/"+recoveryProject+"/models/"+recoveryAgent, object{
		"name": recoveryAgent, "enabled": true, "endpoint": "http://provider:8080/v1/chat/completions",
		"model": providerModel, "credential": modelCredential, "routes": []string{"gateway"},
	}, nil, http.StatusOK); err != nil {
		return recoverySeed{}, err
	}
	history, err := completeModelTask(ctx, a, token, beforeUpgrade)
	return recoverySeed{token: token, history: history}, err
}

func completeModelTask(ctx context.Context, a *api, token, checkpoint string) (string, error) {
	worker, err := a.registerNode(ctx, "node-"+checkpoint, "managed", "gateway", recoveryAgent,
		[]string{recoveryProject}, []string{recoveryAgent})
	if err != nil {
		return "", err
	}
	taskID, err := a.submitAgent(ctx, "", token, recoveryAgent, checkpoint)
	if err != nil {
		return "", err
	}
	active, err := worker.claim(ctx, "", checkpoint, taskID)
	if err != nil {
		return "", err
	}
	if active == nil || active.AttemptID == "" {
		return "", errors.New("model task did not get a lease")
	}
	var response struct {
		Choices []struct {
			Message struct{ Content string }
		}
	}
	path := worker.path + "/attempts/" + active.AttemptID
	if err := a.request(ctx, "", http.MethodPost, path+"/model", worker.token, object{
		"lease_version": active.Version, "request_id": checkpoint, "request": object{
			"messages": []object{{"role": "user", "content": "ea4-synthetic-prompt"}},
		},
	}, &response, http.StatusOK); err != nil {
		return "", err
	}
	if len(response.Choices) != 1 || response.Choices[0].Message.Content != modelReply {
		return "", errors.New("synthetic provider did not confirm the restored credential")
	}
	finishPath, body := worker.finishRequest(active)
	body["result_ref"] = resultReference
	if err := a.request(ctx, "", http.MethodPost, finishPath, worker.token, body, nil, http.StatusOK); err != nil {
		return "", err
	}
	return taskID, nil
}

func (a *api) verifyHistory(ctx context.Context, token string, ids ...string) error {
	for _, host := range a.hosts {
		for _, id := range ids {
			var task gateway.Task
			if _, err := a.send(ctx, host, http.MethodGet, "/v1/tasks/"+id, token, nil, &task, http.StatusOK); err != nil {
				return err
			}
			if task.ID != id || task.Status != "succeeded" || task.ResultRef != resultReference {
				return errors.New("model checkpoint was not readable as a succeeded task")
			}
		}
	}
	return nil
}

func serveProvider(ctx context.Context) error {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.HandleFunc("POST /v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+modelCredential {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		var request struct{ Model string }
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&request) != nil || request.Model != providerModel {
			http.Error(w, "invalid fixture model", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(object{"choices": []object{{"message": object{"role": "assistant", "content": modelReply}}}})
	})
	server := &http.Server{Addr: ":8080", Handler: mux, ReadHeaderTimeout: 3 * time.Second}
	stop := context.AfterFunc(ctx, func() { _ = server.Close() })
	defer stop()
	err := server.ListenAndServe()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func simulateFault(ctx context.Context) error {
	a := newAPIHosts("gateway-2")
	defer a.client.CloseIdleConnections()
	token, err := a.issueKey(ctx, recoveryProject)
	if err != nil {
		return err
	}
	if _, err := a.submitAgent(ctx, "", token, recoveryAgent, afterDump); err != nil {
		return err
	}
	// The marker is committed before this fault timestamp.
	fmt.Fprintln(os.Stdout, time.Now().UTC().Format(time.RFC3339Nano))
	return nil
}

type restoreReport struct {
	FaultAt                     time.Time `json:"fault_at"`
	RecoveredCheckpointAt       time.Time `json:"recovered_checkpoint_at"`
	VerifiedAt                  time.Time `json:"verified_at"`
	RPOSeconds                  float64   `json:"rpo_seconds"`
	RTOSeconds                  float64   `json:"rto_seconds"`
	DistinctPostgres            bool      `json:"distinct_postgres_cluster"`
	HistoricalTasksVerified     int       `json:"historical_tasks_verified"`
	PostDumpMarkerMissing       bool      `json:"post_dump_marker_missing"`
	RestoredModelCredentialUsed bool      `json:"restored_model_credential_used"`
}

func verifyRestore(ctx context.Context) error {
	faultAt, err := time.Parse(time.RFC3339Nano, os.Getenv("EA4_FAULT_AT"))
	if err != nil {
		return errors.New("restore verifier requires the synthetic fault time")
	}
	a := newAPIHosts("gateway-restore")
	defer a.client.CloseIdleConnections()
	if err := a.waitReady(ctx); err != nil {
		return err
	}
	db, err := sql.Open("postgres", "host=postgres-restore user=baseline password=baseline-only dbname=baseline sslmode=disable connect_timeout=5 statement_timeout=3000")
	if err != nil {
		return err
	}
	defer db.Close()
	var cluster string
	if err := db.QueryRowContext(ctx, `SELECT system_identifier::text FROM pg_control_system()`).Scan(&cluster); err != nil {
		return err
	}
	oldCluster := os.Getenv("EA4_SOURCE_PG_ID")
	if oldCluster == "" || cluster == oldCluster {
		return errors.New("restore verifier requires a different PostgreSQL cluster")
	}
	result := restoreReport{FaultAt: faultAt, DistinctPostgres: true}
	var postDumpExists bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM gateway_tasks WHERE project_id=$1 AND idempotency_key=$2)`,
		recoveryProject, afterDump).Scan(&postDumpExists); err != nil {
		return err
	}
	if postDumpExists {
		return errors.New("post-dump task unexpectedly exists in the restored database")
	}
	result.PostDumpMarkerMissing = true
	var history []string
	for _, checkpoint := range []string{beforeUpgrade, beforeDump} {
		var id string
		var updated time.Time
		err := db.QueryRowContext(ctx, `SELECT t.id, t.updated_at FROM gateway_tasks t
			JOIN gateway_task_charges c ON c.task_id=t.id
			WHERE t.project_id=$1 AND t.idempotency_key=$2 AND t.status='succeeded' AND c.amount_minor=1 AND c.currency='TWD'`,
			recoveryProject, checkpoint).Scan(&id, &updated)
		if err != nil {
			return fmt.Errorf("restore checkpoint %s: %w", checkpoint, err)
		}
		history = append(history, id)
		result.RecoveredCheckpointAt = updated.UTC()
	}
	token, err := a.issueKey(ctx, recoveryProject)
	if err != nil {
		return err
	}
	if err := a.verifyHistory(ctx, token, history...); err != nil {
		return err
	}
	result.HistoricalTasksVerified = len(history)
	// Run a new managed request on the restored Gateway. The stored model
	// credential is never rewritten, so the provider has to see decrypted data.
	if _, err := completeModelTask(ctx, a, token, "recovery-after-restore"); err != nil {
		return err
	}
	result.RestoredModelCredentialUsed = true
	result.VerifiedAt = time.Now().UTC()
	result.RPOSeconds = faultAt.Sub(result.RecoveredCheckpointAt).Seconds()
	result.RTOSeconds = result.VerifiedAt.Sub(faultAt).Seconds()
	if result.RPOSeconds < 0 || result.RTOSeconds < 0 {
		return errors.New("restore checkpoint times were not ordered")
	}
	return writeReport(result)
}
