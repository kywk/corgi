package gateway

import (
	"testing"

	"github.com/whippet/corgi/internal/modelmeter"
)

func TestWorkbenchRehearsalDelivery(t *testing.T) {
	direct := WorkbenchTarget{Type: "agent", ID: "direct"}
	group := WorkbenchTarget{Type: "group", ID: "group"}
	for _, test := range []struct {
		name, fault, outcome, reason, injected string
		first, advance                         bool
	}{
		{name: "normal", fault: "normal", first: true, outcome: "succeeded"},
		{name: "first", fault: "first_connect_timeout", first: true, outcome: modelNotSent,
			reason: modelmeter.ProviderConnectFailed, injected: "connect_timeout", advance: true},
		{name: "backup", fault: "first_connect_timeout", outcome: "succeeded"},
		{name: "all", fault: "all_connect_timeout", outcome: modelNotSent,
			reason: modelmeter.ProviderConnectFailed, injected: "connect_timeout", advance: true},
		{name: "unknown", fault: "response_timeout", first: true, outcome: modelUnknown,
			reason: "outcome_unknown", injected: "response_timeout"},
	} {
		t.Run(test.name, func(t *testing.T) {
			completion, injected := simulateWorkbenchDelivery(test.fault, test.first)
			if completion.outcome != test.outcome || completion.reason != test.reason || injected != test.injected ||
				completion.canAdvance(direct) || completion.canAdvance(group) != test.advance {
				t.Fatalf("unexpected delivery evidence or fallback: %+v, %q", completion, injected)
			}
		})
	}
}
