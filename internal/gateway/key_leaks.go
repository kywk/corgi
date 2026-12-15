package gateway

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
)

var keyLeakSourceCredential = regexp.MustCompile(`(?:` + projectKeyPrefix + `|` + projectLivePrefix + `|gw_node_)[A-Za-z0-9_-]{43,}`)

type keyLeakResult struct {
	Matched   bool   `json:"matched"`
	KeyID     string `json:"keyId,omitempty"`
	LineageID string `json:"lineageId,omitempty"`
}

func (g *Gateway) keyLeakRoutes() {
	g.route("POST /v1/admin/security/leaked-tokens", PermissionKeyLeakReport, PermissionKeyLeakReport, reportKeyLeak)
}

func reportKeyLeak(op *operation) (reply, error) {
	if !op.namedReleaseActor() {
		return reply{}, errForbidden
	}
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
		err = missing(op.row(`SELECT id,workspace_id,lineage_id,revoked_at FROM gateway_keys WHERE token_hash=$1`, hash).Scan(&key.ID, &key.WorkspaceID, &key.LineageID, &key.RevokedAt))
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
		if _, err := op.revokeProjectKey(key, "leaked"); err != nil {
			return reply{}, err
		}
		if err := op.emit(key.governanceEvent("key.leaked", map[string]string{"source": source})); err != nil {
			return reply{}, err
		}
	}
	op.event.WorkspaceID, op.event.ResourceID, op.event.CredentialID, op.event.ReasonCode = key.WorkspaceID, key.LineageID, key.ID, "leaked"
	return respond(http.StatusOK, keyLeakResult{Matched: true, KeyID: key.ID, LineageID: key.LineageID}), nil
}

func (op *operation) authorizeKeyLeak(key ProjectKey) error {
	if err := op.authorize(PermissionKeyLeakReport, Scope{WorkspaceID: key.WorkspaceID}); err != nil {
		return err
	}
	head, err := op.lineage(key.WorkspaceID, key.LineageID)
	if err != nil {
		return err
	}
	if !op.coversGrants(PermissionKeyLeakReport, key.WorkspaceID, head.Grants) {
		return errNotFound
	}
	return nil
}
