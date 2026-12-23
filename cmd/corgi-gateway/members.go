package main

import (
	"context"
	"encoding/json"

	cp "github.com/whippet/corgi/internal/controlplane"
	"github.com/whippet/corgi/internal/identity"
)

func (g gateway) memberOperations() map[string]cp.Operation {
	return map[string]cp.Operation{
		"listWorkspaceMembers": func(ctx context.Context, c cp.Command) (any, error) {
			members, err := g.ids.Members(ctx, c.Path["workspaceId"])
			return map[string]any{"members": members}, err
		},
		"putWorkspaceMember": func(ctx context.Context, c cp.Command) (any, error) {
			q := memberChange(c)
			if json.Unmarshal(c.Body, &q) != nil {
				return nil, identity.ErrInvalid
			}
			return g.ids.PutMember(ctx, q)
		},
		"deleteWorkspaceMember": func(ctx context.Context, c cp.Command) (any, error) {
			return nil, g.ids.DeleteMember(ctx, memberChange(c))
		},
		"listAdminUsers": func(ctx context.Context, _ cp.Command) (any, error) {
			users, err := g.ids.Users(ctx, g.cfg.Admin.LDAP.URL)
			return map[string]any{"users": users}, err
		},
		"createAdminUser": func(ctx context.Context, c cp.Command) (any, error) {
			var u identity.AdminUser
			if json.Unmarshal(c.Body, &u) != nil {
				return nil, identity.ErrInvalid
			}
			return g.ids.AddUser(ctx, g.cfg.Admin.LDAP.URL, u, c.Actor)
		},
		"updateAdminUser": g.updateAdminUser,
	}
}

func memberChange(c cp.Command) identity.MemberChange {
	return identity.MemberChange{WorkspaceID: c.Path["workspaceId"], Actor: c.Actor, UserID: c.Path["userId"]}
}

func (g gateway) updateAdminUser(ctx context.Context, c cp.Command) (any, error) {
	var req struct {
		Login            *string
		Enabled          *bool
		DirectorySubject json.RawMessage
	}
	if json.Unmarshal(c.Body, &req) != nil {
		return nil, identity.ErrInvalid
	}
	q := identity.UserUpdate{Actor: c.Actor, ID: c.Path["userId"], Login: req.Login, Enabled: req.Enabled}
	if req.DirectorySubject != nil { // An explicit null removes the link.
		q.Directory = new(string)
		if json.Unmarshal(req.DirectorySubject, q.Directory) != nil {
			return nil, identity.ErrInvalid
		}
	}
	return g.ids.UpdateUser(ctx, g.cfg.Admin.LDAP.URL, q)
}

type assignmentDTO struct {
	WorkspaceID string `json:"workspaceId"`
	ProjectID   string `json:"projectId,omitempty"`
	Role        string `json:"role"`
}

// sessionView tells the console which pages the signed-in user can work with.
func (g gateway) sessionView(ctx context.Context, s identity.Session) (any, error) {
	roles, err := g.ids.Assignments(ctx, s.UserID)
	if err != nil {
		return nil, err
	}
	out := make([]assignmentDTO, len(roles))
	for i, a := range roles {
		out[i] = assignmentDTO{a.WorkspaceID, a.ProjectID, a.Role}
	}
	return map[string]any{"actor": map[string]string{"id": s.UserID, "kind": "human"}, "assignments": out}, nil
}
