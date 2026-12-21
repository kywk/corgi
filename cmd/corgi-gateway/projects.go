package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/whippet/corgi/internal/catalog"
	cp "github.com/whippet/corgi/internal/controlplane"
	"github.com/whippet/corgi/internal/governance"
)

type projectLimitsDTO struct {
	Capabilities       []string `json:"capabilities"`
	Tools              []string `json:"tools"`
	ResourcePools      []string `json:"resourcePools"`
	ModelIDs           []string `json:"modelIds"`
	MaxConcurrency     int      `json:"maxConcurrency"`
	ModelRequestBudget int      `json:"modelRequestBudget"`
	RateLimitRPS       *int     `json:"rateLimitRps,omitempty"`
}

type projectPolicyDTO struct {
	Capabilities       []string `json:"capabilities"`
	Tools              []string `json:"tools"`
	ResourcePools      []string `json:"resourcePools"`
	ModelIDs           []string `json:"modelIds"`
	MaxConcurrency     int      `json:"maxConcurrency"`
	ModelRequestBudget int      `json:"modelRequestBudget"`
}

type projectDTO struct {
	WorkspaceID           string           `json:"workspaceId"`
	ID                    string           `json:"id"`
	Name                  string           `json:"name"`
	Background            string           `json:"background"`
	PolicyVersion         int64            `json:"policyVersion"`
	Limits                projectLimitsDTO `json:"limits"`
	Policy                projectPolicyDTO `json:"policy"`
	ModelRequestsUsed     int              `json:"modelRequestsUsed"`
	ModelRequestsReserved int              `json:"modelRequestsReserved"`
	Status                string           `json:"status"`
	StatusReason          *string          `json:"statusReason"`
	StatusChangedAt       *time.Time       `json:"statusChangedAt"`
	CreatedAt             time.Time        `json:"createdAt"`
	Slug                  *string          `json:"slug"`
	Revision              int64            `json:"revision"`
}

func (g gateway) listWorkspaces(ctx context.Context, c cp.Command) (any, error) {
	rows, err := g.ids.ListAdminWorkspaces(ctx, c.Actor)
	if err != nil {
		return nil, err
	}
	menu := c.Query.Get("view") == "menu"
	items := make([]map[string]any, 0, len(rows))
	for _, w := range rows {
		item := map[string]any{"id": w.ID, "name": w.Name}
		if !menu && (w.Role == "workspace admin" || w.Role == "superadmin") {
			item["status"] = "active"
			item["createdAt"] = w.CreatedAt.UTC()
		}
		items = append(items, item)
	}
	return map[string]any{"workspaces": items}, nil
}

func (g gateway) scopes(ctx context.Context, actor string) ([]catalog.Scope, error) {
	scopes, err := g.ids.ListAdminScopes(ctx, actor)
	if err != nil {
		return nil, err
	}
	out := make([]catalog.Scope, 0, len(scopes))
	for _, s := range scopes {
		out = append(out, catalog.Scope{WorkspaceID: s.WorkspaceID, ProjectID: s.ProjectID})
	}
	return out, nil
}

func (g gateway) review(ctx context.Context, q catalog.Scope, id string) (governance.DualReview, json.RawMessage, error) {
	return governance.Store{Pool: g.pool}.LoadReview(ctx, q.WorkspaceID, q.ProjectID, id)
}

func (g gateway) projectOperations() map[string]cp.Operation {
	return map[string]cp.Operation{
		"listProjects":             g.listProjects,
		"createProject":            g.createProject,
		"updateProject":            g.updateProject,
		"putConsumerProjectStatus": g.putConsumerProjectStatus,
	}
}

func (g gateway) listProjects(ctx context.Context, c cp.Command) (any, error) {
	menu := c.Query.Get("view") == "menu"
	filterID := c.Query.Get("projectId")
	list, err := g.catalog.ListProjects(ctx, c.Path["workspaceId"], menu)
	if err != nil {
		return nil, err
	}
	if menu {
		items := make([]catalog.ProjectSummary, 0, len(list))
		for _, p := range list {
			if filterID == "" || p.ID == filterID {
				items = append(items, p)
			}
		}
		return map[string]any{"projects": items}, nil
	}
	items := make([]projectDTO, 0, len(list))
	for _, p := range list {
		if filterID == "" || p.ID == filterID {
			items = append(items, summaryToProjectDTO(p))
		}
	}
	return map[string]any{"projects": items}, nil
}

