package gateway

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/lib/pq"
	"github.com/whippet/corgi/internal/modelmeter"
)

const maxModelRouteAttempts = modelmeter.MaxRouteAttempts

type fallbackSettings struct {
	DataRegion     string `json:"data_region"`
	Profile        string `json:"profile"`
	TotalTimeoutMS int    `json:"total_timeout_ms"`
	CooldownMS     int    `json:"cooldown_ms"`
}

func (s fallbackSettings) timeout() time.Duration {
	return time.Duration(s.TotalTimeoutMS) * time.Millisecond
}

func (s fallbackSettings) cooldown() time.Duration {
	return time.Duration(s.CooldownMS) * time.Millisecond
}

type fallbackTargetInfo struct {
	Key        string `json:"route_key"`
	Route      string `json:"model_route"`
	DataRegion string `json:"data_region"`
	Profile    string `json:"profile"`
}

type fallbackBinding struct {
	Endpoint      string `json:"endpoint,omitempty"`
	Model         string `json:"model,omitempty"`
	BindingDigest string `json:"binding_sha256,omitempty"`
}

type fallbackTarget struct {
	fallbackTargetInfo
	fallbackBinding
	EncryptedCredential []byte `json:"encrypted_credential,omitempty"`
}

type modelFallback struct {
	fallbackSettings
	DirectPrimaryBinding string           `json:"node_direct_primary_binding_sha256,omitempty"`
	Targets              []fallbackTarget `json:"targets"`
}

type modelFallbackInfo struct {
	fallbackSettings
	Targets []fallbackTargetInfo `json:"targets"`
}

func (f *modelFallback) info() *modelFallbackInfo {
	if f == nil {
		return nil
	}
	out := &modelFallbackInfo{fallbackSettings: f.fallbackSettings}
	for _, target := range f.Targets {
		out.Targets = append(out.Targets, target.fallbackTargetInfo)
	}
	return out
}

func (f *modelFallback) target(route, key string) *fallbackTarget {
	if f != nil {
		for i := range f.Targets {
			if target := &f.Targets[i]; target.Route == route && target.Key == key {
				return target
			}
		}
	}
	return nil
}

func (f *modelFallback) nextKeys(route, after string) []string {
	var keys []string
	found := after == primaryModelRoute
	for _, target := range f.Targets {
		if target.Route != route {
			continue
		}
		if found {
			keys = append(keys, target.Key)
		}
		found = found || target.Key == after
	}
	return keys
}

func fallbackEndpoint(endpoint string) bool {
	u, err := url.Parse(endpoint)
	if err != nil || len(endpoint) > 2048 || u.Hostname() == "" || u.User != nil ||
		u.RawQuery != "" || u.ForceQuery || strings.Contains(endpoint, "#") {
		return false
	}
	return u.Scheme == "https" || u.Scheme == "http" &&
		(strings.EqualFold(u.Hostname(), "localhost") || net.ParseIP(u.Hostname()).IsLoopback())
}

func fallbackCredentialID(model, routeKey string) string {
	return model + "\x00" + routeKey
}

const currentModelFallback = "CASE WHEN fallback_version=version THEN fallback END"

