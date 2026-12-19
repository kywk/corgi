package workermcp

import (
	"context"
	"errors"
	"net/http"

	"github.com/whippet/corgi/runtime"
)

func newServeProvider(cfg config, slots []*slot) (*runtime.ProviderSession, error) {
	provider := cfg.ModelProvider
	changed := make(chan struct{}, 1)
	var members []*bridge
	for _, seat := range slots {
		if seat.pool.ProviderID == provider.ProviderID {
			seat.bridge.providerWake = changed
			members = append(members, seat.bridge)
		}
	}
	return runtime.NewProviderSession(runtime.ProviderSessionConfig{
		GatewayURL: cfg.GatewayURL, ProviderID: provider.ProviderID, Credential: provider.credential,
		StateDir: cfg.StateDir, Models: provider.models, MaxWorkers: provider.capacity, HTTPClient: cfg.gatewayHTTP,
		OccupancyChanged: changed,
		BusyWorkers: func() int {
			busy := 0
			for _, b := range members {
				b.heldMu.Lock()
				if b.held != nil {
					busy++
				}
				b.heldMu.Unlock()
			}
			return busy
		},
	})
}

func runServeProvider(ctx context.Context, provider *runtime.ProviderSession) {
	err := provider.Run(ctx)
	if err == nil || ctx.Err() != nil {
		return
	}
	var apiErr *runtime.APIError
	if errors.As(err, &apiErr) && apiErr.Status == http.StatusUnauthorized {
		logf("provider_session_stopped: unauthenticated")
		return
	}
	if errors.As(err, &apiErr) {
		switch apiErr.Code {
		case "invalid_state", "invalid_request", "manager_revision_conflict", "session_superseded":
			logf("provider_session_stopped: %s", apiErr.Code)
			return
		}
	}
	logf("provider_session_stopped")
}
