package gateway

import (
	"bytes"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/lib/pq"
	"github.com/whippet/corgi/internal/agentresources"
)

type AgentResourcePolicy struct {
	ResourceID       string                      `json:"resource_id"`
	Revision         int64                       `json:"revision"`
	PreviousRevision int64                       `json:"previous_revision"`
	DraftVersion     int64                       `json:"draft_version,omitempty"`
	ETag             string                      `json:"etag"`
	Settings         agentResourcePolicySettings `json:"settings"`
	Author           *Actor                      `json:"author,omitempty"`
	PublishedBy      *Actor                      `json:"published_by,omitempty"`
	PublishedAt      *time.Time                  `json:"published_at,omitempty"`
	Reason           string                      `json:"reason,omitempty"`
	Review           *agentResourcePolicyReview  `json:"review,omitempty"`
}

func (p AgentResourcePolicy) RuleForProject(scope Scope) agentresources.PlatformPolicyRule {
	return p.Settings.RuleForProject(scope.WorkspaceID, scope.ProjectID)
}

// DraftVersion is the last allocated draft version, even after publication
// closes the draft.
type storedAgentResourcePolicy struct {
	AgentResourcePolicy
	DraftVersion int64
}

func implicitAgentResourcePolicy(resourceID string) AgentResourcePolicy {
	rules := agentresources.PlatformPolicyRules{
		Baseline:                 agentresources.PlatformPolicyRule{State: agentresources.PlatformPolicyBlocked},
		ProjectOverrides:         []agentresources.PlatformPolicyProjectOverride{},
		ClearEmergencyDisableIDs: []string{},
	}
	return AgentResourcePolicy{ResourceID: resourceID, Settings: agentResourcePolicySettings{PlatformPolicyRules: rules}}
}

// loadAgentResourcePolicy reads governance state in the caller's transaction.
func (op *operation) loadAgentResourcePolicy(resourceID string, includeCases bool) (storedAgentResourcePolicy, error) {
	p := storedAgentResourcePolicy{AgentResourcePolicy: implicitAgentResourcePolicy(resourceID)}
	var revision int64
	err := op.row(`SELECT COALESCE(c.revision,0),COALESCE(c.draft_version,0)
		FROM gateway_agent_resources r LEFT JOIN gateway_agent_resource_policy_current c ON c.resource_id=r.id
		WHERE r.id=$1 AND r.workspace_id IS NULL`, resourceID).Scan(&revision, &p.DraftVersion)
	if err != nil {
		return p, missing(err)
	}
	if revision != 0 {
		p.AgentResourcePolicy, err = op.loadAgentResourcePolicyRevision(resourceID, revision, includeCases)
	}
	return p, err
}

const agentResourcePolicyVersionFields = `v.resource_id,v.revision,COALESCE(v.previous_revision,0),v.draft_version,
	v.baseline,v.clear_emergency_disable_ids,v.author,v.published_by,v.published_at,v.reason,v.review,
	COALESCE((SELECT jsonb_agg(jsonb_build_object('workspace_id',x.workspace_id,'project_id',x.project_id,'rule',x.rule) ORDER BY x.workspace_id COLLATE "C",x.project_id COLLATE "C")
		FROM gateway_agent_resource_policy_project_overrides x WHERE x.resource_id=v.resource_id AND x.policy_revision=v.revision),'[]')`

func scanAgentResourcePolicyVersion(row scanner) (AgentResourcePolicy, error) {
	var p AgentResourcePolicy
	var baseline, overrides, author, publisher, review, cases []byte
	err := row.Scan(&p.ResourceID, &p.Revision, &p.PreviousRevision, &p.DraftVersion,
		&baseline, pq.Array(&p.Settings.ClearEmergencyDisableIDs), &author, &publisher, &p.PublishedAt, &p.Reason, &review, &overrides, &cases)
	if err != nil {
		return p, missing(err)
	}
	asUTC(p.PublishedAt)
	return p, decodeAgentResourcePolicyColumns(
		policyJSONColumn{baseline, &p.Settings.Baseline},
		policyJSONColumn{overrides, &p.Settings.ProjectOverrides},
		policyJSONColumn{author, &p.Author},
		policyJSONColumn{publisher, &p.PublishedBy},
		policyJSONColumn{review, &p.Review},
		policyJSONColumn{cases, &p.Settings.PlatformCases},
	)
}

func (op *operation) loadAgentResourcePolicyRevision(resourceID string, revision int64, includeCases bool) (AgentResourcePolicy, error) {
	return scanAgentResourcePolicyVersion(op.row(`SELECT `+agentResourcePolicyVersionFields+`,CASE WHEN $3 THEN v.platform_cases END
		FROM gateway_agent_resource_policy_versions v WHERE v.resource_id=$1 AND v.revision=$2`, resourceID, revision, includeCases))
}

type policyJSONColumn struct {
	data   []byte
	target any
}

