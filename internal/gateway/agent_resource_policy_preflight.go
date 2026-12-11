package gateway

import (
	"cmp"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"
	"github.com/whippet/corgi/internal/agentresources"
)

type agentResourcePolicyProblem struct {
	Code             string `json:"code"`
	Field            string `json:"field,omitempty"`
	ResourceRevision int64  `json:"resource_revision,omitempty"`
	LimitBytes       int64  `json:"limit_bytes,omitempty"`
	ActualBytes      int64  `json:"actual_bytes,omitempty"`
}

type agentResourcePolicyImpact struct {
	ProjectID        string                      `json:"project_id"`
	WorkspaceID      string                      `json:"workspace_id,omitempty"`
	AgentID          string                      `json:"agent_id,omitempty"`
	Kind             string                      `json:"kind"`
	Field            string                      `json:"field,omitempty"`
	Problem          *agentResourcePolicyProblem `json:"problem,omitempty"`
	ResourceRevision int64                       `json:"resource_revision,omitempty"`
}

type agentResourcePolicyImpactCounts struct {
	Added               int `json:"added"`
	Removed             int `json:"removed"`
	Required            int `json:"required"`
	Conflicts           int `json:"conflicts"`
	StaleConfigurations int `json:"stale_configurations"`
}

type agentResourcePolicyPreflight struct {
	PreflightID     string                          `json:"preflight_id"`
	ResourceID      string                          `json:"resource_id"`
	BaseRevision    int64                           `json:"base_revision"`
	DraftVersion    int64                           `json:"draft_version"`
	PreflightDigest string                          `json:"preflight_digest"`
	At              time.Time                       `json:"at"`
	ReviewRequired  bool                            `json:"review_required"`
	Impact          agentResourcePolicyImpactCounts `json:"impact"`
	Blockers        []agentResourcePolicyProblem    `json:"blockers"`
}

type agentResourcePolicyReport struct {
	agentResourcePolicyPreflight
	details        []agentResourcePolicyImpact
	dependencyHash []byte
}

func (p *agentResourcePolicyReport) bindDraftVersion(v int64) {
	p.DraftVersion = v
	p.PreflightDigest = hex.EncodeToString(jsonHash(struct {
		ResourceID                 string
		BaseRevision, DraftVersion int64
		Dependencies               []byte
	}{p.ResourceID, p.BaseRevision, v, p.dependencyHash}))
}

func (p *agentResourcePolicyReport) addBlocker(problem agentResourcePolicyProblem) {
	if !slices.Contains(p.Blockers, problem) {
		p.Blockers = append(p.Blockers, problem)
	}
}

func (p *agentResourcePolicyReport) addProblem(projectID, workspaceID, agentID string, problem agentResourcePolicyProblem) {
	p.addBlocker(problem)
	if projectID != "" {
		p.details = append(p.details, agentResourcePolicyImpact{ProjectID: projectID, WorkspaceID: workspaceID,
			AgentID: agentID, Kind: "conflict", Field: problem.Field, Problem: &problem, ResourceRevision: problem.ResourceRevision})
	}
}

func compareAgentResourcePolicyImpact(a, b agentResourcePolicyImpact) int {
	return cmp.Or(cmp.Compare(a.ProjectID, b.ProjectID), cmp.Compare(a.WorkspaceID, b.WorkspaceID),
		cmp.Compare(a.AgentID, b.AgentID), cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Field, b.Field))
}

func (p *agentResourcePolicyReport) countDetails() {
	slices.SortStableFunc(p.details, compareAgentResourcePolicyImpact)
	p.details = slices.CompactFunc(p.details, func(a, b agentResourcePolicyImpact) bool {
		return compareAgentResourcePolicyImpact(a, b) == 0
	})
	for _, row := range p.details {
		switch row.Kind {
		case "added":
			p.Impact.Added++
		case "removed":
			p.Impact.Removed++
		case "required":
			p.Impact.Required++
		case "conflict":
			p.Impact.Conflicts++
		case "stale_configuration":
			p.Impact.StaleConfigurations++
		}
	}
}

type agentResourcePolicyRuleTarget struct {
	Scope
	Field string
	Rule  agentresources.PlatformPolicyRule
}

