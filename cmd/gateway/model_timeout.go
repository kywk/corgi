package main

import (
	"fmt"
	"strconv"
	"time"
)

// modelCallTimeout reads GATEWAY_MODEL_CALL_TIMEOUT, the deadline in seconds of
// every model call (openai_compatible, inbound and outbound Providers). Unset
// keeps the 300 second default; the accepted range is 10 to 3600.
func modelCallTimeout(getenv func(string) string) (time.Duration, error) {
	raw := getenv("GATEWAY_MODEL_CALL_TIMEOUT")
	if raw == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 10 || n > 3600 {
		return 0, fmt.Errorf("GATEWAY_MODEL_CALL_TIMEOUT must be an integer from 10 to 3600")
	}
	return time.Duration(n) * time.Second, nil
}
