package gateway

import (
	"database/sql"
	"errors"
	"net/http"
	"slices"
)

func (g *Gateway) upstreamMCPRoutes() {
	const path = "/v1/admin/workspaces/{workspace_id}/projects/{project_id}/agents/{agent_id}/mcp-tools/{tool_id}"
	g.route("PUT "+path, workbenchPlatformPolicyWrite, "mcp_tool.approve", reviewMCPTool)
	g.route("DELETE "+path, workbenchPlatformPolicyWrite, "mcp_tool.revoke", reviewMCPTool)
}

func reviewMCPTool(op *operation) (reply, error) {
	s, err := op.managedWorkspaceAgent()
	if err != nil {
		return reply{}, err
	}
	tool := op.request.PathValue("tool_id")
	if !validID(tool) {
		return reply{}, invalid("Invalid tool_id")
	}
	op.event.ToolID = tool
	if op.request.Method == http.MethodDelete {
		// Keep the row so a revoked tool cannot be redeemed as a callback.
		err = op.row(`UPDATE gateway_mcp_tools SET revoked_at=COALESCE(revoked_at,$5)
 WHERE workspace_id=$1 AND project_id=$2 AND agent_id=$3 AND tool_id=$4 RETURNING tool_id`,
			s.WorkspaceID, s.ProjectID, s.AgentID, tool, op.now).Scan(&tool)
		return respond(http.StatusNoContent, nil), missing(err)
	}
	var body struct {
		Digest string `json:"binding_sha256"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if !agentResourceDigestPattern.MatchString(body.Digest) {
		return reply{}, invalid("Invalid binding_sha256")
	}
	if s.Agent.Kind != "managed" || !s.grantEnabled || !s.Agent.Enabled || !slices.Contains(s.Agent.Tools, tool) {
		return reply{}, errPolicy
	}
	_, err = op.exec(`INSERT INTO gateway_mcp_tools(workspace_id,project_id,agent_id,tool_id,binding_sha256,approved_by,approved_at)
 VALUES ($1,$2,$3,$4,$5,$6,$7)
 ON CONFLICT (workspace_id,project_id,agent_id,tool_id) DO UPDATE SET
 binding_sha256=EXCLUDED.binding_sha256,approved_by=EXCLUDED.approved_by,approved_at=EXCLUDED.approved_at,revoked_at=NULL`,
		s.WorkspaceID, s.ProjectID, s.AgentID, tool, body.Digest, op.actor.Actor.ID, op.now)
	return respond(http.StatusNoContent, nil), err
}

// Keep the review and Workspace grant locked until consumption commits.
func (op *operation) markToolGrantUsed(t taskState, attemptID, id, tool, digest string) error {
	var approved, reviewer string
	var active bool
	err := op.row(`SELECT b.binding_sha256,b.approved_by,b.revoked_at IS NULL AND g.enabled
 FROM gateway_mcp_tools b JOIN gateway_agent_grants g USING(workspace_id,agent_id)
 WHERE b.workspace_id=$1 AND b.project_id=$2 AND b.agent_id=$3 AND b.tool_id=$4
 FOR SHARE OF b,g`, t.WorkspaceID, t.ProjectID, t.AgentID, tool).Scan(&approved, &reviewer, &active)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		// Only non-MCP tools may be consumed without a binding.
		if digest != "" {
			return errPolicy
		}
	case err != nil:
		return err
	case !active || digest != approved:
		op.recordTaskPolicyRevocation()
		return errPolicy
	}
	result, err := op.exec(`UPDATE gateway_tool_grants SET used_at=$2,
 mcp_binding_sha256=NULLIF($3,''),mcp_approved_by=NULLIF($4,'')
 WHERE id=$1 AND attempt_id=$5 AND tool_id=$6 AND used_at IS NULL AND expires_at>$2`,
		id, op.now, digest, reviewer, attemptID, tool)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return errState
	}
	return nil
}
