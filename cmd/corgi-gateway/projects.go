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
	"github.com/whippet/corgi/internal/identity"
)

type projectLimitsDTO struct {
	MaxConcurrency int `json:"maxConcurrency"`
	RateLimitRPS   int `json:"rateLimitRps"`
}

type projectDTO struct {
	WorkspaceID     string           `json:"workspaceId"`
	ID              string           `json:"id"`
	Name            string           `json:"name"`
	Limits          projectLimitsDTO `json:"limits"`
	Status          string           `json:"status"`
	StatusChangedAt *time.Time       `json:"statusChangedAt"`
	CreatedAt       time.Time        `json:"createdAt"`
	Slug            *string          `json:"slug"`
	Revision        int64            `json:"revision"`
}

// projectLimitsInput keeps the current value of a field that is nil.
type projectLimitsInput struct {
	MaxConcurrency *int `json:"maxConcurrency"`
	RateLimitRPS   *int `json:"rateLimitRps"`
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
		"getProject":               g.getProject,
		"createProject":            g.createProject,
		"updateProject":            g.updateProject,
		"putConsumerProjectStatus": g.putConsumerProjectStatus,
	}
}

// visibleProjects returns nil when the actor may see the whole workspace.
func (g gateway) visibleProjects(ctx context.Context, actor, workspace string) (map[string]bool, error) {
	roles, err := g.ids.Assignments(ctx, actor)
	if err != nil {
		return nil, err
	}
	own := map[string]bool{}
	for _, a := range roles {
		switch {
		case a.WorkspaceID != workspace:
		case a.ProjectID != "":
			own[a.ProjectID] = true
		case a.Role != identity.RoleMember:
			return nil, nil
		}
	}
	return own, nil
}

func (g gateway) listProjects(ctx context.Context, c cp.Command) (any, error) {
	workspace, only := c.Path["workspaceId"], c.Query.Get("projectId")
	visible, err := g.visibleProjects(ctx, c.Actor, workspace)
	if err != nil {
		return nil, err
	}
	list, err := g.catalog.ListProjects(ctx, workspace)
	if err != nil {
		return nil, err
	}
	items := []any{}
	for _, p := range list {
		if only != "" && p.ProjectID != only || visible != nil && !visible[p.ProjectID] {
			continue
		}
		if c.Query.Get("view") == "menu" {
			items = append(items, map[string]any{"workspaceId": p.WorkspaceID, "id": p.ProjectID, "name": p.Name, "slug": p.Slug, "status": p.Status()})
		} else {
			items = append(items, projectToDTO(p))
		}
	}
	return map[string]any{"projects": items}, nil
}

func (g gateway) getProject(ctx context.Context, c cp.Command) (any, error) {
	p, err := g.catalog.Project(ctx, c.Path["workspaceId"], c.Path["projectId"])
	if err != nil {
		return nil, err
	}
	return projectToDTO(p), nil
}

func (g gateway) createProject(ctx context.Context, c cp.Command) (any, error) {
	var req struct {
		Name   string
		Slug   *string
		Limits projectLimitsInput
	}
	if json.Unmarshal(c.Body, &req) != nil {
		return nil, catalog.ErrInvalid
	}
	id := newCanonicalProjectID()
	slug := "prj-" + strings.TrimPrefix(id, "prj_")
	if req.Slug != nil && *req.Slug != "" {
		slug = *req.Slug
	}
	ws := c.Path["workspaceId"]
	err := g.catalog.CreateProject(ctx, catalog.Project{
		Scope: catalog.Scope{WorkspaceID: ws, ProjectID: id}, Slug: slug, Name: req.Name,
		RateLimitRPS: req.Limits.RateLimitRPS, MaxConcurrency: req.Limits.MaxConcurrency, Enabled: true,
	})
	if err != nil {
		return nil, err
	}
	created, err := g.catalog.Project(ctx, ws, id)
	if err != nil {
		return nil, err
	}
	return projectToDTO(created), nil
}

func (g gateway) updateProject(ctx context.Context, c cp.Command) (any, error) {
	var req struct {
		Name, Slug *string
		Limits     projectLimitsInput
	}
	if json.Unmarshal(c.Body, &req) != nil {
		return nil, catalog.ErrInvalid
	}
	updated, err := g.catalog.UpdateProject(ctx, catalog.ProjectUpdate{
		Scope: adminProjectScope(c), Name: req.Name, Slug: req.Slug,
		RateLimitRPS: req.Limits.RateLimitRPS, MaxConcurrency: req.Limits.MaxConcurrency,
	})
	if err != nil {
		return nil, err
	}
	return projectToDTO(updated), nil
}

func (g gateway) putConsumerProjectStatus(ctx context.Context, c cp.Command) (any, error) {
	var req struct{ Status, Reason string }
	if json.Unmarshal(c.Body, &req) != nil || req.Status != "archived" {
		return nil, catalog.ErrInvalid
	}
	archived, err := g.catalog.ArchiveProject(ctx, adminProjectScope(c), req.Reason)
	if err != nil {
		return nil, err
	}
	return projectToDTO(archived), nil
}

func newCanonicalProjectID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("prj_%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func projectToDTO(p catalog.Project) projectDTO {
	out := projectDTO{
		WorkspaceID: p.WorkspaceID, ID: p.ProjectID, Name: p.Name, Status: p.Status(),
		StatusChangedAt: utc(p.ArchivedAt), CreatedAt: p.CreatedAt.UTC(), Revision: p.Version,
	}
	if p.Slug != "" {
		out.Slug = &p.Slug
	}
	if p.MaxConcurrency != nil {
		out.Limits.MaxConcurrency = *p.MaxConcurrency
	}
	if p.RateLimitRPS != nil {
		out.Limits.RateLimitRPS = *p.RateLimitRPS
	}
	return out
}
