package gateway

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"time"

	"github.com/whippet/corgi/internal/agentresources"
	"github.com/whippet/corgi/internal/rudysandbox"
)

type platformAcceptanceCase struct {
	ID         string                  `json:"case_id"`
	Title      string                  `json:"title"`
	Input      json.RawMessage         `json:"input"`
	Assertions []rudysandbox.Assertion `json:"assertions"`
}

func validatePlatformAcceptanceCases(kind string, rules agentresources.PlatformPolicyRules, cases []platformAcceptanceCase) error {
	if cases == nil {
		return nil
	}
	const field = "/settings/platform_cases"
	required := rules.Baseline.State == agentresources.PlatformPolicyRequired ||
		slices.ContainsFunc(rules.ProjectOverrides, func(override agentresources.PlatformPolicyProjectOverride) bool {
			return override.Rule.State == agentresources.PlatformPolicyRequired
		})
	if kind != "harness" || !required || len(cases) < 1 || len(cases) > rudysandbox.MaxCases {
		return invalidAgentResourceField(field, "Expected 1–10 platform cases for a Harness with a required rule")
	}
	seen := make(map[string]bool, len(cases))
	for i, c := range cases {
		path := fmt.Sprintf("%s/%d", field, i)
		if !validRudySandboxCaseInput(c.ID, c.Title, c.Input, c.Assertions) || seen[c.ID] {
			return invalidAgentResourceField(path, "Invalid or repeated platform case")
		}
		seen[c.ID] = true
		for j, assertion := range c.Assertions {
			if (assertion.Kind != "output_equals" && assertion.Kind != "output_contains") || !validLabel(assertion.Expected, 2048) {
				return invalidAgentResourceField(fmt.Sprintf("%s/assertions/%d", path, j), "Expected an output assertion")
			}
		}
	}
	return nil
}

type platformCasePolicyRef struct {
	ResourceID string `json:"resource_id"`
	Revision   int64  `json:"revision"`
}

type PlatformCaseMountLocation struct {
	PlatformPolicy platformCasePolicyRef `json:"platform_policy"`
	Resource       agentresources.Ref    `json:"resource"`
	CaseIDs        []string              `json:"case_ids"`
}

type platformCasePolicy struct {
	Ref      platformCasePolicyRef
	Rule     agentresources.PlatformPolicyRule
	Source   string
	Cases    []rudysandbox.Case
	Required bool
}

type rudyPlatformCaseResults struct {
	Policy          platformCasePolicyRef `json:"platform_policy"`
	HarnessRevision int64                 `json:"harness_revision"`
	Required        bool                  `json:"required"`
	Cases           []rudyRequiredCase    `json:"cases"`
}

func (op *operation) platformCasePolicies(scope Scope, resourceID string) ([]platformCasePolicy, error) {
	rows, err := op.rows(`SELECT v.resource_id,v.revision,COALESCE(o.rule,v.baseline),
		CASE WHEN o.rule IS NULL THEN 'baseline' ELSE 'project_override' END,v.platform_cases
		FROM gateway_agent_resource_policy_current c
		JOIN gateway_agent_resource_policy_versions v ON v.resource_id=c.resource_id AND v.revision=c.revision
		LEFT JOIN gateway_agent_resource_policy_project_overrides o ON o.resource_id=v.resource_id
			AND o.policy_revision=v.revision AND o.workspace_id=$1 AND o.project_id=$2
		WHERE v.platform_cases IS NOT NULL AND ($3='' OR v.resource_id=$3) AND COALESCE(o.rule,v.baseline)->>'state'='required'
		AND NOT EXISTS (SELECT 1 FROM gateway_agent_resource_policy_emergency_blocks b WHERE b.resource_id=v.resource_id
			AND (b.workspace_id IS NULL OR (b.workspace_id=$1 AND b.project_id=$2)) AND b.restored_by_revision IS NULL)
		ORDER BY v.resource_id COLLATE "C"`, scope.WorkspaceID, scope.ProjectID, resourceID)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (platformCasePolicy, error) {
		var p platformCasePolicy
		var rule, cases []byte
		if err := row.Scan(&p.Ref.ResourceID, &p.Ref.Revision, &rule, &p.Source, &cases); err != nil {
			return p, err
		}
		return p, decodeAgentResourcePolicyColumns(policyJSONColumn{rule, &p.Rule}, policyJSONColumn{cases, &p.Cases})
	})
}

func (op *operation) platformCaseHarness(policy platformCasePolicy) (*rudysandbox.PlatformHarness, error) {
	ref := AgentResourceReference{ResourceID: policy.Ref.ResourceID, Revision: policy.Rule.ResourceRevision}
	v, err := op.lookupAgentResourceVersion(Scope{}, ref, true)
	if errors.Is(err, errNotFound) || err == nil && (v.Revocation != nil || v.Settings == nil) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &rudysandbox.PlatformHarness{ResourceID: ref.ResourceID, ResourceRevision: ref.Revision, PolicyRevision: policy.Ref.Revision,
		PolicySource: policy.Source, Text: v.Settings.TextBody, SHA256: v.TextSHA256}, nil
}

