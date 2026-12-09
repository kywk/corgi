package gateway

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/whippet/corgi/internal/agentresources"
)

const (
	agentResourceUpgradeTTL = 15 * time.Minute
	upgradeReady            = "ready"
	upgradeBlocked          = "blocked"
	upgradeDraftCreated     = "draft_created"
)

type agentResourceUpgradeRevisions struct {
	FromRevision int64 `json:"from_revision"`
	ToRevision   int64 `json:"to_revision"`
}

type agentResourceUpgradePreviewRequest struct {
	agentResourceUpgradeRevisions
	Targets []struct {
		Target struct {
			AgentID     string          `json:"agent_id"`
			ProjectID   json.RawMessage `json:"project_id"`
			WorkspaceID json.RawMessage `json:"workspace_id"`
		} `json:"target"`
		ExpectedRevision int64 `json:"expected_revision"`
	} `json:"targets"`
}

func (r agentResourceUpgradePreviewRequest) validatedTargets() ([]agentResourceUpgradeTarget, error) {
	if r.FromRevision <= 0 || r.ToRevision <= 0 || r.FromRevision == r.ToRevision {
		return nil, invalid("Expected two distinct positive resource revisions")
	}
	if len(r.Targets) < 1 || len(r.Targets) > 50 {
		return nil, invalid("Expected 1 to 50 upgrade targets")
	}
	targets := make([]agentResourceUpgradeTarget, 0, len(r.Targets))
	seen := make(map[ReleaseTarget]bool, len(r.Targets))
	for _, input := range r.Targets {
		target := ReleaseTarget{AgentID: input.Target.AgentID}
		if !validID(target.AgentID) || input.ExpectedRevision <= 0 {
			return nil, invalid("Expected an agent_id and positive expected_revision for each target")
		}
		if input.Target.ProjectID != nil || input.Target.WorkspaceID != nil {
			if json.Unmarshal(input.Target.ProjectID, &target.ProjectID) != nil || !validID(target.ProjectID) ||
				json.Unmarshal(input.Target.WorkspaceID, &target.WorkspaceID) != nil || !validID(target.WorkspaceID) {
				return nil, invalid("Assignment targets require valid project_id and workspace_id")
			}
		}
		if seen[target] {
			return nil, invalid("Upgrade targets must be distinct")
		}
		seen[target] = true
		targets = append(targets, agentResourceUpgradeTarget{Target: target, ExpectedRevision: input.ExpectedRevision})
	}
	return targets, nil
}

type agentResourceUpgradeTarget struct {
	Target           ReleaseTarget `json:"target"`
	ExpectedRevision int64         `json:"expected_revision"`
}

type agentResourceUpgradeChange struct {
	Field  string             `json:"field"`
	Before agentresources.Ref `json:"before"`
	After  agentresources.Ref `json:"after"`
}

type agentResourceUpgradeResult struct {
	agentResourceUpgradeTarget
	Status       string                       `json:"status"`
	Changes      []agentResourceUpgradeChange `json:"changes"`
	Blockers     []AgentResourceProblem       `json:"blockers"`
	DraftID      string                       `json:"draft_id,omitempty"`
	DraftVersion int64                        `json:"draft_version,omitempty"`
}

type agentResourceUpgradeApplyRequest struct {
	PreviewID      string `json:"preview_id"`
	IdempotencyKey string `json:"idempotency_key"`
}

type agentResourceUpgradeReceipt struct {
	Results []agentResourceUpgradeResult `json:"results"`
}

type agentResourceUpgradePreview struct {
	PreviewID string    `json:"preview_id"`
	ExpiresAt time.Time `json:"expires_at"`
	agentResourceUpgradeReceipt
}

type storedAgentResourceUpgrade struct {
	agentResourceUpgradePreview
	agentResourceUpgradeRevisions
	superseded     bool
	idempotencyKey sql.NullString
}

