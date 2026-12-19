package billing

import (
	"bytes"
	"testing"
)

func TestFourLayerBudget(t *testing.T) {
	for i, level := range []string{"workspace", "parent", "subproject", "key"} {
		t.Run(level, func(t *testing.T) {
			balances := make([]balance, 4)
			for j := range balances {
				balances[j] = balance{"100", "0", "0", "0"}
			}
			balances[i] = balance{"1", "0.6", "0.1", "0"}
			if err := checkBudget(balances, "0.3"); err != nil {
				t.Fatal(err)
			}
			if err := checkBudget(balances, "0.30000000000000001"); err != ErrBudget {
				t.Fatalf("over limit: %v", err)
			}
			// Reconcile a 0.3 estimate at 0.2. Only other holds count toward usage.
			balances[i].Held, balances[i].Replaced = "0.4", "0.3"
			if err := checkBudget(balances, "0.31"); err != ErrBudget {
				t.Fatalf("over settlement: %v", err)
			}
			if err := checkBudget(balances, "0.2"); err != nil {
				t.Fatal(err)
			}
			balances[i] = balance{"1", "0.8", "0.1", "0"}
			if err := checkBudget(balances, "0.1"); err != nil {
				t.Fatal(err)
			}
			if err := checkBudget(balances, "0.11"); err != ErrBudget {
				t.Fatalf("after settlement: %v", err)
			}
		})
	}
}

func TestCredentialIsolation(t *testing.T) {
	s := Store{key: bytes.Repeat([]byte{1}, 32)}
	p := ModelProvider{WorkspaceID: "w", ProviderID: "p", Endpoint: "https://example.invalid"}
	secret := []byte("credential")
	ref, err := s.seal(p, secret)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.open(p, ref)
	if err != nil || !bytes.Equal(got, secret) {
		t.Fatal("round trip failed")
	}
	other := p
	other.WorkspaceID = "other"
	if _, err = s.open(other, ref); err == nil {
		t.Fatal("workspace substitution")
	}
	other = p
	other.ProviderID = "other"
	if _, err = s.open(other, ref); err == nil {
		t.Fatal("provider substitution")
	}
	other = p
	other.Endpoint = "https://other.invalid"
	if _, err = s.open(other, ref); err == nil {
		t.Fatal("endpoint substitution")
	}
}