func (g gateway) createProject(ctx context.Context, c cp.Command) (any, error) {
	var req struct {
		Name   string  `json:"name"`
		Slug   *string `json:"slug"`
		Limits *struct {
			MaxConcurrency *int `json:"maxConcurrency"`
			RateLimitRPS   *int `json:"rateLimitRps"`
		} `json:"limits"`
		Policy *struct {
			MaxConcurrency *int `json:"maxConcurrency"`
		} `json:"policy"`
	}
	if json.Unmarshal(c.Body, &req) != nil {
		return nil, catalog.ErrInvalid
	}
	id := newCanonicalProjectID()
	slug := "prj-" + strings.TrimPrefix(id, "prj_")
	if req.Slug != nil && *req.Slug != "" {
		slug = *req.Slug
	}
	var rps, conc *int
	if req.Limits != nil {
		rps, conc = req.Limits.RateLimitRPS, req.Limits.MaxConcurrency
	}
	if conc == nil && req.Policy != nil {
		conc = req.Policy.MaxConcurrency
	}
	ws := c.Path["workspaceId"]
	err := g.catalog.CreateProject(ctx, catalog.Project{
		Scope: catalog.Scope{WorkspaceID: ws, ProjectID: id}, Slug: slug, Name: req.Name,
		RateLimitRPS: rps, MaxConcurrency: conc, Enabled: true,
	})
	if err != nil {
		return nil, err
	}
	created, err := g.catalog.Project(ctx, ws, id)
	if err != nil {
		return nil, err
	}
	return projectToDTO(created, ""), nil
}

func (g gateway) updateProject(ctx context.Context, c cp.Command) (any, error) {
	var req struct {
		Name *string `json:"name"`
		Slug *string `json:"slug"`
	}
	if json.Unmarshal(c.Body, &req) != nil {
		return nil, catalog.ErrInvalid
	}
	updated, err := g.catalog.UpdateProject(ctx, catalog.ProjectUpdate{
		Scope: catalog.Scope{WorkspaceID: c.Path["workspaceId"], ProjectID: c.Path["projectId"]},
		Name:  req.Name,
		Slug:  req.Slug,
	})
	if err != nil {
		return nil, err
	}
	return projectToDTO(updated, ""), nil
}

func (g gateway) putConsumerProjectStatus(ctx context.Context, c cp.Command) (any, error) {
	var req struct {
		Status string `json:"status"`
		Reason string `json:"reason"`
	}
	if json.Unmarshal(c.Body, &req) != nil || req.Status != "archived" {
		return nil, catalog.ErrInvalid
	}
	q := catalog.Scope{WorkspaceID: c.Path["workspaceId"], ProjectID: c.Path["projectId"]}
	archived, err := g.catalog.ArchiveProject(ctx, q, req.Reason)
	if err != nil {
		return nil, err
	}
	return projectToDTO(archived, req.Reason), nil
}

func newCanonicalProjectID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("prj_%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func summaryToProjectDTO(p catalog.ProjectSummary) projectDTO {
	var created time.Time
	if p.CreatedAt != nil {
		created = p.CreatedAt.UTC()
	}
	var conc int
	if p.MaxConcurrency != nil {
		conc = *p.MaxConcurrency
	}
	status := p.Status
	if status == "" {
		status = "active"
	}
	var slug *string
	if p.Slug != "" {
		s := p.Slug
		slug = &s
	}
	return buildProjectDTO(p.WorkspaceID, p.ID, p.Name, status, "", nil, created, slug, p.Version, conc, p.RateLimitRPS)
}

func projectToDTO(p catalog.Project, reason string) projectDTO {
	var conc int
	if p.MaxConcurrency != nil {
		conc = *p.MaxConcurrency
	}
	var changedAt *time.Time
	if p.ArchivedAt != nil {
		t := p.ArchivedAt.UTC()
		changedAt = &t
	}
	var slug *string
	if p.Slug != "" {
		s := p.Slug
		slug = &s
	}
	return buildProjectDTO(p.WorkspaceID, p.ProjectID, p.Name, p.Status(), reason, changedAt, p.CreatedAt.UTC(), slug, p.Version, conc, p.RateLimitRPS)
}

func buildProjectDTO(ws, id, name, status, reason string, changedAt *time.Time, createdAt time.Time, slug *string, ver int64, conc int, rps *int) projectDTO {
	var statusReason *string
	if reason != "" {
		statusReason = &reason
	}
	empty := []string{}
	return projectDTO{
		WorkspaceID: ws, ID: id, Name: name, Background: "", PolicyVersion: 1,
		Limits: projectLimitsDTO{
			Capabilities: empty, Tools: empty, ResourcePools: empty, ModelIDs: empty,
			MaxConcurrency: conc, RateLimitRPS: rps,
		},
		Policy: projectPolicyDTO{
			Capabilities: empty, Tools: empty, ResourcePools: empty, ModelIDs: empty,
			MaxConcurrency: conc,
		},
		Status: status, StatusReason: statusReason, StatusChangedAt: changedAt,
		CreatedAt: createdAt, Slug: slug, Revision: ver,
	}
}
