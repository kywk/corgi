package main

import (
	"testing"
	"time"
)

func TestSessionSettings(t *testing.T) {
	env := func(values map[string]string) func(string) string {
		return func(name string) string { return values[name] }
	}
	cfg, err := sessionSettings(env(nil))
	if err != nil || cfg.MaxWebSockets != 0 || cfg.MaxPolls != 0 || cfg.PollWaitMax != 0 {
		t.Fatalf("defaults = %+v, %v", cfg, err)
	}
	cfg, err = sessionSettings(env(map[string]string{
		"GATEWAY_SESSION_MAX_WEBSOCKETS": "50", "GATEWAY_SESSION_MAX_POLLS": "70", "GATEWAY_POLL_WAIT_MAX": "30"}))
	if err != nil || cfg.MaxWebSockets != 50 || cfg.MaxPolls != 70 || cfg.PollWaitMax != 30*time.Second {
		t.Fatalf("configured = %+v, %v", cfg, err)
	}
	for name, value := range map[string]string{
		"GATEWAY_SESSION_MAX_WEBSOCKETS": "0", "GATEWAY_SESSION_MAX_POLLS": "many", "GATEWAY_POLL_WAIT_MAX": "61"} {
		if _, err := sessionSettings(env(map[string]string{name: value})); err == nil {
			t.Errorf("%s=%s was accepted", name, value)
		}
	}
}
