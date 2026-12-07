package main

import (
	"testing"
	"time"
)

func TestModelCallTimeout(t *testing.T) {
	env := func(value string) func(string) string {
		return func(name string) string {
			if name == "GATEWAY_MODEL_CALL_TIMEOUT" {
				return value
			}
			return ""
		}
	}
	if d, err := modelCallTimeout(env("")); err != nil || d != 0 {
		t.Fatalf("unset = %v, %v; want the gateway default (0)", d, err)
	}
	for value, want := range map[string]time.Duration{"10": 10 * time.Second, "300": 300 * time.Second, "3600": time.Hour} {
		if d, err := modelCallTimeout(env(value)); err != nil || d != want {
			t.Errorf("%s = %v, %v; want %v", value, d, err, want)
		}
	}
	for _, value := range []string{"9", "3601", "0", "-1", "abc", "30s", "1.5"} {
		if _, err := modelCallTimeout(env(value)); err == nil {
			t.Errorf("%q was accepted", value)
		}
	}
}
