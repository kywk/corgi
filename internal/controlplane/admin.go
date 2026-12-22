package controlplane

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	"github.com/whippet/corgi/internal/identity"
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
	// Login exchanges bootstrap or OAuth credentials for an identity session.
	Login       func(context.Context, string, json.RawMessage) (identity.Session, string, error)
	Bootstrap   func(context.Context, string) (identity.Session, error)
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
	var v any = map[string]any{"actor": map[string]string{"id": s.UserID, "kind": "human"}, "assignments": []any{}, "workspaces": []any{}}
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
	ctx := r.Context()
	var session identity.Session
	var err error
	if r.Header.Get("Authorization") != "" {
		if !op.Bootstrap || a.Bootstrap == nil || len(r.CookiesNamed(identity.SessionCookie)) != 0 {
			return identity.ErrDenied
		}
		token, err := bearer(r)
		if err != nil {
			return err
		}
		session, err = a.Bootstrap(ctx, token)
		if err != nil {
			return err
		}
	} else {
		origin := a.Sessions.Origin
		u, e := url.Parse(origin)
		if e != nil || u.Hostname() == "" || u.Scheme != "https" && u.Scheme != "http" || origin != u.Scheme+"://"+u.Host {
			return identity.ErrDenied
		}
		origins := r.Header.Values("Origin")
		safeMethod := r.Method == http.MethodGet || r.Method == http.MethodHead
		if len(origins) > 1 || (len(origins) == 1 && origins[0] != origin) || (len(origins) == 0 && !safeMethod) {
			return identity.ErrDenied
		}
		switch op.Name {
		case "loginAdminLDAP", "loginAdminSession", "loginOAuth":
			in, err := op.input(r)
			if err != nil {
				return err
			}
			if op.Name == "loginAdminLDAP" {
				if a.Sessions.Directory == nil || a.Sessions.Store == nil {
					return status(503)
				}
				var req struct{ Username, Password string }
				if json.Unmarshal(in.Body, &req) != nil {
					return status(400)
				}
				session, err = a.Sessions.Login(w, r, req.Username, req.Password)
			} else {
				if a.Login == nil {
					return status(503)
				}
				var token string
				session, token, err = a.Login(ctx, op.Name, in.Body)
				if err == nil {
					if session.UserID == "" || session.CSRF == "" || token == "" {
						return status(500)
					}
					secure := r.TLS != nil || u.Scheme == "https" || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
					cookie := &http.Cookie{Name: identity.SessionCookie, Value: token, Path: "/v1/admin", Secure: secure, HttpOnly: true, SameSite: http.SameSiteStrictMode, Expires: session.ExpiresAt}
					if cookie.Valid() != nil {
						return status(500)
					}
					http.SetCookie(w, cookie)
				}
			}
			if err != nil {
				return err
			}
			return a.session(w, r, session, op)
		}
		if len(r.CookiesNamed(identity.SessionCookie)) != 1 {
			return status(401)
		}
		if r.Method != "GET" && r.Method != "HEAD" && (len(r.Header.Values("X-CSRF-Token")) != 1 || r.Header.Get("X-CSRF-Token") == "") {
			return identity.ErrDenied
		}
		if a.Sessions.Store == nil {
			return status(503)
		}
		if op.Name == "logoutAdminSession" {
			if err = a.Sessions.Logout(w, r); err != nil {
				return err
			}
			return respond(w, 204, nil)
		}
		session, err = a.Sessions.Authenticate(r)
		if err != nil {
			return err
		}
	}
	if op.Name == "getAdminSession" {
		return a.session(w, r, session, op)
	}
	if session.UserID == "" || a.Authorize == nil {
		return identity.ErrDenied
	}
	return a.execute(w, r, op, session.UserID)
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
	out, err := handle(ctx, cmd)
	if err != nil {
		return err
	}
	if strings.HasPrefix(op.Name, "get") && strings.HasSuffix(op.Name, "AgentResourceAttachment") {
		data, ok := out.([]byte)
		if !ok {
			return status(500)
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(data)
		return nil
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
