package main

import (
	"fmt"
	"strconv"
	"time"

	"github.com/whippet/corgi"
)

// sessionSettings reads the outbound session limits. Unset variables keep the
// contract defaults: 10,000 WebSockets, 10,000 hanging polls, 25 second polls.
// The HTTP WriteTimeout (75 seconds) must stay above the longest poll (60).
func sessionSettings(getenv func(string) string) (gateway.SessionConfig, error) {
	var cfg gateway.SessionConfig
	for _, item := range []struct {
		name     string
		low, top int
		set      func(int)
	}{
		{"GATEWAY_SESSION_MAX_WEBSOCKETS", 1, 1_000_000, func(n int) { cfg.MaxWebSockets = n }},
		{"GATEWAY_SESSION_MAX_POLLS", 1, 1_000_000, func(n int) { cfg.MaxPolls = n }},
		{"GATEWAY_POLL_WAIT_MAX", 1, 60, func(n int) { cfg.PollWaitMax = time.Duration(n) * time.Second }},
	} {
		raw := getenv(item.name)
		if raw == "" {
			continue
		}
		n, err := strconv.Atoi(raw)
		if err != nil || n < item.low || n > item.top {
			return cfg, fmt.Errorf("%s must be an integer from %d to %d", item.name, item.low, item.top)
		}
		item.set(n)
	}
	return cfg, nil
}
