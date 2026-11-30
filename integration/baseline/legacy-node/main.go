// legacy-node is compiled against the archived Gateway revision's node runtime.
package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/whippet/corgi/runtime"
)

func main() {
	workTime, err := time.ParseDuration(os.Getenv("LEGACY_WORK_TIME"))
	if err != nil {
		log.Fatal(err)
	}
	client, err := runtime.NewNodeClient(os.Getenv("LEGACY_GATEWAY"), os.Getenv("LEGACY_NODE"), os.Getenv("LEGACY_TOKEN"), nil)
	if err != nil {
		log.Fatal(err)
	}
	worker := func(ctx context.Context, _ runtime.Assignment) (runtime.Outcome, error) {
		timer := time.NewTimer(workTime)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return runtime.Outcome{Status: runtime.Cancelled}, nil
		case <-timer.C:
			return runtime.Outcome{Status: runtime.Succeeded, ResultRef: "fixture:legacy"}, nil
		}
	}
	manager, err := runtime.NewManager(client, worker, runtime.ManagerConfig{
		Capacity: 1, Capabilities: []string{"baseline-worker"}, PollInterval: 50 * time.Millisecond,
	})
	if err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := manager.Run(ctx); err != nil {
		log.Fatal(err)
	}
}
