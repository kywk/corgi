package gateway

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/lib/pq"
	"github.com/whippet/corgi/internal/agentresources"
)

type agentResourcePolicyDraft struct {
	ResourceID   string                        `json:"resource_id"`
	BaseRevision int64                         `json:"base_revision"`
	DraftVersion int64                         `json:"draft_version"`
	ETag         string                        `json:"etag"`
	Settings     agentResourcePolicySettings   `json:"settings"`
	Author       Actor                         `json:"author"`
	UpdatedAt    time.Time                     `json:"updated_at"`
	Reason       string                        `json:"reason"`
	State        string                        `json:"state"`
	Preflight    *agentResourcePolicyPreflight `json:"preflight,omitempty"`
	Review       *agentResourcePolicyReview    `json:"review,omitempty"`
}

type storedAgentResourcePolicyDraft struct {
	agentResourcePolicyDraft
	editorIDs       []string
	authorAuthority agentResourcePolicyAuthority
	reviewAuthority agentResourcePolicyAuthority
}

type agentResourcePolicySettings struct {
	agentresources.PlatformPolicyRules
	PlatformCases []platformAcceptanceCase `json:"platform_cases,omitempty"`
}

type agentResourcePolicyDraftInput struct {
	BaseRevision *int64 `json:"base_revision"`
	Expected     *int64 `json:"expected_draft_version"`
	Settings     *struct {
		Baseline         agentResourcePolicyRuleInput `json:"baseline"`
		ProjectOverrides []struct {
			WorkspaceID string                       `json:"workspace_id"`
			ProjectID   string                       `json:"project_id"`
			Rule        agentResourcePolicyRuleInput `json:"rule"`
		} `json:"project_overrides"`
		ClearEmergencyDisableIDs []string                 `json:"clear_emergency_disable_ids"`
		PlatformCases            []platformAcceptanceCase `json:"platform_cases,omitempty"`
	} `json:"settings"`
	Reason string `json:"reason"`
}

type agentResourcePolicyRuleInput struct {
	agentresources.PlatformPolicyRule
	ResourceRevision *int64 `json:"resource_revision"`
	Order            *int64 `json:"order"`
}

func (body agentResourcePolicyDraftInput) validate() (agentresources.PlatformPolicyRules, error) {
	var settings agentresources.PlatformPolicyRules
	if body.BaseRevision == nil || *body.BaseRevision < 0 || body.Expected == nil || *body.Expected < 0 {
		return settings, invalid("Expected non-negative base_revision and expected_draft_version")
	}
	if !validID(body.Reason) {
		return settings, invalidAgentResourceField("/reason", "Invalid reason")
	}
	if body.Settings == nil || body.Settings.ProjectOverrides == nil || body.Settings.ClearEmergencyDisableIDs == nil {
		return settings, invalidAgentResourceField("/settings", "Expected baseline, project_overrides and clear_emergency_disable_ids")
	}
	if len(body.Settings.ProjectOverrides) > 256 {
		return settings, invalidAgentResourceField("/settings/project_overrides", "Expected at most 256 Project overrides")
	}
	if err := validateAgentResourcePolicyIDs("/settings/clear_emergency_disable_ids", body.Settings.ClearEmergencyDisableIDs, 64); err != nil {
		return settings, err
	}
	baseline, err := body.Settings.Baseline.validate("/settings/baseline")
	if err != nil {
		return settings, err
	}
	settings = agentresources.PlatformPolicyRules{
		Baseline: baseline, ProjectOverrides: make([]agentresources.PlatformPolicyProjectOverride, 0, len(body.Settings.ProjectOverrides)),
		ClearEmergencyDisableIDs: body.Settings.ClearEmergencyDisableIDs,
	}
	seen := make(map[Scope]bool, len(body.Settings.ProjectOverrides))
	for i, override := range body.Settings.ProjectOverrides {
		field := fmt.Sprintf("/settings/project_overrides/%d", i)
		if !validID(override.WorkspaceID) {
			return settings, invalidAgentResourceField(field+"/workspace_id", "Invalid Workspace identifier")
		}
		scope := Scope{WorkspaceID: override.WorkspaceID, ProjectID: override.ProjectID}
		if !validID(override.ProjectID) || seen[scope] {
			return settings, invalidAgentResourceField(field+"/project_id", "Invalid or repeated Project target")
		}
		seen[scope] = true
		rule, err := override.Rule.validate(field + "/rule")
		if err != nil {
			return settings, err
		}
		settings.ProjectOverrides = append(settings.ProjectOverrides, agentresources.PlatformPolicyProjectOverride{WorkspaceID: override.WorkspaceID, ProjectID: override.ProjectID, Rule: rule})
	}
	slices.SortFunc(settings.ProjectOverrides, func(a, b agentresources.PlatformPolicyProjectOverride) int {
		return cmp.Or(cmp.Compare(a.WorkspaceID, b.WorkspaceID), cmp.Compare(a.ProjectID, b.ProjectID))
	})
	return settings, nil
}

