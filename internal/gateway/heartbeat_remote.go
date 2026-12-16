package gateway

import (
	"cmp"
	"context"
	"database/sql"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Only the immutable approved route may supply runtime evidence. Recheck
// the host policy on reads too, even if a different Gateway sampled it.
const remoteHealthRoute = `
 FROM gateway_remote_agents r
 JOIN gateway_company_agents a ON a.id=r.agent_id AND a.enabled AND a.deleted_at IS NULL
 JOIN gateway_remote_revisions v ON (v.agent_id,v.revision)=(r.agent_id,r.approved_revision)
 AND (v.card_url,v.credential_ref,v.connection_mode,v.timeout_seconds,v.cost_policy_id)
 IS NOT DISTINCT FROM (r.card_url,r.credential_ref,r.connection_mode,r.timeout_seconds,r.cost_policy_id)
 AND NOT r.incompatible`

const remoteHealthFields = `v.agent_id,v.revision,v.endpoint,v.card_url,coalesce(v.credential_ref,''),
 v.connection_mode,v.timeout_seconds,v.cost_policy_id,a.pricing_kind,a.price_amount_minor,a.price_currency`

type remoteHealthProbe struct {
	id, endpoint string
	revision     int64
	settings     remoteSettings
	price        AgentPricing
	client       *http.Client
}

func (h *remoteHealthProbe) scan(row scanner, extra ...any) error {
	s := &h.settings
	fields := []any{&h.id, &h.revision, &h.endpoint, &s.CardURL, &s.CredentialRef, &s.ConnectionMode, &s.Timeout, &s.CostPolicyID, &h.price.Kind, &h.price.AmountMinor, &h.price.Currency}
	return row.Scan(append(fields, extra...)...)
}

func (h *remoteHealthProbe) permitted(config RemoteConfig) bool {
	t, err := config.target(h.settings)
	u, parseErr := url.Parse(h.endpoint)
	if err != nil || t.Pricing != h.price || !slices.Contains(t.AllowedEndpoints, h.endpoint) ||
		parseErr != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.String() != h.endpoint ||
		strings.ContainsAny(h.endpoint, "?#") || h.endpoint == h.settings.CardURL {
		return false
	}
	h.client = t.Client
	return true
}

// HEAD has no A2A operation or body. A generic 200, an intermediary's
// cached response, or a transport failure cannot attest liveness or outage.
func (h remoteHealthProbe) sample(ctx context.Context) (string, time.Duration) {
	nonce, err := randomID("")
	if err != nil {
		return "", 0
	}
	ctx, cancel := context.WithTimeout(ctx, min(time.Duration(h.settings.Timeout)*time.Second, 5*time.Second))
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, h.endpoint, nil)
	if err != nil {
		return "", 0
	}
	req.Header.Set("Cache-Control", "no-store")
	req.Header.Set("Corgi-Health-Nonce", nonce)
	client := *h.client
	client.Jar = nil
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return "", 0
	}
	defer resp.Body.Close()
	field := func(name string) string {
		values := resp.Header.Values(name)
		if len(values) != 1 {
			return ""
		}
		return values[0]
	}
	if ctx.Err() != nil || resp.StatusCode != http.StatusOK || field("Corgi-Health-Nonce") != nonce {
		return "", 0
	}
	ttl, err := strconv.ParseUint(field("Corgi-Health-Ttl"), 10, 32)
	if err != nil || ttl == 0 {
		return "", 0
	}
	state := field("Corgi-Health")
	switch state {
	case "ready", "busy", "offline":
		return state, time.Duration(min(ttl, 30)) * time.Second
	}
	return "", 0
}

func (op *operation) remoteRuntimeEvidence(p Project, agentID string) (runtimeEvidence, error) {
	e := runtimeEvidence{online: "unknown"}
	if p.WorkspaceID != op.actor.WorkspaceID || p.ID != op.actor.ProjectID || p.Status != projectActive {
		return e, nil
	}
	var h remoteHealthProbe
	var last sql.NullTime
	var sampled, until time.Time
	var state string
	var key schedulingKeyLimit
	key.lineageID = op.actor.keyLineageID
	err := h.scan(op.row(`SELECT `+remoteHealthFields+`,h.state,h.sampled_at,h.valid_until,h.last_online_at,
 coalesce((SELECT max_concurrency FROM gateway_key_lineages WHERE workspace_id=$5 AND lineage_id=$4),0)`+remoteHealthRoute+`
 JOIN gateway_remote_health h ON (h.agent_id,h.revision)=(v.agent_id,v.revision) AND h.sampled_at IS NOT NULL
 JOIN gateway_agent_grants g ON g.agent_id=a.id AND g.enabled AND g.workspace_id=$1
 JOIN gateway_project_agents x ON (x.workspace_id,x.project_id,x.agent_id,x.remote_revision)=($1,$2,v.agent_id,v.revision)
 JOIN gateway_workspaces w ON w.id=x.workspace_id AND w.status='active'
 JOIN gateway_projects p ON (p.workspace_id,p.id)=(w.id,x.project_id) AND p.status='active'
 WHERE a.id=$3 AND p.policy->'capabilities' ? a.capability`, p.WorkspaceID, p.ID, agentID, key.lineageID, cmp.Or(op.actor.sourceWorkspaceID, p.WorkspaceID)), &state, &sampled, &until, &last, &key.limit)
	if err == sql.ErrNoRows {
		return e, nil
	}
	if err != nil {
		return e, err
	}
	if !h.permitted(op.gateway.remoteConfig) || sampled.After(op.now) {
		return e, nil
	}
	e.last = last.Time
	if !op.now.Before(until) {
		return e, nil
	}
	e.until = until
	if state == "offline" {
		e.online = "offline"
		return e, nil
	}
	e.online = "online"
	if state == "ready" {
		reason, err := op.remoteCapacityBlocker(p, key, "")
		if err != nil {
			return runtimeEvidence{}, err
		}
		e.ready = reason == ""
	}
	return e, nil
}
