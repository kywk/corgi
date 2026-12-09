package gateway

import (
	"errors"
	"fmt"

	"github.com/whippet/corgi/internal/agentresources"
)

// Preserve the existing legacy preview until a resource has an explicit
// policy. Its published scope also limits what scoped administrators can read.
func previewAgentResourcesWithPolicyVisibility(op *operation) (reply, error) {
	out, err := previewAgentResources(op)
	if err != nil {
		return out, err
	}
	grant, err := op.agentResourcePolicyReadGrant()
	if err == nil && grant.Role == workbenchSuperadmin {
		return out, nil
	}
	if err != nil && !errors.Is(err, errForbidden) && !errors.Is(err, errNotFound) {
		return reply{}, err
	}
	preview := out.body.(agentResourcePreview)
	var capability string
	if err := op.row(`SELECT capability FROM gateway_company_agents WHERE id=$1`, op.event.AgentID).Scan(&capability); err != nil {
		return reply{}, err
	}
	policies := make(map[string]storedAgentResourcePolicy)
	visible := func(ref agentresources.Ref) (bool, error) {
		p, seen := policies[ref.ResourceID]
		if !seen {
			var err error
			p, err = op.loadAgentResourcePolicy(ref.ResourceID)
			if err != nil {
				return false, err
			}
			policies[ref.ResourceID] = p
		}
		if p.Revision == 0 {
			return true, nil
		}
		rule := p.RuleForProject(op.event.ProjectID)
		return rule.State != agentresources.PlatformPolicyBlocked && rule.ResourceRevision == ref.Revision &&
			rule.Matches(op.event.AgentID, capability), nil
	}
	for group, options := range preview.PlatformOptions {
		kept := make([]agentResourceOption, 0, len(options))
		for _, option := range options {
			ok, err := visible(option.Ref)
			if err != nil {
				return reply{}, err
			}
			if ok {
				kept = append(kept, option)
			}
		}
		preview.PlatformOptions[group] = kept
	}
	if preview.Resolution != nil {
		for i, entry := range preview.Resolution.Entries {
			if entry.Source != "platform_resource" || entry.Ref == nil {
				continue
			}
			ok, err := visible(*entry.Ref)
			if err != nil {
				return reply{}, err
			}
			if !ok {
				preview.Resolution, preview.Requirements = nil, nil
				preview.Blockers = append(preview.Blockers, AgentResourceProblem{Code: "not_found", Field: fmt.Sprintf("/resolution/entries/%d", i)})
				break
			}
		}
	}
	out.body = preview
	return out, nil
}