func (input agentResourcePolicyRuleInput) validate(field string) (agentresources.PlatformPolicyRule, error) {
	rule := input.PlatformPolicyRule
	switch rule.State {
	case agentresources.PlatformPolicyBlocked:
		if input.ResourceRevision != nil || input.Order != nil || rule.AgentIDs != nil || rule.Capabilities != nil ||
			rule.ToolAllowlist != nil || rule.RequiredHostCapabilities != nil || rule.RequiredSteps != nil {
			return rule, invalidAgentResourceField(field, "A blocked rule contains only state")
		}
		return rule, nil
	case agentresources.PlatformPolicyOptional, agentresources.PlatformPolicyDefaultOn, agentresources.PlatformPolicyRequired:
	default:
		return rule, invalidAgentResourceField(field+"/state", "Invalid policy state")
	}
	if input.ResourceRevision == nil || *input.ResourceRevision <= 0 {
		return rule, invalidAgentResourceField(field+"/resource_revision", "A positive resource_revision is required")
	}
	rule.ResourceRevision = *input.ResourceRevision
	if input.Order != nil {
		rule.Order = *input.Order
		if rule.Order < 0 {
			return rule, invalidAgentResourceField(field+"/order", "Expected a non-negative order")
		}
	}
	if rule.AgentIDs == nil || rule.Capabilities == nil {
		return rule, invalidAgentResourceField(field, "Expected agent_ids and capabilities arrays")
	}
	for _, list := range []struct {
		name string
		ids  []string
	}{
		{"agent_ids", rule.AgentIDs}, {"capabilities", rule.Capabilities},
		{"required_host_capabilities", rule.RequiredHostCapabilities},
	} {
		if err := validateAgentResourcePolicyIDs(field+"/"+list.name, list.ids, 64); err != nil {
			return rule, err
		}
	}
	for i, capability := range rule.RequiredHostCapabilities {
		switch capability {
		case "layered_load", "gateway_tools_only", "egress_isolation", "gateway_verified_finish":
		default:
			return rule, invalidAgentResourceField(fmt.Sprintf("%s/required_host_capabilities/%d", field, i), "Unknown runtime capability")
		}
	}
	if rule.ToolAllowlist != nil {
		if err := validateAgentResourcePolicyIDs(field+"/tool_allowlist", *rule.ToolAllowlist, 64); err != nil {
			return rule, err
		}
	}
	if len(rule.RequiredSteps) > 16 {
		return rule, invalidAgentResourceField(field+"/required_steps", "Expected at most 16 required steps")
	}
	steps := make(map[string]bool, len(rule.RequiredSteps))
	for i, step := range rule.RequiredSteps {
		if !validID(step.StepID) || steps[step.StepID] || step.StepType != "redact_literals" ||
			step.ContractRevision != 1 || !validID(step.ProfileID) || step.ProfileRevision < 1 {
			return rule, invalidAgentResourceField(fmt.Sprintf("%s/required_steps/%d", field, i), "Invalid or repeated required step")
		}
		steps[step.StepID] = true
	}
	return rule, nil
}

