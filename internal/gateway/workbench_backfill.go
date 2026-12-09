package gateway

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"
)

type WorkbenchBackfillReport struct {
	Scopes     []WorkbenchScopeReconciliation `json:"scopes"`
	KeyGrants  []WorkbenchKeyGrant            `json:"key_grants"`
	Exceptions []WorkbenchBackfillException   `json:"exceptions"`
}

type WorkbenchScopeReconciliation struct {
	LegacyScope Scope                  `json:"legacy_scope"`
	Mapping     *WorkbenchScopeMapping `json:"mapping,omitempty"`
	Before      WorkbenchInventory     `json:"before"`
	Projected   WorkbenchInventory     `json:"projected"`
	Retained    WorkbenchInventory     `json:"retained"`
}

type WorkbenchInventory struct {
	Counts             map[string]int64   `json:"counts"`
	DiscoverableAgents []string           `json:"discoverable_agents,omitempty"`
	Balances           []WorkbenchBalance `json:"balances,omitempty"`
}

type WorkbenchBalance struct {
	Currency             *string    `json:"currency"`
	PeriodStart          *time.Time `json:"period_start"`
	PeriodEnd            *time.Time `json:"period_end"`
	TaskFeeMinor         *string    `json:"task_fee_minor"`
	EstimatedCostMicros  *string    `json:"estimated_cost_micros"`
	HeldMicros           *string    `json:"held_micros"`
	ReservedHeldMicros   *string    `json:"reserved_held_micros"`
	PendingHeldMicros    *string    `json:"pending_held_micros"`
	PendingModelReceipts int64      `json:"pending_model_receipts"`
}

type WorkbenchKeyGrant struct {
	SourceKeyID string `json:"source_key_id"`
	Scope       Scope  `json:"scope"`
}

type WorkbenchBackfillException struct {
	Reason      string                 `json:"reason"`
	LegacyScope Scope                  `json:"legacy_scope"`
	Candidate   *WorkbenchScopeMapping `json:"candidate,omitempty"`
	SourceKeyID string                 `json:"source_key_id,omitempty"`
}

