package gateway

import "testing"

func TestPW05PW03ProviderActions(t *testing.T) {
	manager := workbenchAssignment{ID: "pw01-provider", Role: workbenchAIManager}
	op := operation{gate: adminSession, actor: principal{workbenchAssignments: []workbenchAssignment{manager}}}
	if err := op.authorizeProviderAction(providerRead, ""); err != nil {
		t.Fatalf("AI manager cannot read Provider catalog: %v", err)
	}
	if err := op.authorizeProviderAction(providerSettingsWrite, ""); err != errForbidden {
		t.Fatalf("AI manager could configure Provider: %v", err)
	}
	if err := op.authorizeProviderAction("provider.credential.read", ""); err != errForbidden {
		t.Fatalf("AI manager could read Provider credential: %v", err)
	}
}
