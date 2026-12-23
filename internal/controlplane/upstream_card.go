package controlplane

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/whippet/corgi/internal/catalog"
	connector "github.com/whippet/corgi/internal/connector/a2a"
	"github.com/whippet/corgi/internal/registry"
)

// upstreamCard is the card saved with an Agent. Card names the endpoint the
// Gateway calls. Fetched keeps the card as served, so later checks compare like
// with like even when the endpoint was replaced.
type upstreamCard struct {
	Endpoint, URL, Fetched string
	Card                   json.RawMessage
}

func (h upstreamHandler) resolveInitialCard(ctx context.Context, req createUpstreamReq) (upstreamCard, error) {
	if req.ConnectionMode == "outbound" {
		return upstreamCard{Endpoint: req.Endpoint, Card: json.RawMessage(`{}`)}, nil
	}
	if req.CardURL != "" {
		return h.readCard(ctx, probeReq{CardURL: req.CardURL, AuthType: req.AuthType, AuthConfig: req.AuthConfig, Credential: req.Credential}, req.Endpoint)
	}
	if strings.TrimSpace(req.Endpoint) == "" || !registry.ValidEndpointURL(req.Endpoint, h.cfg.Allowlist) {
		return upstreamCard{}, status(400)
	}
	card, _ := json.Marshal(map[string]any{"name": req.Name, "version": "1.0.0", "supportedInterfaces": []map[string]string{{"url": req.Endpoint, "protocolBinding": "HTTP+JSON", "protocolVersion": "1.0"}}})
	return upstreamCard{Endpoint: req.Endpoint, Card: card}, nil
}

// readCard fetches a card to save. An empty endpoint accepts the advertised one.
func (h upstreamHandler) readCard(ctx context.Context, req probeReq, endpoint string) (upstreamCard, error) {
	found, err := h.discover(ctx, req)
	if err != nil {
		return upstreamCard{}, status(400)
	}
	card, advertised := found.Candidate, found.Candidate.Interfaces[0].URL
	endpoint = strOr(nil, endpoint, advertised)
	if !registry.ValidEndpointURL(endpoint, h.cfg.Allowlist) {
		return upstreamCard{}, status(400)
	}
	out := upstreamCard{Endpoint: endpoint, URL: req.CardURL, Fetched: string(card.Card), Card: card.Card}
	if !slices.ContainsFunc(card.Interfaces, func(i registry.Interface) bool { return i.URL == endpoint }) {
		out.Card = rewriteCardEndpoint(card.Card, advertised, endpoint)
	}
	return out, nil
}

// applyUpdateCard reads the card again when the request names a card URL. The
// stored credential is never sent to that URL: whoever edits the Agent may not
// know the credential and could otherwise have it delivered to any host.
func (h upstreamHandler) applyUpdateCard(ctx context.Context, cur catalog.UpstreamAgent, endpoint string, req updateUpstreamReq, upd *catalog.UpstreamAgentUpdate) error {
	if req.CardURL == nil {
		if cur.ConnectionMode == "direct" && endpoint != cur.Endpoint {
			upd.AgentCard = rewriteCardEndpoint(cur.AgentCard, cur.Endpoint, endpoint)
		}
		return nil
	}
	if cur.ConnectionMode != "direct" {
		return status(400)
	}
	probe := probeReq{CardURL: *req.CardURL}
	if req.Credential.Value != nil && *req.Credential.Value != "" {
		probe.AuthType, probe.Credential = strOr(req.AuthType, cur.AuthType, "none"), *req.Credential.Value
		probe.AuthConfig = nonEmptyJSON(req.AuthConfig, string(cur.AuthConfig))
	}
	card, err := h.readCard(ctx, probe, endpoint)
	if err != nil {
		return err
	}
	upd.AgentCard, upd.CardURL, upd.FetchedCard = card.Card, card.URL, card.Fetched
	return nil
}

func rewriteCardEndpoint(cardRaw json.RawMessage, oldEP, newEP string) json.RawMessage {
	var doc map[string]any
	if len(cardRaw) == 0 || json.Unmarshal(cardRaw, &doc) != nil || doc == nil {
		return nil
	}
	ifaces, _ := doc["supportedInterfaces"].([]any)
	var changed bool
	for _, raw := range ifaces {
		if m, ok := raw.(map[string]any); ok && m["url"] == oldEP {
			m["url"], changed = newEP, true
		}
	}
	if !changed {
		return nil
	}
	out, _ := json.Marshal(doc)
	return out
}

type probeReq struct {
	CardURL, AuthType, Credential string
	AuthConfig                    json.RawMessage
}

func (h upstreamHandler) probe(ctx context.Context, c Command) (any, error) {
	var req probeReq
	if json.Unmarshal(c.Body, &req) != nil || strings.TrimSpace(req.CardURL) == "" {
		return nil, status(400)
	}
	found, err := h.discover(ctx, req)
	if err != nil {
		return map[string]any{"valid": false, "endpoint": "", "agentCard": json.RawMessage(`{}`), "interfaces": []string{}, "extensions": []string{}, "error": err.Error()}, nil
	}
	ifaces, exts := make([]string, 0, len(found.Candidate.Interfaces)), found.Candidate.Extensions
	for _, i := range found.Candidate.Interfaces {
		ifaces = append(ifaces, i.Binding+" "+i.URL)
	}
	if exts == nil {
		exts = []string{}
	}
	return map[string]any{"valid": true, "endpoint": found.Candidate.Interfaces[0].URL, "agentCard": found.Candidate.Card, "interfaces": ifaces, "extensions": exts, "error": nil}, nil
}

func (h upstreamHandler) discover(ctx context.Context, req probeReq) (registry.Discovery, error) {
	var authCfg connector.AuthConfig
	if len(req.AuthConfig) > 0 && json.Unmarshal(req.AuthConfig, &authCfg) != nil {
		return registry.Discovery{}, connector.ErrInvalidAuth
	}
	authCfg.Type, authCfg.Secret = req.AuthType, req.Credential
	client, err := authCfg.WrapClient("probe", h.cfg.ProbeClient, h.cfg.Allowlist, nil)
	if err != nil {
		return registry.Discovery{}, err
	}
	return registry.Remote{CardURL: req.CardURL, Allowlist: h.cfg.Allowlist, Timeout: 10 * time.Second}.Discover(ctx, client, nil)
}

// addCardCheck keeps reporting a difference while the Agent cannot be reached,
// because consumers still depend on the approved card.
func addCardCheck(out map[string]any, c catalog.CardCheck) {
	if c.CheckedAt.IsZero() {
		return
	}
	state := "matched"
	switch {
	case len(c.Changes) > 0:
		state = "drifted"
	case c.Failure != "":
		state = "failed"
	}
	check := map[string]any{"status": state, "revision": c.Version, "checkedAt": c.CheckedAt.UTC(), "changes": append([]string{}, c.Changes...)}
	if c.Failure != "" {
		check["error"] = c.Failure
	}
	out["cardCheck"] = check
}
