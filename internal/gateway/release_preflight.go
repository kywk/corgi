package gateway

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"time"
)

type ReleaseChange struct {
	Field  string          `json:"field"`
	Before json.RawMessage `json:"before"`
	After  json.RawMessage `json:"after"`
}

type ReleasePreflight struct {
	PreflightID        string                  `json:"preflight_id"`
	DraftID            string                  `json:"draft_id"`
	DraftVersion       int64                   `json:"draft_version"`
	BaseRevision       int64                   `json:"base_revision"`
	AuthorID           string                  `json:"author_id,omitempty"`
	ChangeReasonCode   string                  `json:"change_reason_code"`
	At                 time.Time               `json:"at"`
	AffectedWorkspaces []Scope                 `json:"affected_workspaces"`
	Changes            []ReleaseChange         `json:"changes"`
	ApprovalRequired   bool                    `json:"approval_required"`
	Blocked            bool                    `json:"blocked"`
	WorkspaceChecks    []releaseWorkspaceCheck `json:"workspace_checks"`
}

type releaseWorkspaceCheck struct {
	Scope
	Before releaseAvailability `json:"before"`
	After  releaseAvailability `json:"after"`
}

type releaseAvailability struct {
	ReasonCode   string        `json:"reason_code"`
	ModelID      string        `json:"model_id,omitempty"`
	ModelRoute   string        `json:"model_route,omitempty"`
	ModelVersion int64         `json:"model_version,omitempty"`
	Tools        []string      `json:"tools,omitempty"`
	Pricing      *AgentPricing `json:"pricing,omitempty"`
}

func (p *ReleasePreflight) projectHistory(full, lifecycle bool, scope Scope, linked bool) {
	if !full {
		p.Changes = slices.DeleteFunc(p.Changes, func(change ReleaseChange) bool {
			if lifecycleField(change.Field) {
				return !lifecycle
			}
			switch change.Field {
			case "enabled", "capability", "model_id", "model_route", "model_requests", "tools", "skills",
				"pricing.kind", "pricing.amount_minor", "pricing.currency", "allow_project_customization", "customization.skills":
				return false
			default:
				return true
			}
		})
	}
	if linked {
		p.AffectedWorkspaces = slices.DeleteFunc(p.AffectedWorkspaces, func(s Scope) bool { return s != scope })
		p.WorkspaceChecks = slices.DeleteFunc(p.WorkspaceChecks, func(c releaseWorkspaceCheck) bool { return c.Scope != scope })
	}
}

type releaseAssignmentSettings struct {
	AllowProjectCustomization bool               `json:"allow_project_customization"`
	Customization             AgentCustomization `json:"customization"`
}

type releaseSettings struct {
	agent             *CompanyAgent
	assignment        *releaseAssignmentSettings
	lifecycle         AgentLifecycle
	lifecycleProvided bool
}

func decodeReleaseSettings(target ReleaseTarget, raw json.RawMessage) (releaseSettings, error) {
	return decodeReleaseCandidate(target, raw, AgentLifecycle{})
}

func decodeReleaseCandidate(target ReleaseTarget, raw json.RawMessage, inherited AgentLifecycle) (releaseSettings, error) {
	var settings releaseSettings
	if raw == nil || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return settings, nil
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if target.ProjectID == "" {
		var body struct {
			companyAgentConfig
			Enabled   *bool           `json:"enabled"`
			Lifecycle json.RawMessage `json:"lifecycle"`
		}
		if decoder.Decode(&body) != nil || body.Enabled == nil {
			return settings, invalid("Invalid company agent settings or missing enabled")
		}
		a := CompanyAgent{ID: target.AgentID, companyAgentConfig: body.companyAgentConfig}
		a.Enabled = *body.Enabled
		if err := a.normalize(); err != nil {
			return settings, err
		}
		lifecycle, err := decodeAgentLifecycle(body.Lifecycle, inherited)
		if err != nil {
			return settings, err
		}
		settings.agent = &a
		settings.lifecycle, settings.lifecycleProvided = lifecycle, body.Lifecycle != nil
		return settings, nil
	}
	var body struct {
		AllowProjectCustomization *bool              `json:"allow_project_customization"`
		Customization             AgentCustomization `json:"customization"`
	}
	if decoder.Decode(&body) != nil || body.AllowProjectCustomization == nil {
		return settings, invalid("Invalid assignment settings or missing allow_project_customization")
	}
	if err := body.Customization.normalize(); err != nil {
		return settings, err
	}
	if !*body.AllowProjectCustomization && (body.Customization.DomainInstructions != "" || body.Customization.Skills != nil) {
		return settings, invalid("Customization requires allow_project_customization")
	}
	settings.assignment = &releaseAssignmentSettings{*body.AllowProjectCustomization, body.Customization}
	return settings, nil
}