func previewAgentResourceUpgrade(op *operation, projectID string) (reply, error) {
	resource, err := op.requestedAgentResource(projectID, false)
	if err != nil {
		return reply{}, err
	}
	var request agentResourceUpgradePreviewRequest
	if err := decode(op.request, &request, false); err != nil {
		return reply{}, err
	}
	targets, err := request.validatedTargets()
	if err != nil {
		return reply{}, err
	}
	previewID, err := randomID("upgrade-")
	if err != nil {
		return reply{}, err
	}
	preview := agentResourceUpgradePreview{PreviewID: previewID, ExpiresAt: op.now.Add(agentResourceUpgradeTTL)}
	preview.Results = make([]agentResourceUpgradeResult, 0, len(targets))
	versionsErr := op.checkAgentResourceUpgradeVersions(resource, request.agentResourceUpgradeRevisions)
	for _, target := range targets {
		result, _, err := op.planAgentResourceUpgrade(resource, request.agentResourceUpgradeRevisions, target, versionsErr)
		if err != nil {
			return reply{}, err
		}
		preview.Results = append(preview.Results, result)
	}
	raw, err := json.Marshal(preview.Results)
	if err != nil {
		return reply{}, err
	}
	actor := op.actor.Actor
	if _, err := op.exec(`UPDATE gateway_agent_resource_upgrades SET superseded=true
		WHERE actor_kind=$1 AND actor_id=$2 AND resource_id=$3 AND NOT superseded`, actor.Kind, actor.ID, resource.ResourceID); err != nil {
		return reply{}, err
	}
	_, err = op.exec(`INSERT INTO gateway_agent_resource_upgrades
		(preview_id,actor_kind,actor_id,resource_id,from_revision,to_revision,expires_at,results)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, previewID, actor.Kind, actor.ID, resource.ResourceID,
		request.FromRevision, request.ToRevision, preview.ExpiresAt, raw)
	return respond(http.StatusOK, preview), err
}

// Each execution acquires and releases the scheduling lock. Accept the key
// first, then commit each ready target together with its individual receipt.
func (g *Gateway) applyAgentResourceUpgrade(r *http.Request) (reply, error) {
	var request agentResourceUpgradeApplyRequest
	var upgrade storedAgentResourceUpgrade
	_, err := g.executeAgentResource(r, agentResourceManagerGate, "", func(op *operation, projectID string) (reply, error) {
		resource, err := op.requestedAgentResource(projectID, false)
		if err != nil {
			return reply{}, err
		}
		if err := decode(r, &request, false); err != nil {
			return reply{}, err
		}
		if !validID(request.PreviewID) || !validID(request.IdempotencyKey) {
			return reply{}, invalid("Expected a valid preview_id and idempotency_key")
		}
		upgrade, err = op.acceptAgentResourceUpgrade(resource.ResourceID, request)
		return reply{}, err
	})
	if err != nil {
		return reply{}, err
	}
	for index, result := range upgrade.Results {
		if result.Status != upgradeReady {
			continue
		}
		_, err := g.executeAgentResource(r, agentResourceManagerGate, "", func(op *operation, projectID string) (reply, error) {
			resource, err := op.requestedAgentResource(projectID, false)
			if err != nil {
				return reply{}, err
			}
			return reply{}, op.applyAgentResourceUpgradeTarget(resource, upgrade.agentResourceUpgradeRevisions, request, index)
		})
		if err != nil {
			return reply{}, err
		}
	}
	return g.executeAgentResource(r, agentResourceManagerGate, "", func(op *operation, projectID string) (reply, error) {
		resource, err := op.requestedAgentResource(projectID, false)
		if err != nil {
			return reply{}, err
		}
		receipt, err := op.agentResourceUpgradeByID(resource.ResourceID, request.PreviewID)
		if err != nil {
			return reply{}, err
		}
		if !receipt.idempotencyKey.Valid || receipt.idempotencyKey.String != request.IdempotencyKey {
			return reply{}, errNotFound
		}
		for i, result := range receipt.Results {
			err := op.readAgentResourceUpgradeTarget(resource.ownerScope(), result.Target)
			if errors.Is(err, errNotFound) {
				receipt.Results[i] = unavailableAgentResourceUpgradeTarget(result.agentResourceUpgradeTarget)
			} else if err != nil {
				return reply{}, err
			}
		}
		return respond(http.StatusOK, receipt.agentResourceUpgradeReceipt), nil
	})
}

const agentResourceUpgradeSelect = `SELECT preview_id,from_revision,to_revision,expires_at,superseded,idempotency_key,results
	FROM gateway_agent_resource_upgrades WHERE actor_kind=$1 AND actor_id=$2 AND resource_id=$3`

func scanAgentResourceUpgrade(row scanner) (storedAgentResourceUpgrade, error) {
	var upgrade storedAgentResourceUpgrade
	var raw []byte
	err := row.Scan(&upgrade.PreviewID, &upgrade.FromRevision, &upgrade.ToRevision, &upgrade.ExpiresAt,
		&upgrade.superseded, &upgrade.idempotencyKey, &raw)
	if err != nil {
		return upgrade, missing(err)
	}
	err = json.Unmarshal(raw, &upgrade.Results)
	return upgrade, err
}

func (op *operation) agentResourceUpgradeByID(resourceID, previewID string) (storedAgentResourceUpgrade, error) {
	actor := op.actor.Actor
	return scanAgentResourceUpgrade(op.row(agentResourceUpgradeSelect+` AND preview_id=$4`, actor.Kind, actor.ID, resourceID, previewID))
}

func (op *operation) acceptAgentResourceUpgrade(resourceID string, request agentResourceUpgradeApplyRequest) (storedAgentResourceUpgrade, error) {
	actor := op.actor.Actor
	upgrade, err := scanAgentResourceUpgrade(op.row(agentResourceUpgradeSelect+` AND idempotency_key=$4`, actor.Kind, actor.ID, resourceID, request.IdempotencyKey))
	if err == nil {
		if upgrade.PreviewID != request.PreviewID {
			return upgrade, errConflict
		}
		return upgrade, nil
	}
	if !errors.Is(err, errNotFound) {
		return upgrade, err
	}
	upgrade, err = op.agentResourceUpgradeByID(resourceID, request.PreviewID)
	if err != nil {
		return upgrade, err
	}
	if upgrade.superseded || upgrade.idempotencyKey.Valid || !op.now.Before(upgrade.ExpiresAt) {
		return upgrade, errState
	}
	_, err = op.exec(`UPDATE gateway_agent_resource_upgrades SET idempotency_key=$2 WHERE preview_id=$1`,
		upgrade.PreviewID, request.IdempotencyKey)
	return upgrade, err
}

func (op *operation) applyAgentResourceUpgradeTarget(resource storedAgentResource, revisions agentResourceUpgradeRevisions, request agentResourceUpgradeApplyRequest, index int) error {
	actor := op.actor.Actor
	var raw []byte
	if err := op.row(`SELECT results -> $6::integer FROM gateway_agent_resource_upgrades
		WHERE preview_id=$1 AND actor_kind=$2 AND actor_id=$3 AND resource_id=$4 AND idempotency_key=$5 FOR UPDATE`,
		request.PreviewID, actor.Kind, actor.ID, resource.ResourceID, request.IdempotencyKey, index).Scan(&raw); err != nil {
		return missing(err)
	}
	var pending agentResourceUpgradeResult
	if err := json.Unmarshal(raw, &pending); err != nil {
		return err
	}
	// Concurrent retries can settle this target between acceptance and this lock.
	if pending.Status != upgradeReady {
		return nil
	}
	versionsErr := op.checkAgentResourceUpgradeVersions(resource, revisions)
	result, candidate, err := op.planAgentResourceUpgrade(resource, revisions, pending.agentResourceUpgradeTarget, versionsErr)
	if err != nil {
		return err
	}
	if result.Status == upgradeReady {
		if err := op.createAgentResourceUpgradeDraft(resource.ResourceID, &result, candidate); err != nil {
			return err
		}
	}
	raw, err = json.Marshal(result)
	if err != nil {
		return err
	}
	_, err = op.exec(`UPDATE gateway_agent_resource_upgrades SET results=jsonb_set(results,ARRAY[$2::text],$3,false)
		WHERE preview_id=$1`, request.PreviewID, strconv.Itoa(index), raw)
	return err
}
