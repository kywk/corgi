package main

import (
	"context"
	"encoding/json"
	"os"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/catalog"
	cp "github.com/whippet/corgi/internal/controlplane"
	"github.com/whippet/corgi/internal/governance"
	"github.com/whippet/corgi/internal/scheduler"
)

func (g gateway) subprojectAdminOperations() map[string]cp.Operation {
	return map[string]cp.Operation{
		"listAdminSubprojects":   g.listAdminSubprojects,
		"adminRenameSubproject":  g.changeChild(false),
		"adminArchiveSubproject": g.changeChild(true),
		"listSubprojectAccess": func(ctx context.Context, c cp.Command) (any, error) {
			grants, err := g.catalog.ChildAccess(ctx, adminProjectScope(c))
			return map[string]any{"grants": grants}, err
		},
		"createSubprojectAccess": g.changeChildGrant,
		"updateSubprojectAccess": g.changeChildGrant,
		"updateSubprojectPolicy": g.changeChildPolicy,
	}
}

func (g gateway) listAdminSubprojects(ctx context.Context, c cp.Command) (any, error) {
	o, err := g.catalog.AdminSubprojects(ctx, adminProjectScope(c), strings.Fields(os.Getenv("GATEWAY_SUBPROJECT_CREATORS")))
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(o.Children))
	for i, x := range o.Children {
		ids[i] = x.ProjectID
	}
	activity, err := scheduler.LastProjectTasks(ctx, g.catalog.Pool, c.Path["workspaceId"], ids)
	if err != nil {
		return nil, err
	}
	children := make([]map[string]any, 0, len(o.Children))
	for _, x := range o.Children {
		v := toCPChild(x.Subproject).Summary()
		v["workspaceId"], v["accessClient"] = x.WorkspaceID, x.Client
		v["createdAt"], v["lastUsedAt"] = x.Created.UTC(), nil
		if at, ok := activity[x.ProjectID]; ok {
			v["lastUsedAt"] = at
		}
		children = append(children, v)
	}
	return map[string]any{"revision": o.Revision, "limit": o.Limit, "activeCount": o.Active, "pendingCount": o.Pending, "clients": o.Clients, "subprojects": children}, nil
}

func (g gateway) changeChild(archive bool) cp.Operation {
	return func(ctx context.Context, c cp.Command) (any, error) {
		var in catalog.ChildChange
		if json.Unmarshal(c.Body, &in) != nil {
			return nil, catalog.ErrInvalid
		}
		in.Archive = archive
		x, err := g.catalog.ChangeChild(ctx, adminProjectScope(c), in)
		return toCPChild(x).Summary(), err
	}
}

func (g gateway) changeChildGrant(ctx context.Context, c cp.Command) (any, error) {
	var in catalog.GrantChange
	if json.Unmarshal(c.Body, &in) != nil {
		return nil, catalog.ErrInvalid
	}
	in.ID = c.Path["grantId"]
	return g.catalog.ChangeChildAccess(ctx, adminProjectScope(c), in)
}

func (g gateway) changeChildPolicy(ctx context.Context, c cp.Command) (any, error) {
	var in catalog.ChildPolicy
	if json.Unmarshal(c.Body, &in) != nil {
		return nil, catalog.ErrInvalid
	}
	q := adminProjectScope(c)
	id := uuid.NewString()
	in.Audit = func(tx pgx.Tx) error {
		return governance.AppendAuditTx(ctx, tx, governance.AuditLog{AuditID: id, WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID, Actor: c.Actor, Action: "updateSubprojectPolicy", Subject: q.ProjectID, Details: c.Body})
	}
	revision, err := g.catalog.ChangeChildPolicy(ctx, q, in)
	return map[string]any{"revision": revision, "auditId": id}, err
}
