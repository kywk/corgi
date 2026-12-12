package main

import (
	"encoding/json"
	"errors"
	"github.com/whippet/corgi/internal/connector/session"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"

	"github.com/whippet/corgi/internal/gateway"
)

type remoteTransport struct {
	destinations []string
	bearer       string
}

func (t remoteTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme != "https" || req.URL.User != nil || !slices.ContainsFunc(t.destinations, func(addr string) bool {
		raw := strings.SplitN(req.URL.String(), "?", 2)[0]
		return raw == addr || strings.HasPrefix(raw, strings.TrimSuffix(addr, "/")+"/tasks/") || raw == strings.TrimSuffix(addr, "/")+"/tasks" || raw == strings.TrimSuffix(addr, "/")+"/message:send"
	}) {
		return nil, errors.New("unapproved remote destination")
	}
	r := req.Clone(req.Context())
	r.Header.Del("Authorization")
	if t.bearer != "" {
		r.Header.Set("Authorization", "Bearer "+t.bearer)
	}
	return http.DefaultTransport.RoundTrip(r)
}

func remoteTargets(raw string, routes *gateway.Connectors) (gateway.RemoteConfig, error) {
	if raw == "" {
		return nil, nil
	}
	var entries map[string]struct {
		Route     string               `json:"connector_route"`
		Endpoints []string             `json:"allowed_endpoints"`
		Ref       string               `json:"credential_ref"`
		Cost      string               `json:"cost_policy_id"`
		Pricing   gateway.AgentPricing `json:"pricing"`
	}
	d := json.NewDecoder(strings.NewReader(raw))
	d.DisallowUnknownFields()
	invalid := errors.New("invalid GATEWAY_REMOTE_TARGETS or missing remote credential")
	if d.Decode(&entries) != nil || entries == nil || d.Decode(new(json.RawMessage)) != io.EOF {
		return nil, invalid
	}
	targets := make(gateway.RemoteConfig)
	for card, e := range entries {
		if len(e.Endpoints) == 0 || e.Cost == "" {
			return nil, invalid
		}
		t := remoteTransport{destinations: append(slices.Clone(e.Endpoints), card)}
		for _, addr := range t.destinations {
			u, err := url.Parse(addr)
			if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.ContainsAny(addr, "?#") {
				return nil, invalid
			}
		}
		if e.Route != "" {
			client, err := routes.ClientFor(e.Route, card, e.Endpoints)
			if err != nil {
				return nil, invalid
			}
			targets[card] = gateway.RemoteTarget{Client: client, AllowedEndpoints: e.Endpoints, CredentialRef: e.Ref, ConnectionMode: "connector", CostPolicyID: e.Cost, Pricing: e.Pricing}
			continue
		}
		if e.Ref != "" {
			t.bearer = os.Getenv("GATEWAY_REMOTE_TOKEN_" + e.Ref)
			if t.bearer == "" {
				return nil, invalid
			}
		}
		targets[card] = gateway.RemoteTarget{Client: &http.Client{Transport: t, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, AllowedEndpoints: e.Endpoints, CredentialRef: e.Ref, ConnectionMode: "direct", CostPolicyID: e.Cost, Pricing: e.Pricing}
	}
	return targets, nil
}

func connectorRoutes(raw string) (*gateway.Connectors, error) {
	if raw == "" {
		return nil, nil
	}
	var specs []session.Config
	d := json.NewDecoder(strings.NewReader(raw))
	d.DisallowUnknownFields()
	bad := errors.New("invalid GATEWAY_CONNECTORS")
	if d.Decode(&specs) != nil || len(specs) == 0 || d.Decode(new(json.RawMessage)) != io.EOF {
		return nil, bad
	}
	cfg := map[string]gateway.ConnectorConfig{}
	seen := map[string]bool{}
	for _, spec := range specs {
		if _, ok := cfg[spec.Route]; ok {
			return nil, bad
		}
		for _, target := range spec.Targets {
			if target.Kind == "push" && seen[target.URL] {
				return nil, bad
			}
			seen[target.URL] = true
		}
		cfg[spec.Route] = gateway.ConnectorConfig{Token: os.Getenv(spec.TokenEnv), Targets: spec.Targets}
	}
	return gateway.NewConnectors(cfg)
}
