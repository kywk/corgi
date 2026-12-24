package controlplane

import (
	"maps"
	"testing"

	"github.com/whippet/corgi/internal/identity"
)

func TestRestrictTargets(t *testing.T) {
	published := map[string]bool{"a": true, "b": true}
	for _, test := range []struct {
		aliases map[string]bool
		targets []string
		want    map[string]bool
	}{
		{published, nil, published},
		{published, []string{"*"}, published},
		{nil, []string{"*"}, nil},
		{map[string]bool{"a": true}, []string{"*"}, map[string]bool{"a": true}},
		{published, []string{"a", "c"}, map[string]bool{"a": true}},
		{published, []string{"*", "a"}, map[string]bool{"a": true}},
	} {
		got := restrictTargets(test.aliases, &identity.AdminGrant{Targets: test.targets})
		if (got == nil) != (test.want == nil) || !maps.Equal(got, test.want) {
			t.Errorf("aliases %v, targets %q: got %v", test.aliases, test.targets, got)
		}
	}
}
