package gateway

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/lib/pq"
	"github.com/whippet/corgi/internal/agentresources"
)

type workbenchPublicationCheck struct {
	Target       WorkbenchTarget            `json:"target"`
	AgentID      string                     `json:"agent_id"`
	ReasonCode   string                     `json:"reason_code"`
	Field        string                     `json:"field,omitempty"`
	PlatformCase *PlatformCaseMountLocation `json:"platform_case,omitempty"`
}

type workbenchResourceDependency struct {
	agentresources.Ref
	Archived         bool
	Revoked          bool
	Purged           bool
	PolicyRevision   int64
	SelectionVersion int64
	LastEmergency    *time.Time
}

type workbenchPublicationDependencies struct {
	GrantVersions    []int64
	PolicyVersion    int64
	WorkspaceVersion int64
	Checks           []workbenchPublicationCheck
	Snapshots        [][]byte
	Models           []workbenchDispatchModel
	Resources        []workbenchResourceDependency
}

func (op *operation) workbenchPublicationResourceDependencies(project string, refs []agentresources.Ref) ([]workbenchResourceDependency, error) {
	if len(refs) == 0 {
		return nil, nil
	}
	ids, revisions := make([]string, 0, len(refs)), make([]int64, 0, len(refs))
	for _, ref := range refs {
		ids, revisions = append(ids, ref.ResourceID), append(revisions, ref.Revision)
	}
	rows, err := op.rows(`SELECT wanted.resource_id,wanted.revision,r.archive IS NOT NULL,x.revocation IS NOT NULL,
		v.body_purged_at IS NOT NULL,COALESCE(c.revision,0),COALESCE(s.selection_version,0),
		(SELECT max(e.created_at) FROM gateway_agent_resource_policy_emergency_blocks b
		 JOIN gateway_agent_resource_policy_emergencies e ON e.id=b.operation_id
		 WHERE b.resource_id=r.id AND (b.project_id IS NULL OR b.project_id=$3))
		FROM (SELECT DISTINCT * FROM unnest($1::text[],$2::bigint[]) AS pin(resource_id,revision)) wanted
		JOIN gateway_agent_resources r ON r.id=wanted.resource_id AND (r.project_id IS NULL OR r.project_id=$3)
		JOIN gateway_agent_resource_versions v ON v.resource_id=r.id AND v.revision=wanted.revision
		LEFT JOIN gateway_agent_resource_revocations x ON x.resource_id=r.id AND x.revision=v.revision
		LEFT JOIN gateway_agent_resource_policy_current c ON c.resource_id=r.id
		LEFT JOIN gateway_agent_resource_policy_selections s ON s.resource_id=r.id AND s.project_id=$3
		ORDER BY wanted.resource_id,wanted.revision`, pq.Array(ids), pq.Array(revisions), project)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (workbenchResourceDependency, error) {
		var d workbenchResourceDependency
		err := row.Scan(&d.ResourceID, &d.Revision, &d.Archived, &d.Revoked, &d.Purged,
			&d.PolicyRevision, &d.SelectionVersion, &d.LastEmergency)
		asUTC(d.LastEmergency)
		return d, err
	})
}

func workbenchNewArchivedReference(before, after *workbenchPublicationSettings, target WorkbenchTarget, agentID string,
	archived map[agentresources.Ref]bool) bool {
	var priorAgent, priorGroup workbenchResourceMounts
	if before != nil {
		priorAgent = before.Agents[agentID].Resources
		if target.Type == "group" {
			priorGroup = before.Groups[target.ID].Resources
		}
	}
	newlyArchived := func(before, after workbenchResourceMounts) bool {
		prior := before.references()
		return slices.ContainsFunc(after.references(), func(ref agentresources.Ref) bool {
			return archived[ref] && !slices.Contains(prior, ref)
		})
	}
	return newlyArchived(priorAgent, after.Agents[agentID].Resources) ||
		target.Type == "group" && newlyArchived(priorGroup, after.Groups[target.ID].Resources)
}