func assignmentLibraryRefs(a *WorkspaceAgentAssignment) []agentresources.Ref {
	custom := assignmentResourceSettings(a)
	return append(slices.Clone(custom.HarnessRefs), custom.ProjectSkillRefs...)
}

func (p *workbenchPublicationSettings) activeResourceTargets() []WorkbenchTarget {
	targets := make([]WorkbenchTarget, 0, len(p.DirectAgentIDs)+len(p.Groups))
	for _, id := range p.DirectAgentIDs {
		targets = append(targets, WorkbenchTarget{Type: "agent", ID: id})
	}
	for _, id := range slices.Sorted(maps.Keys(p.Groups)) {
		if !p.Groups[id].Disabled {
			targets = append(targets, WorkbenchTarget{Type: "group", ID: id})
		}
	}
	return targets
}

func manifestRefs(manifest *agentresources.Manifest) []agentresources.Ref {
	var refs []agentresources.Ref
	if manifest != nil {
		for _, entry := range manifest.Entries {
			if entry.Ref != nil {
				refs = append(refs, *entry.Ref)
			}
		}
	}
	return refs
}

// An unmounted resource can try a suite for a future mount. Only suites that
// already share an assignment or published route with this resource block a
// resource release. New mounts check the fixed version separately.
func (op *operation) resourcePlatformCasePolicies(r storedAgentResource, onlyRequired bool) ([]platformCasePolicy, error) {
	if r.ProjectID == "" {
		return nil, nil
	}
	scope := r.ownerScope()
	policies, err := op.platformCasePolicies(scope, "")
	if err != nil || len(policies) == 0 {
		return nil, err
	}
	project, err := op.project(scope.WorkspaceID, scope.ProjectID)
	if err != nil {
		return nil, err
	}
	assignments, err := op.projectResourcePolicyAssignments(project)
	if err != nil {
		return nil, err
	}
	mounted := func(refs []agentresources.Ref) bool {
		return slices.ContainsFunc(refs, func(ref agentresources.Ref) bool { return ref.ResourceID == r.ResourceID })
	}
	applicable := make(map[platformCasePolicyRef]bool, len(policies))
	observe := func(agent CompanyAgent, usesResource bool) {
		for i := range policies {
			p := &policies[i]
			if policyRuleApplies(p.Rule, agent) {
				applicable[p.Ref] = true
				p.Required = p.Required || usesResource
			}
		}
	}
	for _, a := range assignments {
		observe(a.Agent, mounted(assignmentLibraryRefs(&a)))
	}
	revision, settings, err := op.workbenchPublishedSettings(scope, 0)
	if err != nil && !errors.Is(err, errNotFound) {
		return nil, err
	}
	if settings != nil {
		for _, target := range settings.activeResourceTargets() {
			for _, agentID := range settings.members(target) {
				assignment, err := op.workbenchPinnedAssignment(scope, agentID, settings.Agents[agentID])
				if errors.Is(err, errNotFound) || errors.Is(err, errPolicy) {
					continue
				}
				if err != nil {
					return nil, err
				}
				usesResource := mounted(assignmentLibraryRefs(&assignment))
				if !usesResource && (mounted(settings.Agents[agentID].Resources.references()) ||
					target.Type == "group" && mounted(settings.Groups[target.ID].Resources.references())) {
					config, err := op.workbenchConfiguration(project, scope, settings, revision, target, agentID, time.Time{})
					if err != nil {
						if _, known := previewResourceProblem(err, ""); !known {
							return nil, err
						}
					} else {
						usesResource = mounted(manifestRefs(config.Snapshot.Resources))
					}
				}
				observe(assignment.Agent, usesResource)
			}
		}
	}
	return slices.DeleteFunc(policies, func(p platformCasePolicy) bool { return !applicable[p.Ref] || onlyRequired && !p.Required }), nil
}

func (op *operation) rudyPlatformCases(r storedAgentResource, d, baseline storedAgentResourceDraft,
	plan *rudyResourcePlan, compare bool) ([]rudyPlatformCaseResults, error) {
	policies, err := op.resourcePlatformCasePolicies(r, !compare)
	if err != nil || len(policies) == 0 {
		return nil, err
	}
	results := make([]rudyPlatformCaseResults, 0, len(policies))
	for _, policy := range policies {
		cases, err := op.rudyPlatformCaseEvidence(r, d, baseline, plan, policy, compare)
		if err != nil {
			return nil, err
		}
		results = append(results, rudyPlatformCaseResults{Policy: policy.Ref, HarnessRevision: policy.Rule.ResourceRevision, Required: policy.Required, Cases: cases})
	}
	return results, nil
}

