package main

import "testing"

func TestDBMaxOpenConns(t *testing.T) {
	for raw, want := range map[string]int{"": 0, "4": 4, "40": 40, "500": 500} {
		got, err := dbMaxOpenConns(func(string) string { return raw })
		if err != nil || got != want {
			t.Fatalf("%q: got %d, %v", raw, got, err)
		}
	}
	for _, raw := range []string{"3", "501", "x", "-1"} {
		if _, err := dbMaxOpenConns(func(string) string { return raw }); err == nil {
			t.Fatalf("%q accepted", raw)
		}
	}
}
