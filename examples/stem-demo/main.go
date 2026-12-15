// Classroom worker: Corgi supplies the task, teaching instructions and model ID.
package main

import (
	"context"
	"errors"
	"log"
	"os"

	"github.com/whippet/corgi/runtime"
)

const nodeID = "stem-demo-model-worker"

func run() error {
	projectID := os.Getenv("STEM_PROJECT_ID")
	if projectID == "" {
		return errors.New("configure STEM_PROJECT_ID with the assigned Project ID")
	}
	client, err := runtime.NewDeploymentNodeClient(os.Getenv("GATEWAY_URL"), nodeID, os.Getenv("GATEWAY_NODE_TOKEN"), os.Getenv("GATEWAY_CA_FILE"))
	if err != nil {
		return err
	}
	// NewChatWorker requires a store, but verified assignments deliver output to Gateway.
	chat, err := runtime.NewChatWorker(client, nil, nil, func(context.Context, runtime.Assignment, string) (string, error) {
		return "", errors.New("classroom requires verified delivery")
	})
	if err != nil {
		return err
	}
	worker := func(ctx context.Context, a runtime.Assignment) (runtime.Outcome, error) {
		if a.ProjectID != projectID || a.WorkspaceID != "classroom" || a.AgentID != "stem-demo-tutor" || !a.GatewayVerified() {
			return runtime.Outcome{}, errors.New("unexpected classroom assignment or delivery mode")
		}
		return chat(ctx, a)
	}
	mgr, err := runtime.NewManager(client, worker, runtime.ManagerConfig{
		Capacity: 1, Capabilities: []string{"stem.demo.qa"}, Kind: "worker",
		ModelRoute: runtime.ModelRouteGateway, ReadyModelIDs: []string{"stem-tutor"}, RuntimeCapabilities: []string{"layered_load", "gateway_verified_finish"},
	})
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
