package gateway

import "time"

const machineCredentialTTL = 365 * 24 * time.Hour

type credentialLifetime struct {
	ExpiresAt *time.Time `json:"expires_at"`
}

func credentialExpiry(now time.Time, requested *time.Time) (time.Time, error) {
	if requested == nil {
		return now.Add(machineCredentialTTL), nil
	}
	expires := requested.UTC().Truncate(time.Microsecond)
	if !expires.After(now) {
		return time.Time{}, invalid("expires_at must be in the future")
	}
	return expires, nil
}

type NodeCredential struct {
	ID         string     `json:"id"`
	NodeID     string     `json:"node_id"`
	Purpose    string     `json:"purpose"`
	IssuedAt   *time.Time `json:"issued_at"`
	ExpiresAt  *time.Time `json:"expires_at"`
	RevokedAt  *time.Time `json:"revoked_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
}

const nodeCredentialFields = `id,node_id,purpose,issued_at,expires_at,revoked_at,last_used_at`

func scanNodeCredential(row scanner) (NodeCredential, error) {
	var c NodeCredential
	err := row.Scan(&c.ID, &c.NodeID, &c.Purpose, &c.IssuedAt, &c.ExpiresAt, &c.RevokedAt, &c.LastUsedAt)
	asUTC(c.IssuedAt)
	asUTC(c.ExpiresAt)
	asUTC(c.RevokedAt)
	asUTC(c.LastUsedAt)
	return c, missing(err)
}

func (op *operation) checkCredentialNode() (string, error) {
	var id string
	err := op.row("SELECT id FROM gateway_nodes WHERE id=$1", op.request.PathValue("node_id")).Scan(&id)
	op.event.NodeID = id
	return id, missing(err)
}

func listNodeCredentials(op *operation) (reply, error) {
	nodeID, err := op.checkCredentialNode()
	if err != nil {
		return reply{}, err
	}
	rows, err := op.rows("SELECT "+nodeCredentialFields+` FROM gateway_node_credentials
		WHERE node_id=$1 ORDER BY issued_at NULLS FIRST,id`, nodeID)
	if err != nil {
		return reply{}, err
	}
	items, err := collect(rows, scanNodeCredential)
	return respond(200, map[string][]NodeCredential{"credentials": items}), err
}

func (op *operation) saveNodeCredential(nodeID, token string, expiry *time.Time) (NodeCredential, error) {
	expires, err := credentialExpiry(op.now, expiry)
	if err != nil {
		return NodeCredential{}, err
	}
	id, err := randomID("node-credential-")
	if err != nil {
		return NodeCredential{}, err
	}
	c, err := scanNodeCredential(op.row(`INSERT INTO gateway_node_credentials
		(id,node_id,token_hash,issued_at,expires_at) VALUES ($1,$2,$3,$4,$5) RETURNING `+nodeCredentialFields,
		id, nodeID, tokenHash(token), op.now, expires))
	if err == nil {
		op.event.CredentialID = id
	}
	return c, err
}

func issueNodeCredential(op *operation) (reply, error) {
	nodeID, err := op.checkCredentialNode()
	if err != nil {
		return reply{}, err
	}
	return op.issueNodeCredential(nodeID)
}

func rotateNodeCredential(op *operation) (reply, error) {
	nodeID := op.request.PathValue("node_id")
	id := op.request.PathValue("credential_id")
	var revoked *time.Time
	if err := op.row("SELECT revoked_at FROM gateway_node_credentials WHERE node_id=$1 AND id=$2",
		nodeID, id).Scan(&revoked); err != nil {
		return reply{}, missing(err)
	}
	if revoked != nil {
		return reply{}, errState
	}
	op.event.NodeID, op.event.ReasonCode = nodeID, "rotated"
	return op.issueNodeCredential(nodeID)
}

func (op *operation) issueNodeCredential(nodeID string) (reply, error) {
	var body credentialLifetime
	if err := decode(op.request, &body, true); err != nil {
		return reply{}, err
	}
	token, err := randomID("gw_node_")
	if err != nil {
		return reply{}, err
	}
	credential, err := op.saveNodeCredential(nodeID, token, body.ExpiresAt)
	return respond(201, struct {
		Credential NodeCredential `json:"credential"`
		Token      string         `json:"token"`
	}{credential, token}), err
}

func revokeNodeCredential(op *operation) (reply, error) {
	nodeID := op.request.PathValue("node_id")
	id := op.request.PathValue("credential_id")
	var found string
	if err := op.row(`UPDATE gateway_node_credentials SET revoked_at=COALESCE(revoked_at,$3)
		WHERE node_id=$1 AND id=$2 RETURNING id`, nodeID, id, op.now).Scan(&found); err != nil {
		return reply{}, missing(err)
	}
	op.event.NodeID, op.event.CredentialID, op.event.ReasonCode = nodeID, found, "revoked"
	// A session that authenticated with this credential ends with 4001/401.
	if err := op.notifyNode(nodeID, WakePolicy); err != nil {
		return reply{}, err
	}
	return respond(204, nil), nil
}