func (s releaseSettings) json() json.RawMessage {
	// Both settings types contain only JSON-native values.
	switch {
	case s.agent != nil:
		body := struct {
			companyAgentConfig
			Lifecycle *AgentLifecycle `json:"lifecycle,omitempty"`
		}{companyAgentConfig: s.agent.companyAgentConfig}
		if !s.lifecycle.empty() {
			body.Lifecycle = &s.lifecycle
		}
		raw, _ := json.Marshal(body)
		return raw
	case s.assignment != nil:
		raw, _ := json.Marshal(s.assignment)
		return raw
	default:
		return nil
	}
}

func (s releaseSettings) deleted() bool { return s.agent == nil && s.assignment == nil }

func (s releaseSettings) delegated() bool {
	return s.assignment != nil && s.assignment.AllowProjectCustomization
}

func (s releaseSettings) effectiveSkills(agent *CompanyAgent) []string {
	if s.delegated() && s.assignment.Customization.Skills != nil {
		return s.assignment.Customization.Skills
	}
	return agent.Skills
}

func releaseFields(raw json.RawMessage) map[string]json.RawMessage {
	fields := map[string]json.RawMessage{}
	_ = json.Unmarshal(raw, &fields)
	for _, parent := range []string{"pricing", "customization", "lifecycle"} {
		if value, ok := fields[parent]; ok {
			var nested map[string]json.RawMessage
			_ = json.Unmarshal(value, &nested)
			delete(fields, parent)
			for name, data := range nested {
				fields[parent+"."+name] = data
			}
		}
	}
	return fields
}

func releaseChanges(before, after json.RawMessage) []ReleaseChange {
	first, second := releaseFields(before), releaseFields(after)
	keys := make([]string, 0, len(first)+len(second))
	for field := range first {
		keys = append(keys, field)
	}
	for field := range second {
		keys = append(keys, field)
	}
	slices.Sort(keys)
	changes := []ReleaseChange{}
	for _, field := range slices.Compact(keys) {
		a, b := first[field], second[field]
		if a == nil {
			a = json.RawMessage("null")
		}
		if b == nil {
			b = json.RawMessage("null")
		}
		if !bytes.Equal(a, b) {
			changes = append(changes, ReleaseChange{field, a, b})
		}
	}
	return changes
}

func catalogApprovalRequired(before, after *CompanyAgent) bool {
	if after == nil {
		return false
	}
	if before == nil {
		return after.Enabled || after.Pricing.Kind == "fixed"
	}
	return after.Pricing != before.Pricing || after.Enabled && !before.Enabled ||
		after.Capability != before.Capability || after.ModelID != before.ModelID || after.ModelRoute != before.ModelRoute ||
		after.ModelRequests > before.ModelRequests || !subset(after.Tools, before.Tools) || !subset(after.Skills, before.Skills)
}

type releaseWorkspaceDependency struct {
	Scope
	WorkspaceVersion   int64
	AssignmentRevision int64
	PolicyVersion      int64
	GovernanceVersion  int64
	BeforeModelVersion int64
	AfterModelVersion  int64
	Enabled            bool
}

type releaseDependencies struct {
	CatalogRevision, GlobalGovernanceVersion int64
	Workspaces                               []releaseWorkspaceDependency
}

func (op *operation) releaseWorkspaces(target ReleaseTarget) ([]releaseWorkspaceDependency, error) {
	query := `SELECT w.project_id,w.id,w.enabled,w.release_version,p.policy_version,COALESCE(g.version,0),
			COALESCE((SELECT max(revision) FROM gateway_release_revisions r
				WHERE r.project_id=w.project_id AND r.workspace_id=w.id AND r.agent_id=$1),0)
		FROM gateway_workspaces w JOIN gateway_projects p ON p.id=w.project_id
		LEFT JOIN gateway_release_governance g ON g.project_id=w.project_id`
	args := []any{target.AgentID}
	if target.ProjectID == "" {
		query += ` JOIN gateway_workspace_agents s ON s.project_id=w.project_id AND s.workspace_id=w.id
			WHERE s.agent_id=$1`
	} else {
		query += ` WHERE w.project_id=$2 AND w.id=$3`
		args = append(args, target.ProjectID, target.WorkspaceID)
	}
	rows, err := op.rows(query+" ORDER BY w.project_id,w.id", args...)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (releaseWorkspaceDependency, error) {
		var w releaseWorkspaceDependency
		err := row.Scan(&w.ProjectID, &w.WorkspaceID, &w.Enabled, &w.WorkspaceVersion, &w.PolicyVersion,
			&w.GovernanceVersion, &w.AssignmentRevision)
		return w, err
	})
}