func (op *operation) fallbackForPut(project, model, endpoint, providerModel string, routes []string,
	replaceCredential bool, input json.RawMessage) (any, error) {
	if input == nil {
		var existing []byte
		var priorEndpoint, priorModel string
		var priorRoutes []string
		err := op.row(`SELECT `+currentModelFallback+`,endpoint,model,routes FROM gateway_models
			WHERE project_id=$1 AND id=$2`, project, model).Scan(&existing, &priorEndpoint, &priorModel, pq.Array(&priorRoutes))
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		if err != nil || existing == nil {
			return nil, err
		}
		if endpoint != priorEndpoint || providerModel != priorModel || len(routes) != len(priorRoutes) ||
			!subset(routes, priorRoutes) || replaceCredential && slices.Contains(routes, routeGateway) {
			return nil, invalid("Reapprove or clear fallback when changing the primary binding or managed routes")
		}
		return string(existing), nil
	}
	if bytes.Equal(bytes.TrimSpace(input), []byte("null")) {
		return nil, nil
	}
	var body struct {
		fallbackSettings
		DirectPrimaryBinding string `json:"node_direct_primary_binding_sha256"`
		Targets              []struct {
			fallbackTargetInfo
			fallbackBinding
			Credential string `json:"credential"`
		} `json:"targets"`
	}
	d := json.NewDecoder(bytes.NewReader(input))
	d.DisallowUnknownFields()
	if d.Decode(&body) != nil || d.Decode(new(any)) != io.EOF ||
		!validID(body.DataRegion) || !modelmeter.SupportsProfile(body.Profile, body.Profile) ||
		body.TotalTimeoutMS < 100 || body.TotalTimeoutMS > 60_000 || body.CooldownMS < 1000 || body.CooldownMS > 300_000 ||
		len(body.Targets) < 1 || len(body.Targets) > 2*(maxModelRouteAttempts-1) {
		return nil, invalid("Invalid model fallback policy")
	}
	policy := modelFallback{fallbackSettings: body.fallbackSettings, DirectPrimaryBinding: body.DirectPrimaryBinding}
	counts := make(map[string]int)
	seenKeys := map[string]bool{primaryModelRoute: true}
	seenEndpoints := map[string]bool{endpoint: true}
	seenBindings := map[string]bool{body.DirectPrimaryBinding: true}
	for _, input := range body.Targets {
		counts[input.Route]++
		if !validID(input.Key) || seenKeys[input.Key] || !slices.Contains(routes, input.Route) ||
			input.DataRegion != body.DataRegion || input.Profile != body.Profile || counts[input.Route] >= maxModelRouteAttempts {
			return nil, invalid("Fallback targets must match the managed route, primary profile and data region")
		}
		seenKeys[input.Key] = true
		target := fallbackTarget{fallbackTargetInfo: input.fallbackTargetInfo, fallbackBinding: input.fallbackBinding}
		switch input.Route {
		case routeGateway:
			if !fallbackEndpoint(endpoint) || !fallbackEndpoint(input.Endpoint) || seenEndpoints[input.Endpoint] ||
				!validLabel(input.Model, 256) || input.BindingDigest != "" || input.Credential == "" ||
				len(input.Credential) > 8192 || strings.ContainsAny(input.Credential, " \t\r\n\x00") {
				return nil, invalid("Invalid Gateway fallback binding")
			}
			var err error
			target.EncryptedCredential, err = op.gateway.sealCredential(project, fallbackCredentialID(model, input.Key), input.Credential)
			if err != nil {
				return nil, err
			}
			seenEndpoints[input.Endpoint] = true
		case routeNodeDirect:
			if !modelDigest.MatchString(input.BindingDigest) || seenBindings[input.BindingDigest] ||
				input.Endpoint != "" || input.Model != "" || input.Credential != "" {
				return nil, invalid("Direct model fallback requires a distinct binding_sha256")
			}
			seenBindings[input.BindingDigest] = true
		}
		policy.Targets = append(policy.Targets, target)
	}
	if counts[routeNodeDirect] != 0 && !modelDigest.MatchString(body.DirectPrimaryBinding) ||
		counts[routeNodeDirect] == 0 && body.DirectPrimaryBinding != "" {
		return nil, invalid("Direct model fallback requires an approved primary binding digest")
	}
	raw, err := json.Marshal(policy)
	return string(raw), err
}

func (op *operation) attemptFallback(a attemptState, t taskState) (*modelFallback, error) {
	var raw []byte
	err := op.row(`SELECT `+currentModelFallback+` FROM gateway_models
		WHERE project_id=$1 AND id=$2 AND version=$3 AND enabled AND $4=ANY(routes)`,
		t.ProjectID, t.ModelID, a.ModelVersion, a.ModelRoute).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) || err == nil && raw == nil {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var policy modelFallback
	err = json.Unmarshal(raw, &policy)
	return &policy, err
}

func (op *operation) nextModelDeadline(a attemptState, key modelRouteAttempt, policy *modelFallback) (*time.Time, error) {
	if key.Sequence == 1 {
		if key.RouteKey != primaryModelRoute {
			return nil, errState
		}
		deadline := op.now.Add(policy.timeout())
		return &deadline, nil
	}
	var previous modelRouteAttempt
	var deadline *time.Time
	var reason, state string
	err := op.row(`SELECT route_attempt,route_key,route_deadline,reason_code,state FROM gateway_model_ledger
		WHERE attempt_id=$1 AND request_id=$2 ORDER BY route_attempt DESC LIMIT 1`, a.ID, key.RequestID).
		Scan(&previous.Sequence, &previous.RouteKey, &deadline, &reason, &state)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errState
	}
	if err != nil {
		return nil, err
	}
	if key.Sequence > maxModelRouteAttempts || previous.Sequence+1 != key.Sequence || deadline == nil ||
		!op.now.Before(*deadline) || state != ledgerReleased || !fallbackReason(reason) ||
		!slices.Contains(policy.nextKeys(a.ModelRoute, previous.RouteKey), key.RouteKey) {
		return nil, errState
	}
	return deadline, nil
}

func fallbackReason(reason string) bool {
	return reason == modelmeter.ProviderConnectFailed || reason == modelmeter.RouteCoolingDown
}