func (op *operation) computeWorkbenchPublicationPreflight(d ReleaseDraft, before, after releaseSettings) (ReleasePreflight, []byte, error) {
	scope := d.Target.Scope
	out := ReleasePreflight{
		DraftID: d.DraftID, DraftVersion: d.DraftVersion, BaseRevision: d.BaseRevision,
		AuthorID: d.AuthorID, ChangeReasonCode: d.ChangeReasonCode, At: op.now,
		AffectedWorkspaces: []Scope{scope}, WorkspaceChecks: []releaseWorkspaceCheck{},
		Changes: releaseChanges(before.json(), after.json()), ApprovalRequired: true,
	}
	project, version, projectErr := op.workbenchReleaseProject(scope)
	if projectErr != nil && !errors.Is(projectErr, errPolicy) {
		return out, nil, projectErr
	}
	settings := after.publication
	var refs []agentresources.Ref
	var targets []WorkbenchTarget
	for _, id := range settings.DirectAgentIDs {
		targets = append(targets, WorkbenchTarget{Type: "agent", ID: id})
	}
	for _, id := range slices.Sorted(maps.Keys(settings.Groups)) {
		targets = append(targets, WorkbenchTarget{Type: "group", ID: id})
		refs = append(refs, settings.Groups[id].Resources.references()...)
	}
	for _, agent := range settings.Agents {
		refs = append(refs, agent.Resources.references()...)
	}
	explicit, err := op.workbenchPublicationResourceDependencies(project.ID, refs)
	if err != nil {
		return out, nil, err
	}
	archived := make(map[agentresources.Ref]bool, len(explicit))
	for _, dep := range explicit {
		archived[dep.Ref] = dep.Archived
	}
	deps := workbenchPublicationDependencies{PolicyVersion: project.PolicyVersion, WorkspaceVersion: version}
	platformCases, err := op.platformCasePolicies(scope, "")
	if err != nil {
		return out, nil, err
	}
	var effective []agentresources.Ref
	for _, target := range targets {
		binding, formal := settings.binding(target)
		if formal {
			ok, err := op.checkPublicationBinding(scope, binding)
			if err != nil {
				return out, nil, err
			}
			if !ok {
				out.Blocked = true
				out.TargetChecks = append(out.TargetChecks, workbenchPublicationCheck{Target: target, ReasonCode: "publication_binding_conflict"})
				continue
			}
		}
		for _, agentID := range settings.members(target) {
			check := workbenchPublicationCheck{Target: target, AgentID: agentID, ReasonCode: "ready"}
			pin := settings.Agents[agentID]
			if formal {
				grant, err := op.checkPublicationMember(scope, agentID, pin)
				if err != nil {
					return out, nil, err
				}
				deps.GrantVersions = append(deps.GrantVersions, grant)
				mounts := settings.Groups[target.ID].Resources
				switch {
				case !pin.Contract.supports(binding.Contract):
					check.ReasonCode = "contract_incompatible"
				case grant == 0:
					check.ReasonCode = "publication_member_unavailable"
				case pin.RemoteRevision > 0 && target.Type == "group" && (mounts.Harness != nil || len(mounts.Skills) > 0):
					check.ReasonCode = "remote_resource_mount"
				}
				if check.ReasonCode != "ready" {
					out.Blocked = true
					out.TargetChecks = append(out.TargetChecks, check)
					continue
				}
			}
			resolveErr := projectErr
			if resolveErr == nil && workbenchNewArchivedReference(before.publication, settings, target, agentID, archived) {
				resolveErr = errAgentResourceArchived
			}
			if resolveErr == nil && pin.RemoteRevision == 0 {
				var config WorkbenchAttemptConfiguration
				config, resolveErr = op.workbenchConfiguration(project, scope, settings, d.BaseRevision+1, target, agentID, time.Time{})
				if resolveErr == nil && formal && config.Snapshot.Capability != pin.Contract.capability() {
					resolveErr = errPolicy
				}
				var model workbenchDispatchModel
				if resolveErr == nil {
					model, resolveErr = (workbenchDispatchOwners{}).binding(op, scope, config.Snapshot)
				}
				if resolveErr == nil && len(platformCases) != 0 && (target.Type == "agent" || !settings.Groups[target.ID].Disabled) {
					resolveErr = op.validateWorkbenchPlatformCaseMounts(project, scope, before.publication, d.BaseRevision, target,
						agentID, config.Snapshot, platformCases)
				}
				if resolveErr == nil {
					deps.Models = append(deps.Models, model)
					deps.Snapshots = append(deps.Snapshots, jsonHash(config.Snapshot))
					effective = append(effective, workbenchEffectiveRefs(resolvedResourceConfiguration{
						manifest: config.Snapshot.Resources, policy: config.Snapshot.ResourcePolicy,
					})...)
				}
			}
			if resolveErr != nil {
				var fault *apiError
				if !errors.As(resolveErr, &fault) || fault.status >= 500 {
					return out, nil, resolveErr
				}
				out.Blocked, check.ReasonCode = true, fault.Code
				var problem *agentResourceError
				if errors.As(resolveErr, &problem) {
					check.Field, check.PlatformCase = problem.Field, problem.PlatformCase
				}
			}
			out.TargetChecks = append(out.TargetChecks, check)
		}
	}
	deps.Checks = out.TargetChecks
	deps.Resources, err = op.workbenchPublicationResourceDependencies(project.ID, append(refs, effective...))
	if err != nil {
		return out, nil, err
	}
	return out, jsonHash(deps), nil
}

func (op *operation) validateWorkbenchPlatformCaseMounts(project Project, scope Scope, prior *workbenchPublicationSettings,
	priorRevision int64, target WorkbenchTarget, agentID string, next CompanyAgentSnapshot, policies []platformCasePolicy) error {
	var before platformCaseMounts
	if prior != nil && slices.Contains(prior.members(target), agentID) && (target.Type == "agent" || !prior.Groups[target.ID].Disabled) {
		config, err := op.workbenchConfiguration(project, scope, prior, priorRevision, target, agentID, time.Time{})
		if err == nil {
			s := config.Snapshot
			before = platformCaseMounts{s.AgentID, s.Capability, manifestRefs(s.Resources)}
		} else if _, known := previewResourceProblem(err, ""); !known {
			return err
		}
	}
	return op.validateNewPlatformCaseMounts(scope, before, platformCaseMounts{next.AgentID, next.Capability, manifestRefs(next.Resources)},
		policies, func(ref agentresources.Ref) string {
			index := slices.IndexFunc(next.Resources.Entries, func(entry agentresources.Entry) bool {
				return entry.Ref != nil && *entry.Ref == ref
			})
			return fmt.Sprintf("/resources/%d", index)
		})
}