// BackfillWorkbenchScopes expands the schema and applies explicit ownership
// mappings in a Gateway transaction. The inventory uses the original rows and
// the same cost projection as v1. asOf controls the credential inventory time.
func BackfillWorkbenchScopes(ctx context.Context, db *sql.DB, candidates []WorkbenchScopeMapping, asOf time.Time) (WorkbenchBackfillReport, error) {
	for i, m := range candidates {
		if !validWorkbenchScope(m.LegacyScope) || !validWorkbenchScope(m.Scope) ||
			!validLabel(m.Source, 256) || !validLabel(m.ConfirmedBy, 256) {
			return WorkbenchBackfillReport{}, fmt.Errorf("mapping %d requires both complete scopes, source and confirmed_by", i+1)
		}
	}
	g := &Gateway{db: db}
	if err := g.checkSchemaVersion(ctx); err != nil {
		return WorkbenchBackfillReport{}, fmt.Errorf("check gateway schema: %w", err)
	}
	tx, now, err := g.transaction(ctx)
	if err != nil {
		return WorkbenchBackfillReport{}, err
	}
	defer tx.Rollback()
	if asOf.IsZero() {
		asOf = now
	}
	op := operation{ctx: ctx, tx: tx, now: now, gateway: g}
	mappings, exceptions, err := op.applyWorkbenchMappings(candidates)
	if err != nil {
		return WorkbenchBackfillReport{}, fmt.Errorf("apply workbench scope mappings: %w", err)
	}
	report, err := op.workbenchBackfillReport(mappings, exceptions, asOf)
	if err != nil {
		return WorkbenchBackfillReport{}, fmt.Errorf("reconcile workbench scopes: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return WorkbenchBackfillReport{}, err
	}
	return report, nil
}

func (op *operation) applyWorkbenchMappings(input []WorkbenchScopeMapping) (map[Scope]WorkbenchScopeMapping, []WorkbenchBackfillException, error) {
	rows, err := op.rows(`SELECT ` + workbenchMappingFields + ` FROM gateway_workbench_scope_mappings`)
	if err != nil {
		return nil, nil, err
	}
	current, err := collect(rows, scanWorkbenchMapping)
	if err != nil {
		return nil, nil, err
	}
	applied := make(map[Scope]WorkbenchScopeMapping, len(current))
	for _, m := range current {
		applied[m.LegacyScope] = m
	}
	candidates, exceptions := selectWorkbenchMappings(input, applied)
	for _, m := range candidates {
		reason, err := op.insertWorkbenchMapping(m)
		if err != nil {
			return nil, nil, err
		}
		if reason != "" {
			exceptions = append(exceptions, WorkbenchBackfillException{Reason: reason, LegacyScope: m.LegacyScope, Candidate: &m})
			continue
		}
		applied[m.LegacyScope] = m
	}
	return applied, exceptions, nil
}

func selectWorkbenchMappings(input []WorkbenchScopeMapping, applied map[Scope]WorkbenchScopeMapping) ([]WorkbenchScopeMapping, []WorkbenchBackfillException) {
	byLegacy, byProject := map[Scope]int{}, map[string]int{}
	seen := map[WorkbenchScopeMapping]bool{}
	var distinct []WorkbenchScopeMapping
	for _, m := range input {
		if seen[m] {
			continue
		}
		seen[m] = true
		byLegacy[m.LegacyScope]++
		byProject[m.Scope.ProjectID]++
		distinct = append(distinct, m)
	}

	var ready []WorkbenchScopeMapping
	exceptions := []WorkbenchBackfillException{}
	for _, m := range distinct {
		old, exists := applied[m.LegacyScope]
		if exists && old == m {
			continue
		}
		var reason string
		switch {
		case exists:
			reason = "existing_mapping_conflict"
		case byLegacy[m.LegacyScope] > 1:
			reason = "ambiguous_source"
		case byProject[m.Scope.ProjectID] > 1:
			reason = "target_project_collision"
		default:
			ready = append(ready, m)
			continue
		}
		exceptions = append(exceptions, WorkbenchBackfillException{Reason: reason, LegacyScope: m.LegacyScope, Candidate: &m})
	}
	return ready, exceptions
}

func (op *operation) insertWorkbenchMapping(m WorkbenchScopeMapping) (string, error) {
	var sourceExists, projectExists bool
	if err := op.row(`SELECT EXISTS (SELECT 1 FROM gateway_workspaces WHERE project_id=$1 AND id=$2),
		EXISTS (SELECT 1 FROM gateway_workbench_projects WHERE id=$3)`,
		m.LegacyScope.ProjectID, m.LegacyScope.WorkspaceID, m.Scope.ProjectID).Scan(&sourceExists, &projectExists); err != nil {
		return "", err
	}
	if !sourceExists {
		return "missing_legacy_workspace", nil
	}
	if projectExists {
		return "target_project_collision", nil
	}
	if _, err := op.exec(`INSERT INTO gateway_workbench_workspaces (id) VALUES ($1) ON CONFLICT (id) DO NOTHING`,
		m.Scope.WorkspaceID); err != nil {
		return "", err
	}
	if _, err := op.exec(`INSERT INTO gateway_workbench_projects (id,workspace_id) VALUES ($1,$2)`,
		m.Scope.ProjectID, m.Scope.WorkspaceID); err != nil {
		return "", err
	}
	_, err := op.exec(`INSERT INTO gateway_workbench_scope_mappings (`+workbenchMappingFields+`) VALUES ($1,$2,$3,$4,$5,$6)`,
		m.LegacyScope.ProjectID, m.LegacyScope.WorkspaceID, m.Scope.ProjectID, m.Scope.WorkspaceID, m.Source, m.ConfirmedBy)
	return "", err
}

func (op *operation) workbenchBackfillReport(mappings map[Scope]WorkbenchScopeMapping, exceptions []WorkbenchBackfillException, asOf time.Time) (WorkbenchBackfillReport, error) {
	report := WorkbenchBackfillReport{Scopes: []WorkbenchScopeReconciliation{}, KeyGrants: []WorkbenchKeyGrant{}, Exceptions: exceptions}
	byScope := map[Scope]*WorkbenchScopeReconciliation{}
	getScope := func(legacy Scope) *WorkbenchScopeReconciliation {
		if s := byScope[legacy]; s != nil {
			return s
		}
		s := &WorkbenchScopeReconciliation{
			LegacyScope: legacy, Before: WorkbenchInventory{Counts: map[string]int64{}},
			Projected: WorkbenchInventory{Counts: map[string]int64{}}, Retained: WorkbenchInventory{Counts: map[string]int64{}},
		}
		if m, ok := mappings[legacy]; ok {
			s.Mapping = &m
		}
		byScope[legacy] = s
		return s
	}
	if err := op.readWorkbenchCounts(getScope); err != nil {
		return report, err
	}
	if err := op.readWorkbenchBalances(getScope); err != nil {
		return report, err
	}
	if err := op.readWorkbenchGrants(getScope, &report, asOf); err != nil {
		return report, err
	}
	for _, s := range byScope {
		report.Scopes = append(report.Scopes, *s)
	}
	slices.SortFunc(report.Scopes, func(a, b WorkbenchScopeReconciliation) int {
		return cmp.Or(cmp.Compare(a.LegacyScope.ProjectID, b.LegacyScope.ProjectID),
			cmp.Compare(a.LegacyScope.WorkspaceID, b.LegacyScope.WorkspaceID))
	})
	for i := range report.Scopes {
		s := &report.Scopes[i]
		if s.Mapping == nil && (s.LegacyScope.WorkspaceID != "" ||
			s.LegacyScope.ProjectID != "" && s.Before.Counts["legacy_projects"] == 0) {
			reason := "unclaimed_scope"
			if s.Before.Counts["workspace_pairs"] == 0 {
				reason = "orphaned_scope"
			}
			report.Exceptions = append(report.Exceptions, WorkbenchBackfillException{Reason: reason, LegacyScope: s.LegacyScope})
		}
		if s.Before.Counts["assignments"] > 0 {
			if err := op.readWorkbenchTargets(s); err != nil {
				return report, err
			}
		}
	}
	return report, nil
}

func (op *operation) readWorkbenchTargets(s *WorkbenchScopeReconciliation) error {
	legacy := s.LegacyScope
	op.actor.Identity = Identity{Role: RoleProject, ProjectID: legacy.ProjectID, WorkspaceIDs: []string{legacy.WorkspaceID}}
	p, err := op.workspace(legacy.WorkspaceID, false)
	if errors.Is(err, errNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	agents, err := op.listCompanyAgents(p, legacy.WorkspaceID)
	if err != nil {
		return err
	}
	for _, a := range agents {
		s.Before.DiscoverableAgents = append(s.Before.DiscoverableAgents, a.ID)
	}
	slices.Sort(s.Before.DiscoverableAgents)
	if s.Mapping == nil {
		s.Retained.DiscoverableAgents = s.Before.DiscoverableAgents
	} else {
		s.Projected.DiscoverableAgents = s.Before.DiscoverableAgents
	}
	return nil
}