func decodeAgentResourcePolicyColumns(columns ...policyJSONColumn) error {
	for _, column := range columns {
		if len(column.data) > 0 {
			if err := json.Unmarshal(column.data, column.target); err != nil {
				return err
			}
		}
	}
	return nil
}

type agentResourcePolicyEndpoint func(*operation, storedAgentResource) (reply, error)

func (g *Gateway) agentResourcePolicyRoutes() {
	g.route("GET /v1/admin/agent-resources/{resource_id}/policy", gateSession, "", agentResourcePolicyAccess(false, getAgentResourcePolicy))
	g.route("GET /v1/admin/agent-resources/{resource_id}/policy/revisions", gateSession, "", agentResourcePolicyAccess(false, listAgentResourcePolicyRevisions))
	g.route("GET /v1/admin/agent-resources/{resource_id}/policy/revisions/{revision}", gateSession, "", agentResourcePolicyAccess(false, getAgentResourcePolicyRevision))
	g.route("GET /v1/admin/agent-resources/{resource_id}/policy/draft", gateSession, "", agentResourcePolicyAccess(true, getAgentResourcePolicyDraft))
	g.route("PUT /v1/admin/agent-resources/{resource_id}/policy/draft", workbenchAgentWrite, "agent_resource_policy.draft.update", agentResourcePolicyAccess(true, putAgentResourcePolicyDraft))
	g.route("POST /v1/admin/agent-resources/{resource_id}/policy/draft/preflight", workbenchAgentWrite, "", agentResourcePolicyAccess(true, preflightAgentResourcePolicyDraft))
	g.route("GET /v1/admin/agent-resources/{resource_id}/policy/draft/preflight/{preflight_id}/impacts", gateSession, "", agentResourcePolicyAccess(true, listAgentResourcePolicyImpacts))
	g.route("POST /v1/admin/agent-resources/{resource_id}/policy/draft/approve", workbenchAgentWrite, "agent_resource_policy.draft.approve", agentResourcePolicyAccess(true, approveAgentResourcePolicyDraft))
	g.route("POST /v1/admin/agent-resources/{resource_id}/policy/draft/reject", workbenchAgentWrite, "agent_resource_policy.draft.reject", agentResourcePolicyAccess(true, rejectAgentResourcePolicyDraft))
	g.route("POST /v1/admin/agent-resources/{resource_id}/policy/publish", workbenchAgentWrite, "agent_resource_policy.publish", agentResourcePolicyAccess(true, publishAgentResourcePolicy))
	g.route("POST /v1/admin/agent-resources/{resource_id}/policy/emergency-disable", workbenchAgentWrite, "agent_resource_policy.emergency_disable", agentResourcePolicyAccess(true, disableAgentResourcePolicy))
	g.route("GET /v1/admin/agent-resources/{resource_id}/policy/emergency-disables/{disable_id}", gateSession, "", agentResourcePolicyAccess(false, getAgentResourcePolicyDisable))
}

func agentResourcePolicyAccess(named bool, handle agentResourcePolicyEndpoint) endpoint {
	return func(op *operation) (reply, error) {
		grant, err := op.agentResourcePolicyReadGrant()
		if err != nil {
			return reply{}, err
		}
		resource, err := op.requestedAgentResource("", op.request.Method != http.MethodGet && op.request.Method != http.MethodHead)
		if err != nil {
			return reply{}, err
		}
		if named && (grant.Role != workbenchSuperadmin || !op.namedReleaseActor()) {
			return reply{}, errForbidden
		}
		op.actor.Actor.Role = grant.Role
		op.event.ProjectID = ""
		if op.event.Actor != nil {
			op.event.Actor.Role = grant.Role
		}
		return handle(op, resource)
	}
}

func (op *operation) agentResourcePolicyReadGrant() (RoleAssignment, error) {
	scopeError := errForbidden
	for _, grant := range op.assignmentsWithRole() {
		if grant.Role != workbenchSuperadmin && grant.Role != workbenchAudit {
			continue
		}
		if grant.Scope != (Scope{}) {
			scopeError = errNotFound
			continue
		}
		revoked, err := op.actorRevoked(op.actor.Actor.ID, []string{workbenchAuditRead, workbenchAssign}, Scope{})
		if err != nil {
			return RoleAssignment{}, err
		}
		if !revoked {
			return grant, nil
		}
	}
	return RoleAssignment{}, scopeError
}

func getAgentResourcePolicy(op *operation, resource storedAgentResource) (reply, error) {
	p, err := op.loadAgentResourcePolicy(resource.ResourceID, true)
	return agentResourcePolicyVersionReply(p.AgentResourcePolicy), err
}

func getAgentResourcePolicyRevision(op *operation, resource storedAgentResource) (reply, error) {
	revision, err := releaseRevisionNumber(op.request.PathValue("revision"))
	if err != nil {
		return reply{}, err
	}
	p, err := op.loadAgentResourcePolicyRevision(resource.ResourceID, revision, true)
	return agentResourcePolicyVersionReply(p), err
}

