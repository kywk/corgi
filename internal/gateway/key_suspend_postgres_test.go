package gateway

import "testing"

func TestPA12Suspension(t *testing.T) {
	g := keyFixture(t)
	path, old := issuePA12(t, g)
	next := keyCall(t, g, "alice", "POST", path+"/rotate", `{"revision":1}`, 201)["token"].(string)
	keyCall(t, g, "bob", "POST", path+"/suspend", `{"revision":2,"reason":"maintenance"}`, 200)
	for _, token := range []string{old, next} {
		resolvePA12(t, g, token, "alpha", "/", errCredentialSuspended)
	}
	keyCall(t, g, "bob", "POST", path+"/resume", `{"revision":3,"reason":"done"}`, 200)
	resolvePA12(t, g, next, "beta", "/", nil)
	keyCall(t, g, "bob", "POST", path+"/revoke", `{"revision":4}`, 200)
	for _, token := range []string{old, next} {
		resolvePA12(t, g, token, "alpha", "/", errUnauthenticated)
	}
	keyCall(t, g, "bob", "POST", path+"/resume", `{"revision":5,"reason":"done"}`, 409)
}
