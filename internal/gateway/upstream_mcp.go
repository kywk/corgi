package gateway

import (
	"database/sql"
	"errors"
)

// markToolGrantUsed replaces the final UPDATE in consumeGrant, after its
// lineage, lease, policy, tool and argument checks. The review and Workspace
// grant stay locked until the consumption transaction commits. No network I/O
// takes place inside that transaction.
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