func validateAgentResourcePolicyIDs(field string, ids []string, limit int) error {
	if len(ids) > limit {
		return invalidAgentResourceField(field, fmt.Sprintf("Expected at most %d identifiers", limit))
	}
	seen := make(map[string]bool, len(ids))
	for i, id := range ids {
		if !validID(id) || seen[id] {
			return invalidAgentResourceField(fmt.Sprintf("%s/%d", field, i), "Invalid or repeated identifier")
		}
		seen[id] = true
	}
	return nil
}

func (op *operation) loadAgentResourcePolicyDraft(resourceID string, draftVersion int64) (storedAgentResourcePolicyDraft, error) {
	d := storedAgentResourcePolicyDraft{agentResourcePolicyDraft: agentResourcePolicyDraft{ResourceID: resourceID, DraftVersion: draftVersion, State: "draft"}}
	var candidate, author, authority, preflight, review, reviewAuthority []byte
	err := op.row(`SELECT COALESCE(base_revision,0),candidate,author,author_authority,editor_ids,updated_at,reason,
		preflight,review,review_authority FROM gateway_agent_resource_policy_drafts WHERE resource_id=$1`, resourceID).
		Scan(&d.BaseRevision, &candidate, &author, &authority, pq.Array(&d.editorIDs), &d.UpdatedAt, &d.Reason,
			&preflight, &review, &reviewAuthority)
	if err != nil {
		return d, err
	}
	asUTC(&d.UpdatedAt)
	err = decodeAgentResourcePolicyColumns(policyJSONColumn{candidate, &d.Settings}, policyJSONColumn{author, &d.Author},
		policyJSONColumn{authority, &d.authorAuthority}, policyJSONColumn{preflight, &d.Preflight}, policyJSONColumn{review, &d.Review},
		policyJSONColumn{reviewAuthority, &d.reviewAuthority})
	if d.Review != nil {
		d.State = d.Review.Decision
	}
	return d, err
}

func getAgentResourcePolicyDraft(op *operation, resource storedAgentResource) (reply, error) {
	p, err := op.loadAgentResourcePolicy(resource.ResourceID, false)
	if err != nil {
		return reply{}, err
	}
	d, err := op.loadAgentResourcePolicyDraft(p.ResourceID, p.DraftVersion)
	return agentResourcePolicyDraftReply(d.agentResourcePolicyDraft), missing(err)
}

func agentResourcePolicyDraftReply(d agentResourcePolicyDraft) reply {
	d.ETag = agentResourcePolicyETag(d)
	out := respond(http.StatusOK, d)
	out.headers = map[string]string{"ETag": d.ETag}
	return out
}

