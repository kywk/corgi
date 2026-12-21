package identity

import (
	"testing"
	"time"
)

func TestAdminAccessIntersection(t *testing.T) {
	client := &AdminGrant{Enabled: true, Actions: []string{"discover", "read"}, Targets: []string{"a"}}
	key := &AdminGrant{Enabled: true, Actions: []string{"invoke", "read"}}
	k := APIKey{Policies: []*AdminGrant{client, key}}
	if !k.Allows("read", "a") || k.Allows("read", "b") || k.Allows("invoke", "a") || k.Allows("discover", "a") {
		t.Fatal("incorrect intersection")
	}
	client.Enabled = false
	if k.Allows("read", "a") {
		t.Fatal("disabled client grant")
	}
}

func TestAdminAccessTransition(t *testing.T) {
	past := time.Now().Add(-time.Hour)
	for _, test := range []struct {
		action string
		k      AdminKey
	}{
		{"resume", AdminKey{Status: "revoked"}},
		{"rotate", AdminKey{Status: "suspended"}},
		{"issue", AdminKey{Expires: &past}},
		{"suspend", AdminKey{Status: "expired"}},
	} {
		if (KeyChange{Action: test.action}).transition(&test.k) == nil {
			t.Errorf("accepted %s", test.action)
		}
	}
}