func listAgentResourcePolicyRevisions(op *operation, resource storedAgentResource) (reply, error) {
	query, err := eventQueryValues(op.request.URL.RawQuery, "limit", "before_revision")
	if err != nil {
		return reply{}, err
	}
	limit, err := eventPageLimit(query)
	if err != nil {
		return reply{}, err
	}
	var before int64
	if query.Has("before_revision") {
		before, err = releaseRevisionNumber(query.Get("before_revision"))
		if err != nil {
			return reply{}, err
		}
	}
	rows, err := op.rows(`SELECT `+agentResourcePolicyVersionFields+`,v.platform_cases FROM gateway_agent_resource_policy_versions v
		WHERE v.resource_id=$1 AND ($2::bigint=0 OR v.revision<$2) ORDER BY v.revision DESC LIMIT $3`, resource.ResourceID, before, limit+1)
	if err != nil {
		return reply{}, err
	}
	versions, err := collect(rows, scanAgentResourcePolicyVersion)
	if err != nil {
		return reply{}, err
	}
	var next int64
	if len(versions) > limit {
		versions, next = versions[:limit], versions[limit-1].Revision
	}
	for i := range versions {
		versions[i].ETag = agentResourcePolicyETag(versions[i])
	}
	return respond(http.StatusOK, struct {
		Revisions          []AgentResourcePolicy `json:"revisions"`
		NextBeforeRevision int64                 `json:"next_before_revision,omitempty"`
	}{versions, next}), nil
}

func agentResourcePolicyVersionReply(p AgentResourcePolicy) reply {
	p.ETag = agentResourcePolicyETag(p)
	out := respond(http.StatusOK, p)
	out.headers = map[string]string{"ETag": p.ETag}
	return out
}

func agentResourcePolicyETag(value any) string {
	return `"` + hex.EncodeToString(jsonHash(value)) + `"`
}

func decodeAgentResourcePolicy(r *http.Request, value any) error {
	if r.Body == nil {
		return invalid("Expected a JSON object")
	}
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return invalid("Could not read JSON body")
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	if err := decode(r, value, false); err != nil {
		return err
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	return checkAgentResourcePolicyJSON(d, 0, false)
}

func checkAgentResourcePolicyJSON(d *json.Decoder, depth int, syntheticInput bool) error {
	token, err := d.Token()
	if err != nil || token == nil && !syntheticInput || depth > 16 {
		return invalid("Invalid policy JSON value")
	}
	switch token {
	case json.Delim('{'):
		fields := map[string]bool{}
		for d.More() {
			key, err := d.Token()
			field, ok := key.(string)
			if err != nil || !ok || !syntheticInput && field != strings.ToLower(field) || fields[field] {
				return invalid("Invalid or repeated policy JSON field")
			}
			fields[field] = true
			if err := checkAgentResourcePolicyJSON(d, depth+1, syntheticInput || field == "input"); err != nil {
				return err
			}
		}
	case json.Delim('['):
		for d.More() {
			if err := checkAgentResourcePolicyJSON(d, depth+1, syntheticInput); err != nil {
				return err
			}
		}
	default:
		return nil
	}
	if _, err := d.Token(); err != nil {
		return invalid("Invalid policy JSON value")
	}
	return nil
}

// Keep the policy's independent revision namespace out of the resource body
// retention pass, while using the existing B1 actor/path/operation receipt key.
func (op *operation) idempotentAgentResourcePolicy(resourceID, key string, value any, write func() (reply, error)) (reply, error) {
	if !validID(key) {
		return reply{}, invalidAgentResourceField("/idempotency_key", "Invalid idempotency_key")
	}
	args := []any{op.actor.Actor.ID, op.request.Method, op.request.URL.Path, key}
	hash := jsonHash(value)
	var priorHash, payload []byte
	var status int
	err := op.row(`SELECT request_hash,response_status,response_body FROM gateway_agent_resource_policy_operations
		WHERE actor_id=$1 AND method=$2 AND path=$3 AND idempotency_key=$4`, args...).Scan(&priorHash, &status, &payload)
	if err == nil {
		if !bytes.Equal(hash, priorHash) {
			return reply{}, errConflict
		}
		op.event.Action = ""
		out := respond(status, json.RawMessage(payload))
		var value struct {
			ETag string `json:"etag"`
		}
		if err := json.Unmarshal(payload, &value); err != nil {
			return reply{}, err
		}
		if value.ETag != "" {
			out.headers = map[string]string{"ETag": value.ETag}
		}
		return out, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return reply{}, err
	}
	out, err := write()
	if err != nil {
		return reply{}, err
	}
	payload, err = json.Marshal(out.body)
	if err != nil {
		return reply{}, err
	}
	args = append(args, resourceID, hash, out.status, payload)
	if _, err := op.exec(`INSERT INTO gateway_agent_resource_policy_operations
		(actor_id,method,path,idempotency_key,resource_id,request_hash,response_status,response_body)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, args...); err != nil {
		return reply{}, err
	}
	out.body = json.RawMessage(payload)
	return out, nil
}
