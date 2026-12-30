package controlplane

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/whippet/corgi/internal/catalog"
	"github.com/whippet/corgi/internal/governance"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/platform/audit"
	"github.com/whippet/corgi/internal/platform/crypto"
)

type Directory interface {
	Project(context.Context, string, string) (catalog.Project, error)
	ListAvailableAgents(context.Context, catalog.Access, string, string) ([]catalog.AvailableAgent, string, error)
}

// Consumer resolves the credential and authorizes the operation against the
// canonical project. Never derive WorkspaceID from an untrusted header.
type Caller struct {
	identity.ClientRef
	ProjectID, KeyID string
	Aliases          map[string]bool
	CanCreate        bool
}

func (c Config) consumer(w http.ResponseWriter, r *http.Request, op route) error {
	if op.Name == "getSigningKeys" {
		keys, err := crypto.JWKS(c.PublicKey, c.KeyID)
		if err != nil {
			return status(503)
		}
		return respond(w, 200, json.RawMessage(keys))
	}
	token, err := bearer(r)
	if err != nil {
		return err
	}
	if c.Consumer == nil || c.Directory == nil {
		return status(503)
	}
	ref := r.PathValue("projectIdOrSlug")
	discovery := ref != ""
	if !discovery {
		ref = r.PathValue("projectId")
	}
	ctx := r.Context()
	who, p, err := c.caller(ctx, token, ref, op.Name)
	if err != nil {
		return err
	}
	if discovery {
		return c.discovery(w, r, who)
	}
	if p.ParentProjectID != "" || p.ExternalProjectID != "" {
		return identity.ErrDenied
	}
	ctx = audit.With(ctx, governance.Recorder(governance.Actor{Kind: governance.ActorConsumer, ID: who.ClientID}, op.Name))
	return c.tenant(w, r.WithContext(ctx), op, who)
}

// caller authorizes the token for the enabled project behind ref.
func (c Config) caller(ctx context.Context, token, ref, operation string) (Caller, catalog.Project, error) {
	who, err := c.Consumer(ctx, token, ref, operation)
	if err != nil {
		return Caller{}, catalog.Project{}, err
	}
	if who.WorkspaceID == "" || who.ClientID == "" || who.ProjectID == "" {
		return Caller{}, catalog.Project{}, identity.ErrDenied
	}
	p, err := c.Directory.Project(ctx, who.WorkspaceID, ref)
	if err != nil {
		return Caller{}, catalog.Project{}, err
	}
	if p.WorkspaceID != who.WorkspaceID || p.ProjectID != who.ProjectID || !p.Enabled || p.ArchivedAt != nil {
		return Caller{}, catalog.Project{}, identity.ErrDenied
	}
	return who, p, nil
}

func (c Config) discovery(w http.ResponseWriter, r *http.Request, who Caller) error {
	access := catalog.Access{WorkspaceID: who.WorkspaceID, Projects: map[string]bool{who.ProjectID: true}, Aliases: who.Aliases}
	agents, _, err := c.Directory.ListAvailableAgents(r.Context(), access, who.ProjectID, c.PublicURL)
	if err != nil {
		return err
	}
	alias := r.PathValue("alias")
	items := make([]catalog.AvailableAgent, 0, len(agents))
	for _, a := range agents {
		if who.Aliases != nil && !who.Aliases[a.Alias] {
			continue
		}
		if alias == a.Alias {
			return respond(w, 200, a)
		}
		items = append(items, a)
	}
	if alias != "" {
		return status(404)
	}
	if r.URL.Query().Get("cursor") != "" {
		return status(400)
	}
	data, err := json.Marshal(map[string]any{"items": items})
	if err != nil {
		return err
	}
	tag := fmt.Sprintf(`"%x"`, sha256.Sum256(data))
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("Vary", "Authorization")
	w.Header().Set("ETag", tag)
	if matchesTag(r.Header.Values("If-None-Match"), tag) {
		return respond(w, 304, nil)
	}
	return respond(w, 200, json.RawMessage(data))
}

func matchesTag(lines []string, tag string) bool {
	for _, line := range lines {
		for value := range strings.SplitSeq(line, ",") {
			value = strings.TrimSpace(value)
			if value == "*" || strings.TrimPrefix(value, "W/") == tag {
				return true
			}
		}
	}
	return false
}

// Subprojects enforces client visibility and atomically checks idempotency
// keys and expected revisions with the corresponding write.
type Subprojects interface {
	Create(context.Context, Caller, string, string, string) (Child, bool, error)
	List(context.Context, Caller, Filter) ([]Child, string, error)
	Get(context.Context, Caller, string) (Child, error)
	Rename(context.Context, Caller, string, int64, string) (Child, error)
	Archive(context.Context, Caller, string, int64, string) (Child, error)
}
type Filter struct {
	ExternalProjectID, Status, Cursor string
	Limit                             int
}
type Child struct {
	catalog.Project
	Rename, Archive bool
	Agents          []AgentStatus
}
type AgentStatus struct {
	Alias     string `json:"alias"`
	Enabled   bool   `json:"enabled"`
	Available bool   `json:"available"`
}