func agentResourcePolicyRuleTargets(settings agentresources.PlatformPolicyRules) []agentResourcePolicyRuleTarget {
	targets := []agentResourcePolicyRuleTarget{{Field: "/settings/baseline", Rule: settings.Baseline}}
	for i, override := range settings.ProjectOverrides {
		targets = append(targets, agentResourcePolicyRuleTarget{Scope{WorkspaceID: override.WorkspaceID, ProjectID: override.ProjectID},
			fmt.Sprintf("/settings/project_overrides/%d/rule", i), override.Rule})
	}
	return targets
}

type agentResourcePolicyPin struct {
	AgentResourceReference
	ProjectID          string
	Exists             bool
	Archived           bool
	Revoked            bool
	Purged             bool
	MissingAttachments bool
	RequiredTools      []string
	SHA256             string
	TextBytes          int
	AttachmentBytes    int64
}

func (op *operation) agentResourcePolicyPin(ref AgentResourceReference) (agentResourcePolicyPin, error) {
	pin := agentResourcePolicyPin{AgentResourceReference: ref}
	var tools []byte
	err := op.row(`SELECT COALESCE(r.project_id,''),r.archive IS NOT NULL,x.revocation IS NOT NULL,v.body_purged_at IS NOT NULL,
		v.settings->'required_tools',v.text_sha256,v.text_size_bytes,
		COALESCE((SELECT sum((attachment->>'size_bytes')::bigint) FROM jsonb_array_elements(v.settings#>'{package,attachments}') attachment),0),
		EXISTS (SELECT 1 FROM jsonb_array_elements(v.settings#>'{package,attachments}') attachment WHERE NOT EXISTS (
			SELECT 1 FROM gateway_agent_resource_version_attachments a
			WHERE a.resource_id=v.resource_id AND a.revision=v.revision AND a.sha256=attachment->>'sha256'))
		FROM gateway_agent_resource_versions v JOIN gateway_agent_resources r ON r.id=v.resource_id
		LEFT JOIN gateway_agent_resource_revocations x ON x.resource_id=v.resource_id AND x.revision=v.revision
		WHERE v.resource_id=$1 AND v.revision=$2`, ref.ResourceID, ref.Revision).
		Scan(&pin.ProjectID, &pin.Archived, &pin.Revoked, &pin.Purged, &tools, &pin.SHA256, &pin.TextBytes, &pin.AttachmentBytes, &pin.MissingAttachments)
	if errors.Is(err, sql.ErrNoRows) {
		return pin, nil
	}
	if err != nil {
		return pin, err
	}
	pin.Exists = true
	return pin, json.Unmarshal(tools, &pin.RequiredTools)
}

func (pin agentResourcePolicyPin) unavailableReason() string {
	switch {
	case pin.Revoked:
		return "resource_revoked"
	case pin.Archived:
		return "resource_archived"
	case !pin.Exists || pin.Purged:
		return "not_found"
	case pin.MissingAttachments:
		return "resource_attachment_missing"
	}
	return ""
}

type agentResourcePolicyProfileDependency struct {
	Step agentresources.PlatformPolicyStep
	Scope
	Digest  string
	Revoked bool
}

func (op *operation) checkAgentResourcePolicyStepProfiles(report *agentResourcePolicyReport,
	target agentResourcePolicyRuleTarget) ([]agentResourcePolicyProfileDependency, error) {
	var profiles []agentResourcePolicyProfileDependency
	for i, step := range target.Rule.RequiredSteps {
		profile := agentResourcePolicyProfileDependency{Step: step, Scope: target.Scope}
		err := op.row(`SELECT sha256,revoked_at IS NOT NULL
			FROM gateway_agent_resource_policy_step_profiles WHERE profile_id=$1 AND profile_revision=$2 AND (workspace_id IS NULL OR (workspace_id=$3 AND project_id=$4))`,
			step.ProfileID, step.ProfileRevision, target.WorkspaceID, target.ProjectID).Scan(&profile.Digest, &profile.Revoked)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		field := fmt.Sprintf("%s/required_steps/%d/profile_revision", target.Field, i)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			report.addProblem(target.ProjectID, target.WorkspaceID, "", agentResourcePolicyProblem{Code: "not_found", Field: field})
		case profile.Revoked:
			report.addProblem(target.ProjectID, target.WorkspaceID, "", agentResourcePolicyProblem{Code: "resource_policy_runtime_unavailable", Field: field})
		default:
			digest, approved, err := op.resolveAgentResourcePolicyStep(target.Scope, step)
			if err != nil {
				return nil, err
			}
			if !approved || digest != profile.Digest {
				report.addProblem(target.ProjectID, target.WorkspaceID, "", agentResourcePolicyProblem{Code: "resource_policy_runtime_unavailable", Field: field})
			}
		}
		profiles = append(profiles, profile)
	}
	return profiles, nil
}

