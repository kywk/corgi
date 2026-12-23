package main

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"time"

	"github.com/whippet/corgi/internal/catalog"
	cp "github.com/whippet/corgi/internal/controlplane"
	"github.com/whippet/corgi/internal/identity"
)

func (g gateway) accessAdminOperations() map[string]cp.Operation {
	return map[string]cp.Operation{
		"listAccessClients": func(ctx context.Context, c cp.Command) (any, error) {
			return g.ids.AdminClients(ctx, c.Path["workspaceId"])
		},
		"putAccessClient": g.putAdminClient,
		"revokeAllClientKeys": func(ctx context.Context, c cp.Command) (any, error) {
			var body struct{ Reason string }
			if json.Unmarshal(c.Body, &body) != nil {
				return nil, identity.ErrInvalid
			}
			return nil, g.ids.RevokeClientKeys(ctx, identity.ClientRef{WorkspaceID: c.Path["workspaceId"], ClientID: c.Path["accessClient"]}, body.Reason)
		},
		"listWorkspaceKeys": func(ctx context.Context, c cp.Command) (any, error) {
			out, err := g.ids.AdminKeys(ctx, c.Path["workspaceId"])
			for i := range out.Items {
				formatAdminKey(&out.Items[i])
			}
			return out, err
		},
		"getWorkspaceKey": func(ctx context.Context, c cp.Command) (any, error) {
			k, err := g.ids.AdminKey(ctx, c.Path["workspaceId"], c.Path["lineage"])
			formatAdminKey(&k)
			return k, err
		},
		"issueWorkspaceKey":          g.changeAdminKey("issue"),
		"updateGovernedWorkspaceKey": g.changeAdminKey("update"),
		"rotateWorkspaceKey":         g.changeAdminKey("rotate"),
		"suspendWorkspaceKey":        g.changeAdminKey("suspend"),
		"resumeWorkspaceKey":         g.changeAdminKey("resume"),
		"claimWorkspaceKeyOwnership": g.changeAdminKey("claim"),
		"revokeWorkspaceKey":         g.changeAdminKey("revoke"),
	}
}

func formatAdminKey(k *identity.AdminKey) {
	k.Created = k.Created.UTC()
	for _, t := range []*time.Time{k.Expires, k.Revoked, k.RevokeAfter, k.LastUsed} {
		if t != nil {
			*t = t.UTC()
		}
	}
	if ok, _ := regexp.MatchString("^ac_[A-Za-z0-9_-]{1,125}$", k.Client); !ok {
		k.Client = ""
	}
}

func accessError(err error) error {
	if errors.Is(err, identity.ErrAccessRevision) {
		return catalog.ErrConflict
	}
	return err
}

func (g gateway) putAdminClient(ctx context.Context, c cp.Command) (any, error) {
	var body struct {
		identity.AdminClient
		Revision int64 `json:"revision"`
	}
	if json.Unmarshal(c.Body, &body) != nil {
		return nil, identity.ErrInvalid
	}
	body.ID = c.Path["accessClient"]
	if ok, _ := regexp.MatchString("^ac_[A-Za-z0-9_-]{1,125}$", body.ID); !ok {
		return nil, identity.ErrInvalid
	}
	err := g.ids.PutAdminClient(ctx, c.Path["workspaceId"], body.AdminClient, body.Revision)
	body.Revision++
	return body, accessError(err)
}

func (g gateway) changeAdminKey(action string) cp.Operation {
	return func(ctx context.Context, c cp.Command) (any, error) {
		var body struct {
			Revision    int64
			OverlapDays int
			Reason      string
		}
		if json.Unmarshal(c.Body, &body) != nil {
			return nil, identity.ErrInvalid
		}
		q := identity.KeyChange{Workspace: c.Path["workspaceId"], Lineage: c.Path["lineage"], Actor: c.Actor,
			ReplaceGrants: c.Grants != nil, Action: action, Reason: body.Reason, OverlapDays: body.OverlapDays, Revision: body.Revision,
			Apply: func(k *identity.AdminKey) error {
				// Each operation's closed request schema has already been validated by controlplane.
				if json.Unmarshal(c.Body, k) != nil {
					return identity.ErrInvalid
				}
				return nil
			}}
		k, token, err := g.ids.ChangeKey(ctx, q)
		if err != nil {
			return nil, accessError(err)
		}
		formatAdminKey(&k)
		if token != "" {
			return map[string]any{"key": k, "token": token}, nil
		}
		return k, nil
	}
}