func (child Child) belongs(who Caller, id string) bool {
	return child.WorkspaceID == who.WorkspaceID && child.PolicyScope() == (catalog.Scope{WorkspaceID: who.WorkspaceID, ProjectID: who.ProjectID}) && child.ParentProjectID != "" && child.ProjectID == id && id != ""
}

func (child Child) Status() string {
	state, _, _ := child.availability()
	return state
}
func (child Child) availability() (state string, configured, available int) {
	for _, a := range child.Agents {
		if a.Enabled {
			configured++
			if a.Available {
				available++
			}
		}
	}
	state = "AVAILABLE"
	switch {
	case child.ArchivedAt != nil:
		state = "ARCHIVED"
	case !child.Enabled:
		state = "SUSPENDED"
	case configured == 0:
		state = "PENDING_CONFIGURATION"
	case available == 0:
		state = "UNAVAILABLE"
	case available < configured:
		state = "PARTIALLY_AVAILABLE"
	}
	return state, configured, available
}
func (child Child) Summary() map[string]any { return child.view(false) }

func (child Child) view(detail bool) map[string]any {
	state, configured, available := child.availability()
	out := map[string]any{"id": child.ProjectID, "parentProjectId": child.ParentProjectID, "externalProjectId": child.ExternalProjectID, "name": child.Name, "revision": child.Version, "status": state, "configured": configured, "available": available, "total": len(child.Agents), "permissions": map[string]bool{"access": true, "createSubproject": false, "rename": child.Rename, "archive": child.Archive}}
	if detail {
		if child.Agents == nil {
			child.Agents = []AgentStatus{}
		}
		out["agents"] = child.Agents
	}
	return out
}

var externalID = regexp.MustCompile("^[A-Za-z0-9_.-]{1,128}$")

func (c Config) listSubprojects(ctx context.Context, w http.ResponseWriter, q url.Values, who Caller) error {
	var err error
	f := Filter{q.Get("externalProjectId"), q.Get("status"), q.Get("cursor"), 50}
	if q.Has("limit") {
		f.Limit, err = strconv.Atoi(q.Get("limit"))
	}
	if err != nil || f.Limit < 1 || f.Limit > 100 || q.Has("cursor") && f.Cursor == "" || q.Has("externalProjectId") && !externalID.MatchString(f.ExternalProjectID) {
		return status(400)
	}
	switch f.Status {
	case "ARCHIVED", "SUSPENDED", "AVAILABLE", "PARTIALLY_AVAILABLE", "PENDING_CONFIGURATION", "UNAVAILABLE", "":
	default:
		return status(400)
	}
	children, next, err := c.Subprojects.List(ctx, who, f)
	if err != nil {
		return err
	}
	items := make([]any, 0, len(children))
	for _, ch := range children {
		if !ch.belongs(who, ch.ProjectID) {
			return identity.ErrDenied
		}
		items = append(items, ch.view(false))
	}
	var cursor *string
	if next != "" {
		cursor = &next
	}
	return respond(w, 200, map[string]any{"subprojects": items, "nextCursor": cursor})
}

type childRequest struct {
	ExternalProjectID, Name, Reason string
	Revision                        int64
}

func (c Config) tenant(w http.ResponseWriter, r *http.Request, op route, who Caller) error {
	if c.Subprojects == nil {
		return status(503)
	}
	in, err := op.input(r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	var req childRequest
	if in.Body != nil && (json.Unmarshal(in.Body, &req) != nil || len(req.Name) > 256) {
		return status(400)
	}
	id := in.Path["subprojectId"]
	switch op.Name {
	case "createSubproject":
		return c.createSubproject(ctx, w, who, in.IdempotencyKey, req)
	case "listSubprojects":
		return c.listSubprojects(ctx, w, in.Query, who)
	}
	child, err := c.Subprojects.Get(ctx, who, id)
	if err != nil {
		return err
	}
	if !child.belongs(who, id) {
		return identity.ErrDenied
	}
	if op.Name == "getSubproject" {
		return respond(w, 200, child.view(true))
	}
	child, err = c.changeSubproject(ctx, who, op.Name, child, req)
	if err != nil {
		return err
	}
	if !child.belongs(who, id) {
		return identity.ErrDenied
	}
	return respond(w, 200, child.view(false))
}

func (c Config) createSubproject(ctx context.Context, w http.ResponseWriter, who Caller, key string, req childRequest) error {
	if !who.CanCreate {
		return identity.ErrDenied
	}
	child, created, err := c.Subprojects.Create(ctx, who, key, req.ExternalProjectID, req.Name)
	if err != nil {
		return err
	}
	if !child.belongs(who, child.ProjectID) {
		return identity.ErrDenied
	}
	code := 200
	if created {
		code = 201
	}
	return respond(w, code, child.view(false))
}

func (c Config) changeSubproject(ctx context.Context, who Caller, operation string, child Child, req childRequest) (Child, error) {
	if operation == "renameSubproject" && !child.Rename || operation == "archiveSubproject" && !child.Archive {
		return child, identity.ErrDenied
	}
	if child.Version != req.Revision {
		return child, status(409)
	}
	switch operation {
	case "renameSubproject":
		return c.Subprojects.Rename(ctx, who, child.ProjectID, req.Revision, req.Name)
	case "archiveSubproject":
		return c.Subprojects.Archive(ctx, who, child.ProjectID, req.Revision, req.Reason)
	}
	return child, status(404)
}