func (op *operation) computeAgentResourcePolicyPreflight(resource storedAgentResource, before agentresources.PlatformPolicyRules,
	d storedAgentResourcePolicyDraft) (agentResourcePolicyReport, error) {
	report := agentResourcePolicyReport{
		agentResourcePolicyPreflight: agentResourcePolicyPreflight{ResourceID: d.ResourceID, BaseRevision: d.BaseRevision,
			At: op.now, ReviewRequired: true, Blockers: []agentResourcePolicyProblem{}},
		details: []agentResourcePolicyImpact{},
	}
	input, err := op.loadAgentResourcePolicyImpactInputs(d.ResourceID)
	if err != nil {
		return report, err
	}
	knownProjects := make(map[Scope]bool, len(input.Projects))
	projects := make([]Scope, 0, len(input.Projects))
	for _, project := range input.Projects {
		knownProjects[project.Scope] = true
		projects = append(projects, project.Scope)
	}
	targets := agentResourcePolicyRuleTargets(d.Settings.PlatformPolicyRules)
	knownAgents, err := op.agentResourcePolicySelectorAgents(targets)
	if err != nil {
		return report, err
	}
	metadata := agentResourcePolicyPinCache{op: op, pins: make(map[AgentResourceReference]agentResourcePolicyPin)}
	var profiles []agentResourcePolicyProfileDependency
	for _, target := range targets {
		if target.ProjectID != "" && !knownProjects[target.Scope] {
			report.addBlocker(agentResourcePolicyProblem{Code: "not_found", Field: strings.TrimSuffix(target.Field, "/rule") + "/project_id"})
		}
		if target.Rule.State == agentresources.PlatformPolicyBlocked {
			continue
		}
		for i, id := range target.Rule.AgentIDs {
			if !knownAgents[id] {
				report.addProblem(target.ProjectID, target.WorkspaceID, "", agentResourcePolicyProblem{Code: "not_found", Field: fmt.Sprintf("%s/agent_ids/%d", target.Field, i)})
			}
		}
		pin, err := metadata.load(resource.ResourceID, target.Rule.ResourceRevision)
		if err != nil {
			return report, err
		}
		if code := pin.unavailableReason(); code != "" {
			report.addProblem(target.ProjectID, target.WorkspaceID, "", agentResourcePolicyProblem{Code: code, Field: target.Field + "/resource_revision", ResourceRevision: pin.Revision})
		} else if target.Rule.ToolAllowlist != nil && !subset(pin.RequiredTools, *target.Rule.ToolAllowlist) {
			report.addProblem(target.ProjectID, target.WorkspaceID, "", agentResourcePolicyProblem{Code: "resource_policy_requirements_conflict",
				Field: target.Field + "/tool_allowlist", ResourceRevision: pin.Revision})
		}
		deps, err := op.checkAgentResourcePolicyStepProfiles(&report, target)
		if err != nil {
			return report, err
		}
		profiles = append(profiles, deps...)
	}
	if err := op.checkAgentResourcePolicyRestorations(&report, d, input.Blocks, projects); err != nil {
		return report, err
	}
	if err := report.assessAgentResourcePolicyImpact(before, d.Settings.PlatformPolicyRules, input, &metadata); err != nil {
		return report, err
	}
	report.countDetails()
	report.dependencyHash = jsonHash(struct {
		Candidate agentResourcePolicySettings
		Inputs    agentResourcePolicyImpactInputs
		Profiles  []agentResourcePolicyProfileDependency
		Pins      []agentResourcePolicyPin
		Details   []agentResourcePolicyImpact
		Blockers  []agentResourcePolicyProblem
	}{d.Settings, input, profiles, metadata.dependencies(), report.details, report.Blockers})
	report.bindDraftVersion(d.DraftVersion)
	return report, nil
}