func (op *operation) rudyPlatformCaseEvidence(r storedAgentResource, d, baseline storedAgentResourceDraft,
	plan *rudyResourcePlan, policy platformCasePolicy, compare bool) ([]rudyRequiredCase, error) {
	reason := "rudy_plan_required"
	if plan != nil {
		harness, err := op.platformCaseHarness(policy)
		if err != nil {
			return nil, err
		}
		if harness != nil {
			req := *plan
			req.Request.Cases = policy.Cases
			return op.rudyRequiredCases(r, d, baseline, req, compare, &policy.Ref)
		}
		reason = "platform_harness_unavailable"
	}
	cases := make([]rudyRequiredCase, 0, len(policy.Cases))
	for _, c := range policy.Cases {
		cases = append(cases, rudyRequiredCase{ID: c.ID, Title: c.Title, Candidate: rudyCaseEvidence{Status: "not_verified", Reason: reason}})
	}
	return cases, nil
}

const (
	platformCasesRequired = "platform_cases_required"
	platformCasesFailed   = "platform_cases_failed"
)

func platformCaseBlockers(suites []rudyPlatformCaseResults) []AgentResourceProblem {
	var blockers []AgentResourceProblem
	for i, suite := range suites {
		for j, c := range suite.Cases {
			if c.Candidate.Status != "passed" {
				blockers = append(blockers, AgentResourceProblem{Code: platformCaseReason(c.Candidate.Status), Field: fmt.Sprintf("/platform_cases/%d/cases/%d", i, j)})
			}
		}
	}
	return blockers
}

func platformCaseReason(status string) string {
	if status == "failed" {
		return platformCasesFailed
	}
	return platformCasesRequired
}

func platformCaseError(problem AgentResourceProblem) error {
	return &agentResourceError{AgentResourceProblem: problem, status: http.StatusConflict, Message: "Current passing platform case evidence is required"}
}

func (op *operation) rudySandboxPlatformPolicy(run rudySandboxRun) (*platformCasePolicy, error) {
	policies, err := op.platformCasePolicies(run.Scope, run.PlatformPolicy.ResourceID)
	if err != nil || len(policies) == 0 || policies[0].Ref != *run.PlatformPolicy {
		return nil, err
	}
	harness, err := op.platformCaseHarness(policies[0])
	if err != nil || harness == nil {
		return nil, err
	}
	return &policies[0], nil
}

type platformCaseMounts struct {
	agentID, capability string
	refs                []agentresources.Ref
}

func (op *operation) validateNewPlatformCaseMounts(scope Scope, before, after platformCaseMounts,
	policies []platformCasePolicy, referenceField func(agentresources.Ref) string) error {
	for _, policy := range policies {
		if !policy.Rule.Matches(after.agentID, after.capability) {
			continue
		}
		for _, ref := range after.refs {
			if policy.Rule.Matches(before.agentID, before.capability) && slices.Contains(before.refs, ref) {
				continue
			}
			v, err := op.lookupAgentResourceVersion(scope, AgentResourceReference(ref), true)
			if errors.Is(err, errNotFound) { // The resource is owned by the platform.
				continue
			}
			if err != nil {
				return err
			}
			if v.RudyEvidence != nil && slices.ContainsFunc(v.RudyEvidence.PlatformCases, func(suite rudyPlatformCaseResults) bool {
				return suite.Policy == policy.Ref && suite.HarnessRevision == policy.Rule.ResourceRevision
			}) {
				continue // This immutable version passed at its resource release.
			}
			cases, err := op.platformCaseMountEvidence(scope, v, policy)
			if err != nil {
				return err
			}
			var caseIDs []string
			code := platformCasesRequired
			for _, c := range cases {
				if c.Baseline != nil && c.Baseline.Status == "passed" {
					continue
				}
				caseIDs = append(caseIDs, c.ID)
				if c.Baseline != nil && c.Baseline.Status == "failed" {
					code = platformCasesFailed
				}
			}
			if len(caseIDs) != 0 {
				return platformCaseError(AgentResourceProblem{Code: code, Field: referenceField(ref),
					PlatformCase: &PlatformCaseMountLocation{PlatformPolicy: policy.Ref, Resource: ref, CaseIDs: caseIDs}})
			}
		}
	}
	return nil
}

func (op *operation) platformCaseMountEvidence(scope Scope, v AgentResourceVersionLookup, policy platformCasePolicy) ([]rudyRequiredCase, error) {
	r, err := scanAgentResource(op.row(`SELECT `+agentResourceFields+agentResourceData+`
		WHERE r.workspace_id=$1 AND r.project_id=$2 AND r.id=$3`, scope.WorkspaceID, scope.ProjectID, v.ResourceID))
	if err != nil {
		return nil, err
	}
	var plan *rudyResourcePlan
	var baseline storedAgentResourceDraft
	if r.LatestRevision == v.Revision {
		plan, err = op.loadRudyResourcePlan(r.ResourceID)
		if err != nil {
			return nil, err
		}
		if plan != nil {
			baseline, err = op.rudySandboxVersion(r, v.Revision)
			if err != nil {
				return nil, err
			}
		}
	}
	return op.rudyPlatformCaseEvidence(r, storedAgentResourceDraft{}, baseline, plan, policy, true)
}
