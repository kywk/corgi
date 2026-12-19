package governance

import "testing"

func TestDualReview(t *testing.T) {
	r := DualReview{Status: "pending", RequestedBy: "admin-1"}
	for _, actor := range []string{"admin-1", " ", " admin-1"} {
		if _, err := r.Decide(actor, true); err != ErrReview {
			t.Fatalf("review by %q: %v", actor, err)
		}
	}
	approved, err := r.Decide("admin-2", true)
	if err != nil || approved.Status != "approved" || approved.ReviewedBy != "admin-2" {
		t.Fatalf("%+v %v", approved, err)
	}
}
