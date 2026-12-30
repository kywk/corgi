package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/whippet/corgi/internal/catalog"
	cp "github.com/whippet/corgi/internal/controlplane"
)

func adminProjectScope(c cp.Command) catalog.Scope {
	return catalog.Scope{WorkspaceID: c.Path["workspaceId"], ProjectID: c.Path["projectId"]}
}

func resourceOperation[T any](run func(context.Context, catalog.ResourceCommand) (T, error)) cp.Operation {
	return func(ctx context.Context, c cp.Command) (any, error) {
		var in catalog.ResourceCommand
		if len(c.Body) > 0 && json.Unmarshal(c.Body, &in) != nil {
			return nil, catalog.ErrInvalid
		}
		in.Scope = adminProjectScope(c)
		in.Actor = c.Actor
		in.ResourceID = c.Path["resourceId"]
		return run(ctx, in)
	}
}

func (g gateway) resourceAdminOperations() map[string]cp.Operation {
	return map[string]cp.Operation{
		"listProjectAgentResources":        g.listAdminResources,
		"createProjectAgentResource":       resourceOperation(g.catalog.CreateAdminResource),
		"getProjectAgentResourceDraft":     resourceOperation(g.catalog.ResourceDraft),
		"putProjectAgentResourceDraft":     resourceOperation(g.catalog.PutResourceDraft),
		"publishProjectAgentResource":      resourceOperation(g.catalog.PublishResource),
		"listProjectAgentResourceVersions": g.listResourceVersions,
		"getProjectAgentResourceVersion":   g.getResourceVersion,
		"archiveProjectAgentResource":      resourceOperation(g.catalog.ArchiveResource),
		"getProjectAgentResource":          resourceOperation(g.catalog.AdminResource),
		"getProjectAgentResourceUsage":     g.getResourceUsage,
		"revokeProjectAgentResourceVersion": func(ctx context.Context, c cp.Command) (any, error) {
			revision, err := parseRevision(c.Path["revision"])
			if err != nil {
				return nil, err
			}
			return resourceOperation(func(ctx context.Context, in catalog.ResourceCommand) (catalog.ResourceVersion, error) {
				return g.catalog.RevokeResourceVersion(ctx, in, revision)
			})(ctx, c)
		},
	}
}

func (g gateway) listAdminResources(ctx context.Context, c cp.Command) (any, error) {
	f, err := resourceFilter(c.Query)
	if err != nil {
		return nil, err
	}
	items, err := g.catalog.AdminResources(ctx, adminProjectScope(c), f)
	page := map[string]any{}
	if len(items) > f.Limit {
		items = items[:f.Limit]
		page["nextCursor"] = base64.RawURLEncoding.EncodeToString([]byte(items[f.Limit-1].ID))
	}
	page["resources"] = items
	return page, err
}

func (g gateway) listResourceVersions(ctx context.Context, c cp.Command) (any, error) {
	f, err := resourceFilter(c.Query)
	if err != nil {
		return nil, err
	}
	items, err := g.catalog.ResourceVersions(ctx, catalog.ResourceCommand{Scope: adminProjectScope(c), ResourceID: c.Path["resourceId"]}, f)
	page := map[string]any{}
	if len(items) > f.Limit {
		items = items[:f.Limit]
		page["nextBeforeRevision"] = items[f.Limit-1].Revision
	}
	page["versions"] = items
	return page, err
}

func (g gateway) getResourceVersion(ctx context.Context, c cp.Command) (any, error) {
	revision, err := parseRevision(c.Path["revision"])
	if err != nil {
		return nil, err
	}
	return g.catalog.ResourceVersion(ctx, catalog.ResourceCommand{Scope: adminProjectScope(c), ResourceID: c.Path["resourceId"]}, revision)
}

func parseRevision(value string) (int64, error) {
	revision, err := strconv.ParseInt(value, 10, 64)
	if err != nil || revision < 1 {
		return 0, catalog.ErrInvalid
	}
	return revision, nil
}

func (g gateway) getResourceUsage(ctx context.Context, c cp.Command) (any, error) {
	var revision int64
	if c.Query.Has("revision") {
		var err error
		if revision, err = parseRevision(c.Query.Get("revision")); err != nil {
			return nil, err
		}
	}
	items, err := g.catalog.ResourceUsages(ctx, catalog.ResourceCommand{Scope: adminProjectScope(c), ResourceID: c.Path["resourceId"]}, revision)
	return map[string]any{"items": items}, err
}

func resourceFilter(q url.Values) (catalog.ResourceFilter, error) {
	f := catalog.ResourceFilter{Kind: q.Get("kind"), Status: q.Get("status"), Query: strings.TrimSpace(q.Get("q")), Limit: 50}
	if q.Has("kind") && f.Kind != "skill" && f.Kind != "harness" ||
		q.Has("status") && f.Status != "active" && f.Status != "archived" ||
		q.Has("q") && (f.Query == "" || len(f.Query) > 128) {
		return f, catalog.ErrInvalid
	}
	err := resourcePage(q, &f)
	return f, err
}

func resourcePage(q url.Values, f *catalog.ResourceFilter) (err error) {
	if q.Has("limit") {
		f.Limit, err = strconv.Atoi(q.Get("limit"))
		if err != nil || f.Limit < 1 || f.Limit > 200 {
			return catalog.ErrInvalid
		}
	}
	if q.Has("beforeRevision") {
		if f.Before, err = parseRevision(q.Get("beforeRevision")); err != nil {
			return err
		}
	}
	if q.Has("cursor") {
		f.Cursor, err = parseResourceCursor(q.Get("cursor"))
	}
	return err
}

func parseResourceCursor(value string) (string, error) {
	id, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil || len(id) == 0 || len(id) > 128 || !utf8.Valid(id) || bytes.IndexByte(id, 0) >= 0 {
		return "", catalog.ErrInvalid
	}
	return string(id), nil
}
