package scheduler

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/identity"
)

func (e *Engine) AuthenticateNode(ctx context.Context, token string) (NodeKey, error) {
	var n NodeKey
	if token == "" {
		return n, identity.ErrDenied
	}
	hash := sha256.Sum256([]byte(token))
	err := e.DB.QueryRow(ctx, `SELECT workspace_id,node_id FROM scheduler_node_credentials c JOIN scheduler_nodes n USING(workspace_id,node_id) JOIN identity_workspaces w USING(workspace_id)
 WHERE token_hash=$1 AND revoked_at IS NULL AND expires_at>now() AND n.enabled AND w.enabled`, hex.EncodeToString(hash[:])).Scan(&n.WorkspaceID, &n.NodeID)
	if errors.Is(err, pgx.ErrNoRows) {
		return n, identity.ErrDenied
	}
	return n, err
}
