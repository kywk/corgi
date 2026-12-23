package main

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	cp "github.com/whippet/corgi/internal/controlplane"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/platform/audit"
	"github.com/whippet/corgi/internal/platform/database"
)

func (g gateway) workspaceOperations() map[string]cp.Operation {
	return map[string]cp.Operation{
		"listWorkspaces":     g.listWorkspaces,
		"getWorkspace":       g.getWorkspace,
		"createWorkspace":    g.createWorkspace,
		"updateWorkspace":    g.updateWorkspace,
		"putWorkspaceStatus": g.putWorkspaceStatus,
	}
}

type workspaceDTO struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"createdAt"`
}

func toWorkspaceDTO(w identity.AdminWorkspace) workspaceDTO {
	status := "active"
	if !w.Enabled {
		status = "archived"
	}
	return workspaceDTO{ID: w.ID, Name: w.Name, Status: status, CreatedAt: w.CreatedAt.UTC()}
}

// listWorkspaces offers the menu only workspaces that can be worked in. The
// full list shows archived ones to the roles that manage them.
func (g gateway) listWorkspaces(ctx context.Context, c cp.Command) (any, error) {
	rows, err := g.ids.ListAdminWorkspaces(ctx, c.Actor)
	if err != nil {
		return nil, err
	}
	menu := c.Query.Get("view") == "menu"
	items := make([]any, 0, len(rows))
	for _, w := range rows {
		manages := w.Role == "workspace admin" || w.Role == "superadmin"
		switch {
		case !menu && manages:
			items = append(items, toWorkspaceDTO(w))
		case w.Enabled:
			items = append(items, map[string]any{"id": w.ID, "name": w.Name})
		}
	}
	return map[string]any{"workspaces": items}, nil
}

func (g gateway) getWorkspace(ctx context.Context, c cp.Command) (any, error) {
	w, err := g.ids.AdminWorkspace(ctx, c.Actor, c.Path["workspaceId"])
	return toWorkspaceDTO(w), err
}

func (g gateway) createWorkspace(ctx context.Context, c cp.Command) (any, error) {
	var req struct{ ID, Name string }
	if json.Unmarshal(c.Body, &req) != nil {
		return nil, identity.ErrInvalid
	}
	return g.changeWorkspace(ctx, c, req.ID, func(tx pgx.Tx) (identity.AdminWorkspace, error) {
		return identity.CreateWorkspace(ctx, tx, c.Actor, req.ID, strings.TrimSpace(req.Name))
	})
}

func (g gateway) updateWorkspace(ctx context.Context, c cp.Command) (any, error) {
	var req struct{ Name *string }
	if json.Unmarshal(c.Body, &req) != nil {
		return nil, identity.ErrInvalid
	}
	if req.Name == nil {
		return g.getWorkspace(ctx, c)
	}
	id := c.Path["workspaceId"]
	return g.changeWorkspace(ctx, c, id, func(tx pgx.Tx) (identity.AdminWorkspace, error) {
		return identity.RenameWorkspace(ctx, tx, c.Actor, id, strings.TrimSpace(*req.Name))
	})
}

func (g gateway) putWorkspaceStatus(ctx context.Context, c cp.Command) (any, error) {
	var req struct{ Status, Reason string }
	if json.Unmarshal(c.Body, &req) != nil || strings.TrimSpace(req.Reason) == "" {
		return nil, identity.ErrInvalid
	}
	id := c.Path["workspaceId"]
	return g.changeWorkspace(ctx, c, id, func(tx pgx.Tx) (identity.AdminWorkspace, error) {
		return identity.SetWorkspaceEnabled(ctx, tx, c.Actor, id, req.Status == "active")
	})
}

// changeWorkspace records the request in the audit log of the same transaction.
func (g gateway) changeWorkspace(ctx context.Context, c cp.Command, id string, change func(pgx.Tx) (identity.AdminWorkspace, error)) (any, error) {
	var w identity.AdminWorkspace
	err := database.WithTx(ctx, g.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		var err error
		if w, err = change(tx); err != nil {
			return err
		}
		var details map[string]any
		if err = json.Unmarshal(c.Body, &details); err != nil {
			return err
		}
		return audit.Record(ctx, tx, audit.Change{WorkspaceID: id, Subject: id, Details: details})
	})
	return toWorkspaceDTO(w), err
}

// authorizeMember decides operations that depend on workspace membership
// rather than on a role in one active workspace.
func (g gateway) authorizeMember(ctx context.Context, c cp.Command) (decided bool, err error) {
	workspace := c.Path["workspaceId"]
	switch c.Operation {
	case "listWorkspaces", "listEventSubscriptions",
		"rotateConsumerEventSecret", "listConsumerEventDeliveries", "redeliverConsumerEvent":
		return true, nil // These queries filter by authenticated membership.
	case "createWorkspace", "listAdminUsers", "createAdminUser", "updateAdminUser":
		return true, g.ids.RequireSuperadmin(ctx, c.Actor)
	case "getWorkspace":
		return true, g.ids.RequireWorkspaceRole(ctx, c.Actor, workspace, "workspace admin", "superadmin")
	case "putWorkspaceStatus":
		return true, g.ids.RequireWorkspaceRole(ctx, c.Actor, workspace, "superadmin")
	}
	return false, nil
}
