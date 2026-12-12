package main

import (
	"encoding/json"
	"errors"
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
	if req.URL.Scheme != "https" || req.URL.User != nil || !slices.Contains(t.destinations, req.URL.String()) {
		return nil, errors.New("unapproved remote destination")
	}
	r := req.Clone(req.Context())
	r.Header.Del("Authorization")
	if t.bearer != "" {
		r.Header.Set("Authorization", "Bearer "+t.bearer)
	}
	return http.DefaultTransport.RoundTrip(r)
}

func remoteTargets(raw string) (gateway.RemoteConfig, error) {
	if raw == "" {
		return nil, nil
	}
	var entries map[string]struct {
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
