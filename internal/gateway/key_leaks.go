package gateway

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
)

var keyLeakSourceCredential = regexp.MustCompile(`(?:` + projectKeyPrefix + `|gw_node_)[A-Za-z0-9_-]{43,}`)

type keyLeakResult struct {
	Matched   bool   `json:"matched"`
	KeyID     string `json:"key_id,omitempty"`
	ProjectID string `json:"project_id,omitempty"`
}

func (g *Gateway) keyLeakRoutes() {
	g.route("POST /v1/admin/security/leaked-tokens", PermissionKeyLeakReport, PermissionKeyLeakReport, reportKeyLeak)
}

func reportKeyLeak(op *operation) (reply, error) {
	var body struct {
		Token  string `json:"token"`
		Source string `json:"source"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if body.Token == "" || body.Source == "" || strings.ContainsRune(body.Source, 0) {
		return reply{}, invalid("Provide a credential and a report source")
	}
	hash := tokenHash(body.Token)
	source := body.Source
	if strings.Contains(source, body.Token) || keyLeakSourceCredential.MatchString(source) {
		source = "[redacted]"
	}
	// Store the report metadata in the existing audit reason field.
	detail, err := json.Marshal(struct {
		Source          string `json:"source"`
		TokenHashPrefix string `json:"token_hash_prefix"`
	}{source, hex.EncodeToString(hash[:4])})
	if err != nil {
		return reply{}, err
	}
	op.event.Reason = string(detail)

	var key ProjectKey
	if validProjectKeyV2(body.Token) {
		key, err = scanKey(op.row(`SELECT `+keyFields+` FROM gateway_keys WHERE token_hash=$1 FOR UPDATE`, hash))
		if err != nil && !errors.Is(err, errNotFound) {
			return reply{}, err
		}
	}
	if key.ID == "" {
		op.event.ReasonCode = "unmatched"
		return respond(http.StatusOK, keyLeakResult{}), nil
	}
	if err := op.authorizeKeyLeak(key); err != nil {
		return reply{}, err
	}
	if key.RevokedAt == nil {
		if _, err := op.exec(`UPDATE gateway_keys SET revoked_at=$3 WHERE workspace_id=$1 AND project_id=$2 AND id=$4`,
			key.WorkspaceID, key.ProjectID, op.now, key.ID); err != nil {
			return reply{}, err
		}
		if err := op.emit(key.governanceEvent("key.leaked", map[string]string{"source": source})); err != nil {
			return reply{}, err
		}
		if err := op.expire(); err != nil {
			return reply{}, err
		}
	}
	op.event.WorkspaceID, op.event.ProjectID, op.event.CredentialID, op.event.ReasonCode = key.WorkspaceID, key.ProjectID, key.ID, "leaked"
	return respond(http.StatusOK, keyLeakResult{Matched: true, KeyID: key.ID, ProjectID: key.ProjectID}), nil
}

func (op *operation) authorizeKeyLeak(key ProjectKey) error {
	return op.authorize(PermissionKeyLeakReport, Scope{WorkspaceID: key.WorkspaceID, ProjectID: key.ProjectID})
}
