// Classroom worker: Corgi supplies the task, teaching instructions and model ID.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/whippet/corgi/runtime"
)

const nodeID = "stem-demo-model-worker"

func run() error {
	dir := os.Getenv("STEM_RESULTS_DIR")
	if dir == "" {
		return errors.New("set STEM_RESULTS_DIR")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	client, err := runtime.NewDeploymentNodeClient(os.Getenv("GATEWAY_URL"), nodeID, os.Getenv("GATEWAY_NODE_TOKEN"), os.Getenv("GATEWAY_CA_FILE"))
	if err != nil {
		return err
	}
	models, err := runtime.NewDirectModels(map[runtime.ProjectKey]map[string]runtime.DirectModelBinding{
		{WorkspaceID: "classroom", ProjectID: "stem-demo"}: {"stem-tutor": {Endpoint: os.Getenv("STEM_MODEL_ENDPOINT"), Model: os.Getenv("STEM_PROVIDER_MODEL"), CredentialEnv: "STEM_PROVIDER_TOKEN"}},
	})
	if err != nil {
		return err
	}
	ready := models.ReadyModels()
	if len(ready) != 1 || len(ready[0].ModelIDs) != 1 {
		return errors.New("classroom model binding is incomplete")
	}
	store := func(ctx context.Context, a runtime.Assignment, answer string) (string, error) {
		if a.ProjectID != "stem-demo" || a.WorkspaceID != "classroom" || a.AgentID != "stem-demo-tutor" {
			return "", errors.New("unexpected classroom assignment")
		}
		var result struct {
			Question string `json:"question"`
			Answer   string `json:"answer"`
		}
		if err := json.Unmarshal(a.Input, &result); err != nil {
			return "", err
		}
		result.Answer = answer
		tmp, err := os.CreateTemp(dir, ".answer-")
		if err != nil {
			return "", err
		}
		defer os.Remove(tmp.Name())
		err = json.NewEncoder(tmp).Encode(result)
		closeErr := tmp.Close()
		if err != nil {
			return "", err
		}
		if closeErr != nil {
			return "", closeErr
		}
		name := a.AttemptID + ".json"
		if err := os.Rename(tmp.Name(), filepath.Join(dir, name)); err != nil {
			return "", err
		}
		if endpoint := os.Getenv("STEM_RESULT_URL"); endpoint != "" {
			body, err := json.Marshal(result)
			if err != nil {
				return "", err
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint+"/"+a.AttemptID, bytes.NewReader(body))
			if err != nil {
				return "", err
			}
			req.Header.Set("Authorization", "Bearer "+os.Getenv("STEM_RESULT_TOKEN"))
			req.Header.Set("Content-Type", "application/json")
			client := http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
			resp, err := client.Do(req)
			if err != nil {
				return "", err
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				return "", errors.New("classroom result upload failed")
			}
		}
		return "stem-results/" + name, nil
	}
	worker, err := runtime.NewDirectChatWorker(client, nil, nil, store, nil, models)
	if err != nil {
		return err
	}
	mgr, err := runtime.NewManager(client, worker, runtime.ManagerConfig{Capacity: 1, Capabilities: []string{"stem.demo.qa"}, Kind: "worker", ModelRoute: runtime.ModelRouteNodeDirect, ReadyModels: ready})
	if err != nil {
		return err
	}
	return mgr.Run(context.Background())
}
func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