func releaseWorkspaceAvailability(w releaseWorkspaceDependency, p Project, agent *CompanyAgent, model schedulingModel) releaseAvailability {
	if agent == nil {
		return releaseAvailability{ReasonCode: "removed"}
	}
	out := releaseAvailability{
		ReasonCode: "ready", ModelID: agent.ModelID, ModelRoute: agent.ModelRoute,
		ModelVersion: model.version, Tools: agent.Tools, Pricing: &agent.Pricing,
	}
	switch {
	case !agent.Enabled:
		out.ReasonCode = "agent_disabled"
	case !w.Enabled:
		out.ReasonCode = "workspace_disabled"
	case !slices.Contains(p.Policy.WorkspaceIDs, w.WorkspaceID) || !agent.allowedBy(p.Policy):
		out.ReasonCode = "policy_denied"
	case agent.ModelID != "" && !model.readyOn(agent.ModelRoute):
		out.ReasonCode = "model_not_ready"
	}
	return out
}

func (op *operation) computeReleasePreflight(d ReleaseDraft, before, after releaseSettings) (ReleasePreflight, []byte, error) {
	out := ReleasePreflight{
		DraftID: d.DraftID, DraftVersion: d.DraftVersion, BaseRevision: d.BaseRevision, AuthorID: d.AuthorID,
		ChangeReasonCode: d.ChangeReasonCode, At: op.now, AffectedWorkspaces: []Scope{}, WorkspaceChecks: []releaseWorkspaceCheck{},
		Changes: releaseChanges(before.json(), after.json()),
	}
	oldAgent, newAgent := before.agent, after.agent
	var deps releaseDependencies
	if d.Target.ProjectID == "" {
		out.ApprovalRequired = catalogApprovalRequired(oldAgent, newAgent)
	} else {
		a, err := op.companyAgent(d.Target.AgentID)
		if err != nil {
			return out, nil, err
		}
		deps.CatalogRevision = a.Revision
		if !before.deleted() {
			oldAgent = &a
		}
		if !after.deleted() {
			newAgent = &a
			out.ApprovalRequired = before.deleted() || !before.delegated() && after.delegated() ||
				!subset(after.effectiveSkills(&a), before.effectiveSkills(&a))
			if !subset(after.assignment.Customization.Skills, a.Skills) {
				out.Blocked = true
			}
		}
		if oldAgent != newAgent {
			changes := releaseChanges(releaseSettings{agent: oldAgent}.json(), releaseSettings{agent: newAgent}.json())
			for _, change := range changes {
				if change.Field == "model_route" || change.Field == "model_id" || change.Field == "tools" ||
					strings.HasPrefix(change.Field, "pricing.") {
					out.Changes = append(out.Changes, change)
				}
			}
		}
	}
	if err := op.row(`SELECT COALESCE((SELECT version FROM gateway_release_governance WHERE project_id=''),0)`).
		Scan(&deps.GlobalGovernanceVersion); err != nil {
		return out, nil, err
	}
	workspaces, err := op.releaseWorkspaces(d.Target)
	if err != nil {
		return out, nil, err
	}
	var p Project
	var models map[string]schedulingModel
	for i := range workspaces {
		w := &workspaces[i]
		if p.ID != w.ProjectID {
			p, err = op.project(w.ProjectID)
			if err != nil {
				return out, nil, err
			}
			models, err = op.schedulingModels(p)
			if err != nil {
				return out, nil, err
			}
		}
		var beforeModel, afterModel schedulingModel
		if oldAgent != nil {
			beforeModel = models[oldAgent.ModelID]
		}
		if newAgent != nil {
			afterModel = models[newAgent.ModelID]
		}
		w.BeforeModelVersion, w.AfterModelVersion = beforeModel.version, afterModel.version
		check := releaseWorkspaceCheck{
			Scope: w.Scope, Before: releaseWorkspaceAvailability(*w, p, oldAgent, beforeModel),
			After: releaseWorkspaceAvailability(*w, p, newAgent, afterModel),
		}
		if check.After.ReasonCode == "policy_denied" || check.After.ReasonCode == "model_not_ready" {
			out.Blocked = true
		}
		if d.Target.ProjectID != "" && newAgent != nil && !subset(after.assignment.Customization.Skills, newAgent.Skills) {
			check.After.ReasonCode = "skill_not_allowed"
		}
		out.AffectedWorkspaces = append(out.AffectedWorkspaces, w.Scope)
		out.WorkspaceChecks = append(out.WorkspaceChecks, check)
	}
	deps.Workspaces = workspaces
	return out, jsonHash(deps), nil
}
