package gateway

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
)

var keyLeakSourceCredential = regexp.MustCompile(`(?:` + projectKeyPrefix + `|gw_node_)[A-Za-z0-9_-]{43,}`)

type keyLeakResult struct {
	Matched   bool   `json:"matched"`
	KeyID     string `json:"key_id,omitempty"`
	ProjectID string `json:"project_id,omitempty"`
}

func (g *Gateway) keyLeakRoutes() {
	g.route("POST /v1/admin/security/leaked-tokens", adminSession, PermissionKeyLeakReport, reportKeyLeak)
}

func reportKeyLeak(op *operation) (reply, error) {
	var grants []Grant
	for _, grant := range op.actor.Grants {
		if grant.Role == RolePlatformAdmin || slices.Contains(grant.Permissions, PermissionKeyLeakReport) {
			grants = append(grants, grant)
		}
	}
	if len(grants) == 0 && !op.hasWorkbenchAction(PermissionKeyLeakReport) {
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
	if strings.HasPrefix(body.Token, projectKeyPrefix) {
		key, err = scanKey(op.row(`SELECT `+keyFields+` FROM gateway_keys
			WHERE token_hash=$1 AND (token_format='v1' OR $2) FOR UPDATE`, hash, validProjectKeyV2(body.Token)))
		if err != nil && !errors.Is(err, errNotFound) {
			return reply{}, err
		}
	}
	if key.ID == "" {
		op.event.ReasonCode = "unmatched"
		return respond(http.StatusOK, keyLeakResult{}), nil
	}
	if err := op.authorizeKeyLeak(key, grants); err != nil {
		return reply{}, err
	}
	if key.RevokedAt == nil {
		if _, err := op.exec(`UPDATE gateway_keys SET revoked_at=$2 WHERE id=$1`, key.ID, op.now); err != nil {
			return reply{}, err
		}
		if err := op.emit(governanceEvent{Type: "key.leaked", ProjectID: key.ProjectID, WorkspaceIDs: key.WorkspaceIDs,
			Subject: eventSubject{Kind: "key", ID: key.ID, LineageID: key.LineageID}, Data: map[string]string{"source": source}}); err != nil {
			return reply{}, err
		}
		if err := op.expire(); err != nil {
			return reply{}, err
		}
	}
	op.event.ProjectID, op.event.CredentialID, op.event.ReasonCode = key.ProjectID, key.ID, "leaked"
	return respond(http.StatusOK, keyLeakResult{Matched: true, KeyID: key.ID, ProjectID: key.ProjectID}), nil
}

func (op *operation) authorizeKeyLeak(key ProjectKey, grants []Grant) error {
	if slices.ContainsFunc(op.actor.workbenchAssignments, func(a workbenchAssignment) bool {
		return a.Scope == (workbenchScope{}) && a.allows(PermissionKeyLeakReport)
	}) {
		return nil
	}
	access := workbenchWorkspaceRoute(PermissionKeyLeakReport, RolePlatformAdmin)
	if len(key.WorkspaceIDs) == 0 {
		access = workbenchProjectRoute(PermissionKeyLeakReport, RolePlatformAdmin)
	}
	mapped, err := op.workbenchLegacyGrants(access, key.ProjectID)
	if err != nil {
		return err
	}
	grants = append(grants, mapped...)
	covers := func(scope Scope) bool {
		return slices.ContainsFunc(grants, func(grant Grant) bool { return grant.Scope.covers(scope) })
	}
	if covers(Scope{ProjectID: key.ProjectID}) {
		return nil
	}
	if len(key.WorkspaceIDs) == 0 {
		return errNotFound
	}
	for _, workspace := range key.WorkspaceIDs {
		if !covers(Scope{ProjectID: key.ProjectID, WorkspaceID: workspace}) {
			return errNotFound
		}
	}
	return nil
}
