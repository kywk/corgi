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

func TestAdminGrantWildcard(t *testing.T) {
	for _, test := range []struct {
		targets []string
		a, b    bool
	}{
		{nil, true, true},
		{[]string{"*"}, true, true},
		{[]string{"a"}, true, false},
		{[]string{"*", "a"}, true, false}, // Only a lone "*" covers the project.
	} {
		k := APIKey{Policies: []*AdminGrant{{Enabled: true, Actions: []string{"read"}, Targets: test.targets}}}
		if k.Allows("read", "a") != test.a || k.Allows("read", "b") != test.b || k.Allows("invoke", "a") {
			t.Errorf("targets %q", test.targets)
		}
	}
	limited := &AdminGrant{Enabled: true, Actions: []string{"read"}, Targets: []string{"a"}}
	all := &AdminGrant{Enabled: true, Actions: []string{"read"}, Targets: []string{"*"}}
	k := APIKey{Policies: []*AdminGrant{limited, all}}
	if !k.Allows("read", "a") || k.Allows("read", "b") {
		t.Error("a wildcard key widened the client grant")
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