func (op *operation) agentResourcePolicySelectorAgents(targets []agentResourcePolicyRuleTarget) (map[string]bool, error) {
	ids := []string{}
	for _, target := range targets {
		ids = append(ids, target.Rule.AgentIDs...)
	}
	known := make(map[string]bool, len(ids))
	if len(ids) == 0 {
		return known, nil
	}
	rows, err := op.rows(`SELECT id FROM gateway_company_agents WHERE deleted_at IS NULL AND id=ANY($1)`, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		known[id] = true
	}
	return known, rows.Err()
}

type agentResourcePolicyPinCache struct {
	op   *operation
	pins map[AgentResourceReference]agentResourcePolicyPin
}

func (c *agentResourcePolicyPinCache) load(resourceID string, revision int64) (agentResourcePolicyPin, error) {
	ref := AgentResourceReference{ResourceID: resourceID, Revision: revision}
	if pin, ok := c.pins[ref]; ok {
		return pin, nil
	}
	pin, err := c.op.agentResourcePolicyPin(ref)
	c.pins[ref] = pin
	return pin, err
}

func (c *agentResourcePolicyPinCache) dependencies() []agentResourcePolicyPin {
	pins := make([]agentResourcePolicyPin, 0, len(c.pins))
	for _, pin := range c.pins {
		pins = append(pins, pin)
	}
	slices.SortFunc(pins, func(a, b agentResourcePolicyPin) int {
		return cmp.Or(cmp.Compare(a.ResourceID, b.ResourceID), cmp.Compare(a.Revision, b.Revision))
	})
	return pins
}

func listAgentResourcePolicyImpacts(op *operation, resource storedAgentResource) (reply, error) {
	id := op.request.PathValue("preflight_id")
	if !validID(id) {
		return reply{}, invalid("Invalid preflight_id")
	}
	var data []byte
	if err := op.row(`SELECT impacts FROM gateway_agent_resource_policy_drafts WHERE resource_id=$1 AND preflight->>'preflight_id'=$2`,
		resource.ResourceID, id).Scan(&data); err != nil {
		return reply{}, missing(err)
	}
	query, err := eventQueryValues(op.request.URL.RawQuery, "limit", "cursor")
	if err != nil {
		return reply{}, err
	}
	limit, err := eventPageLimit(query)
	if err != nil {
		return reply{}, err
	}
	cursorKey := []string{resource.ResourceID, id, op.actor.Actor.ID, string(op.actor.Actor.Role)}
	offset, err := agentResourcePolicyPageOffset(query.Get("cursor"), cursorKey)
	if err != nil {
		return reply{}, err
	}
	var impacts []agentResourcePolicyImpact
	if err := json.Unmarshal(data, &impacts); err != nil {
		return reply{}, err
	}
	if offset > len(impacts) {
		return reply{}, invalid("Invalid policy impact cursor")
	}
	var next string
	impacts = impacts[offset:]
	if len(impacts) > limit {
		impacts, next = impacts[:limit], agentResourcePolicyPageCursor(cursorKey, offset+limit)
	}
	return respond(http.StatusOK, struct {
		PreflightID string                      `json:"preflight_id"`
		Impacts     []agentResourcePolicyImpact `json:"impacts"`
		NextCursor  string                      `json:"next_cursor,omitempty"`
	}{id, impacts, next}), nil
}

func agentResourcePolicyPageCursor(key []string, offset int) string {
	return base64.RawURLEncoding.EncodeToString([]byte(hex.EncodeToString(jsonHash(key)) + ":" + strconv.Itoa(offset)))
}

func agentResourcePolicyPageOffset(cursor string, key []string) (int, error) {
	if cursor == "" {
		return 0, nil
	}
	if len(cursor) > 256 {
		return 0, invalid("Invalid policy cursor")
	}
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return 0, invalid("Invalid policy cursor")
	}
	digest, value, found := strings.Cut(string(raw), ":")
	offset, err := strconv.Atoi(value)
	if !found || digest != hex.EncodeToString(jsonHash(key)) || err != nil || offset <= 0 {
		return 0, invalid("Invalid policy cursor")
	}
	return offset, nil
}
