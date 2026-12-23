package main

import (
	"io"
	"testing"
)

func TestBridgeSettingsFromEnvironment(t *testing.T) {
	for k, v := range map[string]string{
		"CORGI_GATEWAY_URL": "https://gw", "CORGI_AGENT_TOKEN_FILE": "/run/token", "CORGI_AGENT_CARD": "card.json", "CORGI_AGENT_ROLE": "manager",
		"CORGI_AGENT_SKILLS": "a,b", "CORGI_MODEL_PROFILE": "m", "CORGI_MAX_SLOTS": "4", "CORGI_AGENT_NAME": "n", "CORGI_TARGET_URL": "http://local",
	} {
		t.Setenv(k, v)
	}
	got, err := parseBridgeFlags("a2a-proxy", nil, io.Discard)
	want := bridgeOptions{GatewayURL: "https://gw", TokenEnv: "CORGI_AGENT_TOKEN", TokenFile: "/run/token", AgentCard: "card.json", Role: "manager",
		Skills: "a,b", ModelProfile: "m", MaxSlots: 4, Name: "n", TargetURL: "http://local"}
	if err != nil || got != want {
		t.Fatalf("%+v %v", got, err)
	}
	got, err = parseBridgeFlags("mcp", []string{"--max-slots=2", "--token-env=OTHER"}, io.Discard)
	if err != nil || got.MaxSlots != 2 || got.TokenEnv != "OTHER" || got.TokenFile != "" {
		t.Fatalf("flags must win: %+v %v", got, err)
	}
	t.Setenv("CORGI_MAX_SLOTS", "many")
	if _, err = parseBridgeFlags("mcp", nil, io.Discard); err == nil {
		t.Fatal("accepted an invalid number")
	}
}
