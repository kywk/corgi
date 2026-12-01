package gateway

import (
	"encoding/json"
	"net/http"
)

func revokeAgentResourceVersion(op *operation, projectID string) (reply, error) {
	if !op.namedReleaseActor() {
		return reply{}, errForbidden
	}
	resource, err := op.requestedAgentResource(projectID, true)
	if err != nil {
		return reply{}, err
	}
	revision, err := releaseRevisionNumber(op.request.PathValue("revision"))
	if err != nil {
		return reply{}, err
	}
	var body struct {
		ChangeReasonCode string `json:"change_reason_code"`
		Key              string `json:"idempotency_key"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	return op.idempotentAgentResourceMutation(body.Key, body, func() (reply, error) {
		if !validID(body.ChangeReasonCode) {
			return reply{}, invalidAgentResourceField("/change_reason_code", "Invalid change_reason_code")
		}
		version, err := op.lookupAgentResourceVersion(projectID, AgentResourceReference{resource.ResourceID, revision}, false, true)
		if err != nil {
			return reply{}, err
		}
		if version.Revocation != nil {
			return reply{}, errResourceRevoked
		}
		version.Status = "revoked"
		version.Revocation = &AgentResourceLifecycleRecord{
			Actor: op.actor.Actor, At: op.now, ChangeReasonCode: body.ChangeReasonCode,
		}
		record, err := json.Marshal(version.Revocation)
		if err != nil {
			return reply{}, err
		}
		if _, err := op.exec(`INSERT INTO gateway_agent_resource_revocations (resource_id,revision,revocation)
			VALUES ($1,$2,$3)`, resource.ResourceID, revision, record); err != nil {
			return reply{}, err
		}
		// Run the normal task stop/lease recovery transaction immediately: a
		// committed revocation can never race with a subsequent claim.
		if err := op.expire(); err != nil {
			return reply{}, err
		}
		op.event.ReasonCode, op.event.ChangeReasonCode, op.event.Revision = "resource_revoked", body.ChangeReasonCode, revision
		return respond(http.StatusOK, version.AgentResourceVersion), nil
	})
}

const taskRevokedAgentResource = `EXISTS (
	SELECT 1 FROM jsonb_array_elements(t.agent_snapshot#>'{agent_resources,entries}') entry
	JOIN gateway_agent_resource_revocations rev ON rev.resource_id=entry#>>'{ref,resource_id}'
	AND rev.revision=(entry#>>'{ref,revision}')::bigint
)`
