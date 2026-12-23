package controlplane

import (
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/whippet/corgi/internal/events"
)

func TestInvalidEventEndpointIsClientError(t *testing.T) {
	if got := statusOf(fmt.Errorf("%w: no such host", events.ErrEndpoint)); got != 400 {
		t.Fatal(got)
	}
	if got := statusOf(errors.New("unexpected")); got != 500 {
		t.Fatal(got)
	}
}

func TestContractMismatchNamesFieldWithoutValue(t *testing.T) {
	var issue route
	for _, op := range routes() {
		if op.Name == "listAgentGroups" {
			issue = op
		}
	}
	w := httptest.NewRecorder()
	err := issue.respond(w, map[string]any{"items": []map[string]any{{"id": map[string]string{"token": "one-time-secret"}}}})
	if err == nil || strings.Contains(err.Error(), "one-time-secret") || !strings.Contains(err.Error(), "/items/0") {
		t.Fatal(err)
	}
	if w.Body.Len() != 0 {
		t.Fatal("wrote an invalid response")
	}
}
