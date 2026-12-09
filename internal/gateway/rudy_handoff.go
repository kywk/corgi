package gateway

import (
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

const (
	rudyHandoffPreviewTTL  = 10 * time.Minute
	rudyHandoffPreviewSeal = "rudy-handoff-preview"
)

var errRudyHandoffPreview = &apiError{http.StatusConflict, "rudy_handoff_preview_required", "Preview the current evidence before sharing"}

type rudyHandoffPreviewProof struct {
	ID        string    `json:"id"`
	Digest    string    `json:"digest"`
	ExpiresAt time.Time `json:"expires_at"`
}

type rudyHandoff struct {
	ID        string              `json:"handoff_id"`
	CreatedAt time.Time           `json:"created_at"`
	Summary   rudyEvidenceSummary `json:"summary"`
}

func rudyEvidenceAccess(err error) error {
	if errors.Is(err, errForbidden) {
		return errNotFound
	}
	return err
}

func (op *operation) rudyConversationSummary(scope Scope, id string) (rudyEvidenceSummary, error) {
	args, err := op.rudyConversationOwner(scope, id)
	if err != nil {
		return rudyEvidenceSummary{}, err
	}
	var raw []byte
	if err := op.row(`SELECT evidence FROM gateway_rudy_conversations WHERE `+rudyConversationOwnerFilter+` AND evidence IS NOT NULL`, args...).Scan(&raw); err != nil {
		return rudyEvidenceSummary{}, missing(err)
	}
	return op.rudyStoredEvidence(scope, raw)
}

func (op *operation) rudyStoredEvidence(scope Scope, raw []byte) (rudyEvidenceSummary, error) {
	var ref rudyEvidenceRef
	if err := json.Unmarshal(raw, &ref); err != nil {
		return rudyEvidenceSummary{}, err
	}
	summary, err := op.readRudyEvidence(scope, ref)
	return summary, rudyEvidenceAccess(err)
}

func rudyHandoffDigest(summary rudyEvidenceSummary) string {
	return base64.RawURLEncoding.EncodeToString(jsonHash(summary))
}

func (op *operation) rudyHandoffProofKey(scope Scope, id string) string {
	return op.actor.Actor.ID + "\x00" + scope.WorkspaceID + "\x00" + scope.ProjectID + "\x00" + id
}

func previewRudyHandoff(op *operation) (reply, error) {
	scope, _, err := op.rudyHistoryScope()
	if err != nil {
		return reply{}, err
	}
	id := op.request.PathValue("conversation_id")
	summary, err := op.rudyConversationSummary(scope, id)
	if err != nil {
		return reply{}, err
	}
	handoffID, err := randomID("rudy-handoff-")
	if err != nil {
		return reply{}, err
	}
	proof := rudyHandoffPreviewProof{handoffID, rudyHandoffDigest(summary), op.now.Add(rudyHandoffPreviewTTL).UTC()}
	data, err := json.Marshal(proof)
	if err != nil {
		return reply{}, err
	}
	sealed, err := op.gateway.sealCredential(rudyHandoffPreviewSeal, op.rudyHandoffProofKey(scope, id), string(data))
	if err != nil {
		return reply{}, err
	}
	return respond(http.StatusOK, struct {
		Token     string              `json:"preview_token"`
		ExpiresAt time.Time           `json:"expires_at"`
		Summary   rudyEvidenceSummary `json:"summary"`
	}{base64.RawURLEncoding.EncodeToString(sealed), proof.ExpiresAt, summary}), nil
}

func confirmRudyHandoff(op *operation) (reply, error) {
	scope, _, err := op.rudyHistoryScope()
	if err != nil {
		return reply{}, err
	}
	id := op.request.PathValue("conversation_id")
	summary, err := op.rudyConversationSummary(scope, id)
	if err != nil {
		return reply{}, err
	}
	var request struct {
		Token string `json:"preview_token"`
	}
	if err := decode(op.request, &request, false); err != nil {
		return reply{}, err
	}
	if len(request.Token) > 1024 {
		return reply{}, errRudyHandoffPreview
	}
	sealed, err := base64.RawURLEncoding.DecodeString(request.Token)
	if err != nil {
		return reply{}, errRudyHandoffPreview
	}
	plain, err := op.gateway.openCredential(rudyHandoffPreviewSeal, op.rudyHandoffProofKey(scope, id), sealed)
	var proof rudyHandoffPreviewProof
	if err != nil || json.Unmarshal([]byte(plain), &proof) != nil || !validID(proof.ID) {
		return reply{}, errRudyHandoffPreview
	}
	// Retry a confirmed preview without issuing another link or audit event.
	var created time.Time
	err = op.row(`SELECT created_at FROM gateway_rudy_handoffs
		WHERE id=$1 AND workspace_id=$2 AND project_id IS NOT DISTINCT FROM NULLIF($3,'')`,
		proof.ID, scope.WorkspaceID, scope.ProjectID).Scan(&created)
	if err == nil {
		return respond(http.StatusOK, rudyHandoff{proof.ID, created.UTC(), summary}), nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return reply{}, err
	}
	if !op.now.Before(proof.ExpiresAt) || rudyHandoffDigest(summary) != proof.Digest {
		return reply{}, errRudyHandoffPreview
	}
	ref, err := json.Marshal(summary.Evidence)
	if err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`INSERT INTO gateway_rudy_handoffs (id,workspace_id,project_id,evidence,created_at)
		VALUES ($1,$2,NULLIF($3,''),$4,$5)`, proof.ID, scope.WorkspaceID, scope.ProjectID, string(ref), op.now); err != nil {
		return reply{}, err
	}
	event := op.event
	event.Action, event.WorkspaceID, event.ProjectID, event.RequestID = "rudy.handoff.share", scope.WorkspaceID, scope.ProjectID, proof.ID
	if err := op.audit(event); err != nil {
		return reply{}, err
	}
	return respond(http.StatusCreated, rudyHandoff{proof.ID, op.now.UTC(), summary}), nil
}

func getRudyHandoff(op *operation) (reply, error) {
	scope, _, err := op.rudyHistoryScope()
	if err != nil {
		return reply{}, err
	}
	id := op.request.PathValue("handoff_id")
	if !op.namedReleaseActor() || !validID(scope.WorkspaceID) || !validID(id) {
		return reply{}, errNotFound
	}
	if err := op.authorizeScope(string(gateSession), scope.WorkspaceID, scope.ProjectID); err != nil {
		return reply{}, rudyEvidenceAccess(err)
	}
	var created time.Time
	var raw []byte
	if err := op.row(`SELECT created_at,evidence FROM gateway_rudy_handoffs
		WHERE id=$1 AND workspace_id=$2 AND project_id IS NOT DISTINCT FROM NULLIF($3,'')`,
		id, scope.WorkspaceID, scope.ProjectID).Scan(&created, &raw); err != nil {
		return reply{}, missing(err)
	}
	summary, err := op.rudyStoredEvidence(scope, raw)
	return respond(http.StatusOK, rudyHandoff{id, created.UTC(), summary}), err
}
