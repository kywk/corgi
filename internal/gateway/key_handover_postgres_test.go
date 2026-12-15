package gateway

import (
	"testing"
	"time"
)

func TestPA12Handover(t *testing.T) {
	for _, claim := range []bool{true, false} {
		g := keyFixture(t)
		path, token := issuePA12(t, g)
		for range 2 {
			v := keyCall(t, g, "root", "POST", "/v1/admin/actors/alice/offboard", `{"reason":"departure"}`, 200)
			if v["handover_keys"] != float64(1) {
				t.Fatal("missing handover")
			}
		}
		if claim {
			k := keyCall(t, g, "bob", "POST", path+"/claim", `{"revision":2}`, 200)
			if k["owner"] != "bob" || k["handoverState"] != "none" {
				t.Fatal("claim failed")
			}
			continue
		}
		now := time.Now().AddDate(0, 0, 15)
		g.clock = func() time.Time { return now }
		if err := g.sweepKeyHandovers(t.Context()); err != nil {
			t.Fatal(err)
		}
		resolvePA12(t, g, token, projectA, "/", errCredentialSuspended)
		keyCall(t, g, "bob", "POST", path+"/resume", `{"revision":3,"reason":"blocked"}`, 409)
		now = now.AddDate(0, 0, 31)
		if err := g.sweepKeyHandovers(t.Context()); err != nil {
			t.Fatal(err)
		}
		if keyCall(t, g, "bob", "GET", path, "", 200)["status"] != "revoked" {
			t.Fatal("abandoned key active")
		}
	}
}