func putAgentResourcePolicyDraft(op *operation, resource storedAgentResource) (reply, error) {
	var body agentResourcePolicyDraftInput
	if err := decodeAgentResourcePolicy(op.request, &body); err != nil {
		return reply{}, err
	}
	settings, err := body.validate()
	if err != nil {
		return reply{}, err
	}
	if err := validatePlatformAcceptanceCases(resource.Kind, settings, body.Settings.PlatformCases); err != nil {
		return reply{}, err
	}
	p, err := op.loadAgentResourcePolicy(resource.ResourceID, false)
	if err != nil {
		return reply{}, err
	}
	if p.Revision != *body.BaseRevision {
		return reply{}, errReleaseBase
	}
	d, err := op.loadAgentResourcePolicyDraft(p.ResourceID, p.DraftVersion)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		d.DraftVersion = 0
	case err != nil:
		return reply{}, err
	}
	if d.DraftVersion != *body.Expected {
		return reply{}, errReleaseDraftVersion
	}
	authority, err := op.captureAgentResourcePolicyAuthority()
	if err != nil {
		return reply{}, err
	}
	d.BaseRevision = p.Revision
	d.Settings = agentResourcePolicySettings{PlatformPolicyRules: settings, PlatformCases: body.Settings.PlatformCases}
	d.Author, d.Reason, d.UpdatedAt = op.actor.Actor, body.Reason, op.now
	d.State, d.Preflight, d.Review = "draft", nil, nil
	if !slices.Contains(d.editorIDs, d.Author.ID) {
		d.editorIDs = append(d.editorIDs, d.Author.ID)
	}
	d.DraftVersion, err = op.nextAgentResourcePolicyDraftVersion(p.ResourceID)
	if err != nil {
		return reply{}, err
	}
	candidate, err := json.Marshal(d.Settings)
	if err != nil {
		return reply{}, err
	}
	author, err := json.Marshal(d.Author)
	if err != nil {
		return reply{}, err
	}
	auth, err := json.Marshal(authority)
	if err != nil {
		return reply{}, err
	}
	_, err = op.exec(`INSERT INTO gateway_agent_resource_policy_drafts
		(resource_id,base_revision,candidate,author,author_authority,editor_ids,updated_at,reason)
		VALUES ($1,NULLIF($2::bigint,0),$3,$4,$5,$6,$7,$8)
		ON CONFLICT (resource_id) DO UPDATE SET base_revision=excluded.base_revision,candidate=excluded.candidate,
		author=excluded.author,author_authority=excluded.author_authority,editor_ids=excluded.editor_ids,
		updated_at=excluded.updated_at,reason=excluded.reason,preflight=NULL,impacts=NULL,review=NULL,review_authority=NULL`,
		d.ResourceID, d.BaseRevision, candidate, author, auth, pq.Array(d.editorIDs), d.UpdatedAt, d.Reason)
	if err != nil {
		return reply{}, err
	}
	if len(d.Settings.PlatformCases) != 0 {
		// Use the persisted JSON representation for the draft and its ETag.
		d, err = op.loadAgentResourcePolicyDraft(d.ResourceID, d.DraftVersion)
		if err != nil {
			return reply{}, err
		}
	}
	op.auditAgentResourcePolicyDraft(d)
	op.event.ChangeReasonCode = d.Reason
	return agentResourcePolicyDraftReply(d.agentResourcePolicyDraft), nil
}

func (op *operation) nextAgentResourcePolicyDraftVersion(resourceID string) (int64, error) {
	var version int64
	err := op.row(`INSERT INTO gateway_agent_resource_policy_current AS c (resource_id,draft_version) VALUES ($1,1)
		ON CONFLICT (resource_id) DO UPDATE SET draft_version=c.draft_version+1 RETURNING draft_version`, resourceID).Scan(&version)
	return version, err
}

func (op *operation) auditAgentResourcePolicyDraft(d storedAgentResourcePolicyDraft) {
	op.event.DraftVersion, op.event.PreviousRevision = d.DraftVersion, d.BaseRevision
}

func (op *operation) expectedAgentResourcePolicyDraft(resourceID string, expected int64) (storedAgentResourcePolicy, storedAgentResourcePolicyDraft, error) {
	var d storedAgentResourcePolicyDraft
	p, err := op.loadAgentResourcePolicy(resourceID, false)
	if err != nil {
		return p, d, err
	}
	d, err = op.loadAgentResourcePolicyDraft(resourceID, p.DraftVersion)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return p, d, errReleaseDraftVersion
	case err != nil:
		return p, d, err
	case d.DraftVersion != expected:
		return p, d, errReleaseDraftVersion
	case d.BaseRevision != p.Revision:
		return p, d, errReleaseBase
	}
	op.auditAgentResourcePolicyDraft(d)
	return p, d, nil
}
