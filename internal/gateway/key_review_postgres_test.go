package gateway

import (
	"testing"
	"time"
)

func TestPA12Reviews(t *testing.T) {
	g := keyFixture(t)
	v := prodIssue(t, g)
	now := time.Now().AddDate(0, 0, 110)
	g.clock = func() time.Time { return now }
	for range 2 {
		if err := g.sweepKeyReviews(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	resolvePA12(t, g, v["token"].(string), "alpha", "/", errCredentialSuspended)
	list := keyCall(t, g, "bob", "GET", "/v1/admin/key-reviews?status=overdue", "", 200)["reviews"].([]any)
	if len(list) != 1 {
		t.Fatal("review count", len(list))
	}
	id := list[0].(map[string]any)["id"].(string)
	path := "/v1/admin/workspaces/one/key-reviews/" + id + "/attest"
	keyCall(t, g, "bob", "POST", path, `{"revision":4,"outcome":"keep","note":"verified"}`, 200)
	keyCall(t, g, "bob", "POST", path, `{"revision":5,"outcome":"keep","note":"verified"}`, 409)
}

type keyReviewList struct {
	Reviews []keyReview `json:"reviews"`
}
