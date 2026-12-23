package controlplane

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"

	"github.com/whippet/corgi/internal/governance"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/platform/audit"
	"github.com/whippet/corgi/internal/platform/httpkit"
)

// Command is built only after authentication. Path and query remain separate
// so JSON fields cannot change the target used for authorization.
type Command struct {
	Input
	Actor, Operation string
	// nil preserves grants. A non-nil empty slice revokes all projects.
	Grants []Grant
}
type Grant struct {
	ProjectID        string   `json:"projectId"`
	Enabled          bool     `json:"enabled"`
	Actions          []string `json:"actions"`
	Targets          []string `json:"targets"`
	CreateSubproject bool     `json:"createSubproject"`
}

type Operation func(context.Context, Command) (any, error)
type Admin struct {
	Sessions identity.Admin
	// Token returns the administrator that the deployment token stands for.
	Token func(string) (string, error)
	// Limits is optional, so an embedder can run without Redis.
	Limits *LoginLimits
	// Start replaces Sessions.Store.StartSession.
	Start       func(context.Context, string) (identity.Session, string, error)
	SessionView func(context.Context, identity.Session) (any, error)
	Authorize   func(context.Context, Command) error
	Operations  map[string]Operation // keyed by OpenAPI operationId
}

func (a Admin) session(w http.ResponseWriter, r *http.Request, s identity.Session, op route) error {
	if s.UserID == "" {
		return identity.ErrDenied
	}
	if s.CSRF != "" {
		w.Header().Set("X-CSRF-Token", s.CSRF)
	}
	var v any = map[string]any{"actor": map[string]string{"id": s.UserID, "kind": "human"}, "assignments": []any{}}
	if a.SessionView != nil {
		var err error
		v, err = a.SessionView(r.Context(), s)
		if err != nil {
			return err
		}
	}
	return op.respond(w, v)
}

func (a Admin) handle(w http.ResponseWriter, r *http.Request, op route) error {
	if err := a.sameOrigin(r); err != nil {
		return err
	}
	switch op.Name {
	case "loginAdminLDAP", "loginAdminSession":
		return a.login(w, r, op)
	}
	if len(r.CookiesNamed(identity.SessionCookie)) != 1 {
		return status(401)
	}
	safe := r.Method == http.MethodGet || r.Method == http.MethodHead
	if !safe && (len(r.Header.Values("X-CSRF-Token")) != 1 || r.Header.Get("X-CSRF-Token") == "") {
		return identity.ErrDenied
	}
	if a.Sessions.Store == nil {
		return status(503)
	}
	session, err := a.Sessions.Authenticate(r)
	if err != nil {
		return err
	}
	switch {
	case op.Name == "logoutAdminSession":
		if err = a.Sessions.Logout(w, r.WithContext(recording(r.Context(), session.UserID, op.Name))); err != nil {
			return err
		}
		return respond(w, http.StatusNoContent, nil)
	case op.Name == "getAdminSession":
		return a.session(w, r, session, op)
	case session.UserID == "" || a.Authorize == nil:
		return identity.ErrDenied
	}
	return a.execute(w, r, op, session.UserID)
}

// sameOrigin lets reads omit Origin, as browsers do on the same origin.
func (a Admin) sameOrigin(r *http.Request) error {
	origin := a.Sessions.Origin
	u, err := url.Parse(origin)
	if err != nil || u.Hostname() == "" || u.Scheme != "https" && u.Scheme != "http" || origin != u.Scheme+"://"+u.Host {
		return identity.ErrDenied
	}
	safe := r.Method == http.MethodGet || r.Method == http.MethodHead
	sent := r.Header.Values("Origin")
	if len(sent) == 0 && safe || len(sent) == 1 && sent[0] == origin {
		return nil
	}
	return identity.ErrDenied
}

// recording attributes every audited write under the context to the actor.
func recording(ctx context.Context, actor, operation string) context.Context {
	return audit.With(ctx, governance.Recorder(governance.Actor{Kind: governance.ActorHuman, ID: actor}, operation))
}

func (a Admin) execute(w http.ResponseWriter, r *http.Request, op route, actor string) error {
	ctx := r.Context()
	in, err := op.input(r)
	if err != nil {
		return err
	}
	cmd, err := op.command(in, actor)
	if err != nil {
		return err
	}
	if err = a.Authorize(ctx, cmd); err != nil {
		return err
	}
	handle := a.Operations[op.Name]
	if handle == nil {
		return status(503)
	}
	out, err := handle(recording(ctx, actor, op.Name), cmd)
	if err != nil {
		return err
	}
	if r.Method == http.MethodGet {
		// Only reads are compressed. One-time secrets are returned by writes.
		w = httpkit.CompressJSON(w, r)
	}
	return op.respond(w, out)
}

func (op route) command(in Input, actor string) (Command, error) {
	cmd := Command{Input: in, Actor: actor, Operation: op.Name}
	switch op.Name {
	case "putAccessClient", "issueWorkspaceKey", "updateGovernedWorkspaceKey":
		var body struct{ Grants []Grant }
		if json.Unmarshal(in.Body, &body) != nil {
			return Command{}, status(400)
		}
		cmd.Grants = body.Grants
		seen := map[string]bool{}
		for _, g := range cmd.Grants {
			if seen[g.ProjectID] {
				return Command{}, status(400)
			}
			seen[g.ProjectID] = true
		}
	}
	return cmd, nil
}
