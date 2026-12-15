package gateway

import (
	"testing"
	"time"
)

func TestPA12Rotation(t *testing.T) {
	g := keyFixture(t)
	path, old := issuePA12(t, g)
	first := resolvePA12(t, g, old, "alpha", "/", nil)
	keyCall(t, g, "alice", "POST", path+"/rotate", `{"revision":1,"overlapDays":91}`, 400)
	v := keyCall(t, g, "alice", "POST", path+"/rotate", `{"revision":1,"overlapDays":1}`, 201)
	next := v["token"].(string)
	second := resolvePA12(t, g, next, "alpha", "/", nil)
	if first.accessClientID == "" || first.accessClientID != second.accessClientID || v["key"].(map[string]any)["accessClient"] != first.accessClientID ||
		first.keyID == second.keyID || first.keyLineageID != second.keyLineageID || first.principalID != second.principalID {
		t.Fatal("rotation changed scope")
	}
	resolvePA12(t, g, old, "alpha", "/", nil)
	now := time.Now().AddDate(0, 0, 2)
	g.clock = func() time.Time { return now }
	resolvePA12(t, g, old, "alpha", "/", errUnauthenticated)
	tx, at, err := g.transaction(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	op := operation{ctx: t.Context(), tx: tx, now: at, gateway: g}
	if err := op.expireWithKeyRotations(); err != nil {
		t.Fatal(err)
	}
	if err := op.commit(); err != nil {
		t.Fatal(err)
	}
	resolvePA12(t, g, next, "beta", "/", nil)
	now = now.AddDate(0, 0, 31)
	resolvePA12(t, g, next, "beta", "/", errUnauthenticated)
}
