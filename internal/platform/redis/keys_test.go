package redis

import "testing"

func TestKeys(t *testing.T) {
	if got := (Keys{}).Of("session:a"); got != "{corgi}:session:a" {
		t.Fatal(got)
	}
	if got := (Keys{Prefix: "staging"}).Of("session:a"); got != "{staging}:session:a" {
		t.Fatal(got)
	}
}
