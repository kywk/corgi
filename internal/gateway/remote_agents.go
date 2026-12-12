package gateway

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// RemoteConfig is keyed by exact Card URL. Clients are provisioned by the
// host, including TLS, credential injection and (for connector) routing.
type RemoteConfig map[string]RemoteTarget

type RemoteTarget struct {
	Client           *http.Client
	AllowedEndpoints []string
	CredentialRef    string
	ConnectionMode   string
	CostPolicyID     string
	Pricing          AgentPricing
}

type remoteSettings struct {
	CardURL        string `json:"card_url"`
	CredentialRef  string `json:"credential_ref"`
	ConnectionMode string `json:"connection_mode"`
	Timeout        int    `json:"timeout_seconds"`
	CostPolicyID   string `json:"cost_policy_id"`
}

func (c RemoteConfig) target(r remoteSettings) (RemoteTarget, error) {
	t, ok := c[r.CardURL]
	u, err := url.Parse(r.CardURL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.ContainsAny(r.CardURL, "?#") || u.String() != r.CardURL ||
		(r.ConnectionMode != "direct" && r.ConnectionMode != "connector") || r.Timeout < 1 || r.Timeout > 300 ||
		!validID(r.CostPolicyID) || (r.CredentialRef != "" && !validID(r.CredentialRef)) {
		return RemoteTarget{}, invalid("Invalid remote configuration")
	}
	if !ok || t.Client == nil || len(t.AllowedEndpoints) == 0 || t.CredentialRef != r.CredentialRef || t.ConnectionMode != r.ConnectionMode || t.CostPolicyID != r.CostPolicyID || !t.Pricing.valid() {
		return RemoteTarget{}, errForbidden
	}
	if (r.ConnectionMode == "connector" || r.CredentialRef != "") && (t.Client.Transport == nil || t.Client.Transport == http.DefaultTransport) {
		return RemoteTarget{}, errForbidden
	}
	return t, nil
}

func (g *Gateway) remoteAgentRoutes() {
	g.mux.HandleFunc("POST /v1/admin/company-agents/{agent_id}/sync", routeHandler(g.syncRemoteAgent))
	g.route("POST /v1/admin/company-agents/{agent_id}/approve", workbenchPlatformPolicyWrite, "company_agent.approve", approveRemoteAgent)
	g.route("GET /v1/admin/workspaces/{workspace_id}/agent-grants/{agent_id}", workbenchProviderGrantWrite, "", getRemoteGrant)
	g.route("PUT /v1/admin/workspaces/{workspace_id}/agent-grants/{agent_id}", workbenchProviderGrantWrite, "agent_grant.put", putRemoteGrant)
}

func catalogView(a CompanyAgent) any {
	if a.Kind != "remote" {
		return a
	}
	return remoteSummary(a)
}

func remoteSummary(a CompanyAgent) map[string]any {
	return map[string]any{"kind": a.Kind, "id": a.ID, "name": a.Name, "capability": a.Capability, "enabled": a.Enabled, "revision": a.Revision, "pricing": a.Pricing}
}

func assignmentView(s WorkspaceAgentAssignment) any {
	if s.Agent.Kind != "remote" {
		return s
	}
	return map[string]any{"kind": "remote", "workspace_id": s.WorkspaceID, "project_id": s.ProjectID, "agent_id": s.AgentID, "revision": s.Revision, "remote_revision": s.RemoteRevision, "grant_enabled": s.grantEnabled, "agent": remoteSummary(s.Agent)}
}

func createRemoteAgent(op *operation) (reply, error) {
	if !op.namedReleaseActor() {
		return reply{}, errForbidden
	}
	var b struct {
		ID         string         `json:"id"`
		Kind       string         `json:"kind"`
		Name       string         `json:"name"`
		Capability string         `json:"capability"`
		Enabled    *bool          `json:"enabled"`
		Remote     remoteSettings `json:"remote"`
	}
	if err := decode(op.request, &b, false); err != nil {
		return reply{}, err
	}
	if b.Capability == "" {
		b.Capability = b.ID
	}
	if !validID(b.ID) || !validID(b.Capability) || !validLabel(b.Name, 256) || b.Enabled == nil {
		return reply{}, invalid("Invalid remote agent")
	}
	op.event.AgentID = b.ID
	r := b.Remote
	t, err := op.gateway.remoteConfig.target(r)
	if err != nil {
		return reply{}, err
	}
	if err := op.requireDirectReleaseWrite(ReleaseTarget{AgentID: b.ID}); err != nil {
		return reply{}, err
	}
	res, err := op.exec(`INSERT INTO gateway_company_agents(id,kind,name,enabled,capability,pricing_kind,price_amount_minor,price_currency)
 VALUES ($1,'remote',$2,$3,$4,$5,$6,$7) ON CONFLICT DO NOTHING`, b.ID, b.Name, *b.Enabled, b.Capability, t.Pricing.Kind, t.Pricing.AmountMinor, t.Pricing.Currency)
	if err != nil {
		return reply{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return reply{}, errState
	}
	_, err = op.exec(`INSERT INTO gateway_remote_agents(agent_id,card_url,credential_ref,connection_mode,timeout_seconds,cost_policy_id)
 VALUES ($1,$2,NULLIF($3,''),$4,$5,$6)`, b.ID, r.CardURL, r.CredentialRef, r.ConnectionMode, r.Timeout, r.CostPolicyID)
	if err != nil {
		return reply{}, err
	}
	return op.remoteAfterWrite(b.ID, 201)
}

func updateRemoteEnabled(op *operation, a CompanyAgent) (reply, error) {
	if !op.namedReleaseActor() {
		return reply{}, errForbidden
	}
	var b struct {
		Enabled *bool `json:"enabled"`
	}
	if err := decode(op.request, &b, false); err != nil {
		return reply{}, err
	}
	if b.Enabled == nil {
		return reply{}, invalid("enabled is required")
	}
	if _, err := op.exec("UPDATE gateway_company_agents SET enabled=$2 WHERE id=$1", a.ID, *b.Enabled); err != nil {
		return reply{}, err
	}
	return op.remoteAfterWrite(a.ID, 200)
}

func (op *operation) remoteAfterWrite(id string, status int) (reply, error) {
	a, err := op.companyAgent(id)
	if err != nil {
		return reply{}, err
	}
	op.event.Revision = a.Revision
	return op.remoteDetail(a, status)
}

func (op *operation) remoteDetail(a CompanyAgent, status int) (reply, error) {
	var detail json.RawMessage
	err := op.row(`SELECT jsonb_build_object('card_url',r.card_url,'credential_configured',r.credential_ref IS NOT NULL,
 'connection_mode',r.connection_mode,'timeout_seconds',r.timeout_seconds,'cost_policy_id',r.cost_policy_id,
 'health',r.health,'sync_status',r.sync_status,'last_success_at',r.last_success_at,'incompatible',r.incompatible,
 'discovered_revision',r.discovered_revision,'approved_revision',r.approved_revision,'approved_by',p.approved_by,
 'candidate',CASE WHEN d.revision IS NOT NULL THEN jsonb_build_object('digest',d.digest,'endpoint',d.endpoint,
 'protocol_version',d.protocol_version,'diff',d.diff,'card',d.capabilities->'card') END)
 FROM gateway_remote_agents r LEFT JOIN gateway_remote_revisions d ON d.agent_id=r.agent_id AND d.revision=r.discovered_revision
 LEFT JOIN gateway_remote_approvals p ON p.agent_id=r.agent_id AND p.revision=r.approved_revision WHERE r.agent_id=$1`, a.ID).Scan(&detail)
	out := remoteSummary(a)
	out["remote"] = detail
	return respond(status, out), missing(err)
}

type remoteGrant struct {
	WorkspaceID string `json:"workspace_id"`
	AgentID     string `json:"agent_id"`
	Enabled     bool   `json:"enabled"`
	Revision    int64  `json:"revision"`
}

func getRemoteGrant(op *operation) (reply, error) {
	w, err := op.pathWorkspace(string(op.gate))
	if err != nil {
		return reply{}, err
	}
	if !op.namedReleaseActor() {
		return reply{}, errForbidden
	}
	id, err := op.companyAgentPathID()
	if err != nil {
		return reply{}, err
	}
	grant := remoteGrant{WorkspaceID: w.ID, AgentID: id}
	// Revision zero is the precondition for the first PUT on a known remote agent.
	err = op.row(`SELECT COALESCE(g.enabled,false),COALESCE(g.revision,0)
 FROM gateway_company_agents a LEFT JOIN gateway_agent_grants g
 ON g.agent_id=a.id AND g.workspace_id=$1
 WHERE a.id=$2 AND a.kind='remote' AND a.deleted_at IS NULL`, w.ID, id).Scan(&grant.Enabled, &grant.Revision)
	return respond(http.StatusOK, grant), missing(err)
}

func putRemoteGrant(op *operation) (reply, error) {
	w, err := op.pathWorkspace(string(op.gate))
	if err != nil {
		return reply{}, err
	}
	id, err := op.companyAgentPathID()
	if err != nil {
		return reply{}, err
	}
	a, err := op.companyAgent(id)
	if err != nil {
		return reply{}, err
	}
	if a.Kind != "remote" {
		return reply{}, errNotFound
	}
	if !op.namedReleaseActor() {
		return reply{}, errForbidden
	}
	var b struct {
		Enabled  *bool  `json:"enabled"`
		Expected *int64 `json:"expected_revision"`
		Reason   string `json:"reason"`
	}
	if err := decode(op.request, &b, false); err != nil {
		return reply{}, err
	}
	if b.Enabled == nil || b.Expected == nil || *b.Expected < 0 || !validLabel(b.Reason, 256) {
		return reply{}, invalid("Invalid grant")
	}
	op.event.Reason = b.Reason
	op.event.PreviousRevision = *b.Expected
	var revision int64
	if *b.Expected == 0 {
		err = op.row(`INSERT INTO gateway_agent_grants(workspace_id,agent_id,enabled,reason,revision)
 VALUES($1,$2,$3,$4,1) ON CONFLICT DO NOTHING RETURNING revision`, w.ID, a.ID, *b.Enabled, b.Reason).Scan(&revision)
	} else {
		err = op.row(`UPDATE gateway_agent_grants SET enabled=$3,reason=$4,revision=revision+1
 WHERE workspace_id=$1 AND agent_id=$2 AND revision=$5 RETURNING revision`, w.ID, a.ID, *b.Enabled, b.Reason, *b.Expected).Scan(&revision)
	}
	if missing(err) == errNotFound {
		return reply{}, errVersion
	}
	op.event.Revision = revision
	return respond(200, remoteGrant{WorkspaceID: w.ID, AgentID: a.ID, Enabled: *b.Enabled, Revision: revision}), err
}

func putRemoteAssignment(op *operation, p Project, a CompanyAgent) (reply, error) {
	var b struct {
		Revision int64 `json:"remote_revision"`
	}
	if err := decode(op.request, &b, false); err != nil {
		return reply{}, err
	}
	if b.Revision <= 0 {
		return reply{}, invalid("remote_revision is required")
	}
	if !op.namedReleaseActor() {
		return reply{}, errForbidden
	}
	if !slices.Contains(p.Policy.Capabilities, a.Capability) {
		return reply{}, errPolicy
	}
	var enabled, compatible bool
	var approved int64
	var endpoint string
	err := op.row(`SELECT g.enabled,NOT r.incompatible AND r.health='healthy',COALESCE(r.approved_revision,0),COALESCE(v.endpoint,'')
 FROM gateway_remote_agents r JOIN gateway_agent_grants g ON g.agent_id=r.agent_id
 LEFT JOIN gateway_remote_revisions v ON v.agent_id=r.agent_id AND v.revision=r.approved_revision
 WHERE g.workspace_id=$1 AND r.agent_id=$2 FOR SHARE OF g,r`, p.WorkspaceID, a.ID).Scan(&enabled, &compatible, &approved, &endpoint)
	if err != nil {
		return reply{}, missing(err)
	}
	if !enabled {
		return reply{}, errPolicy
	}
	if !a.Enabled || !compatible || approved == 0 {
		return reply{}, errState
	}
	if b.Revision != approved {
		return reply{}, errVersion
	}
	probe, err := op.loadRemoteProbe(a)
	if err != nil {
		return reply{}, err
	}
	if !slices.Contains(probe.target.AllowedEndpoints, endpoint) {
		return reply{}, errForbidden
	}
	_, err = op.exec(`INSERT INTO gateway_project_agents(workspace_id,project_id,agent_id,kind,remote_revision,allow_project_customization)
 VALUES ($1,$2,$3,'remote',$4,false) ON CONFLICT(workspace_id,project_id,agent_id) DO UPDATE SET remote_revision=excluded.remote_revision`, p.WorkspaceID, p.ID, a.ID, approved)
	if err != nil {
		return reply{}, err
	}
	s, err := op.workspaceAgent(p.ID, p.WorkspaceID, a.ID)
	op.event.Revision = s.Revision
	return respond(200, assignmentView(s)), err
}
