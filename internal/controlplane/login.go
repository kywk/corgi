package controlplane

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/governance"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/platform/audit"
	"github.com/whippet/corgi/internal/platform/explain"
	"github.com/whippet/corgi/internal/platform/httpkit"
	"github.com/whippet/corgi/internal/platform/redis"
)

// LoginLimits stops password guessing on every instance at once.
type LoginLimits struct {
	Attempts        redis.Attempts
	Account, Source int
	Proxies         []netip.Prefix
}

type loginBlocked struct{ wait time.Duration }

func (loginBlocked) Error() string { return "too many failed logins" }

type credentials struct {
	method, account, reason string
	source                  netip.Addr
	check                   func(context.Context) (string, error)
}

func (a Admin) login(w http.ResponseWriter, r *http.Request, op route) error {
	in, err := op.input(r)
	if err != nil {
		return err
	}
	c, err := a.credentials(op.Name, in.Body)
	if err != nil {
		return err
	}
	if a.Limits != nil {
		c.source = httpkit.ClientIP(r, a.Limits.Proxies)
	}
	user, err := a.verify(r.Context(), c)
	if err != nil {
		return err
	}
	ctx := audit.With(r.Context(), c.recorder(governance.Actor{Kind: governance.ActorHuman, ID: user}, op.Name))
	session, token, err := a.start(ctx, user)
	if err != nil {
		return err
	}
	http.SetCookie(w, a.Sessions.Cookie(r, token, session.ExpiresAt))
	return a.session(w, r, session, op)
}

func (a Admin) start(ctx context.Context, user string) (identity.Session, string, error) {
	if a.Start != nil {
		return a.Start(ctx, user)
	}
	if a.Sessions.Store == nil {
		return identity.Session{}, "", status(503)
	}
	return a.Sessions.Store.StartSession(ctx, user)
}

func (a Admin) credentials(operation string, body json.RawMessage) (credentials, error) {
	var in struct{ AdminToken, Reason, Username, Password string }
	if json.Unmarshal(body, &in) != nil {
		return credentials{}, status(400)
	}
	if operation == "loginAdminLDAP" {
		if a.Sessions.Directory == nil || a.Sessions.Store == nil {
			return credentials{}, status(503)
		}
		return credentials{method: "ldap", account: in.Username, check: func(ctx context.Context) (string, error) {
			return a.Sessions.Verify(ctx, in.Username, in.Password)
		}}, nil
	}
	if a.Token == nil {
		return credentials{}, status(503)
	}
	return credentials{method: "token", reason: in.Reason, check: func(context.Context) (string, error) { return a.Token(in.AdminToken) }}, nil
}

// verify counts the attempt first and gives it back unless the credentials
// were wrong.
func (a Admin) verify(ctx context.Context, c credentials) (string, error) {
	if err := a.reserve(ctx, c); err != nil {
		return "", err
	}
	user, err := c.check(ctx)
	if errors.Is(err, identity.ErrDenied) {
		return "", explain.New(err, explain.LoginRejected, nil)
	}
	if a.Limits != nil {
		settle := context.WithoutCancel(ctx)
		problem := a.Limits.Attempts.Refund(settle, c.sourceKey())
		if key := c.accountKey(); key != "" && err == nil {
			problem = errors.Join(problem, a.Limits.Attempts.Reset(settle, key))
		} else if key != "" {
			problem = errors.Join(problem, a.Limits.Attempts.Refund(settle, key))
		}
		if problem != nil {
			slog.WarnContext(ctx, "login attempts were not reset", "error", problem)
		}
	}
	return user, err
}

func (a Admin) reserve(ctx context.Context, c credentials) error {
	if a.Limits == nil {
		return nil
	}
	source, err := a.Limits.Attempts.Take(ctx, c.sourceKey(), a.Limits.Source)
	if err != nil {
		return err
	}
	account := redis.Taken{}
	// A blocked address does not use up the attempts of the account.
	if key := c.accountKey(); key != "" && source.Wait == 0 {
		if account, err = a.Limits.Attempts.Take(ctx, key, a.Limits.Account); err != nil {
			return err
		}
	}
	wait := cmp.Or(source.Wait, account.Wait)
	if wait == 0 {
		return nil
	}
	if source.First || account.First {
		a.recordBlocked(ctx, c, wait)
	}
	return explain.New(loginBlocked{wait}, explain.LoginBlocked, nil)
}

// recordBlocked runs once per limit and window. The Gateway is the actor,
// because whoever tried did not prove who they are.
func (a Admin) recordBlocked(ctx context.Context, c credentials, wait time.Duration) {
	slog.WarnContext(ctx, "login blocked", "method", c.method, "source", c.source.String(), "wait", wait.String())
	if a.Sessions.Store == nil || c.account == "" {
		return
	}
	ctx = audit.With(ctx, c.recorder(governance.Actor{Kind: governance.ActorSystem, ID: "gateway"}, "login.blocked"))
	if err := a.Sessions.Store.RecordBlockedLogin(ctx, c.account); err != nil {
		slog.ErrorContext(ctx, "blocked login was not recorded", "error", err)
	}
}

// recorder adds how and from where someone signed in.
func (c credentials) recorder(by governance.Actor, action string) audit.Recorder {
	write := governance.Recorder(by, action)
	return func(ctx context.Context, tx pgx.Tx, change audit.Change) error {
		change.Details = map[string]any{"method": c.method}
		if c.source.IsValid() {
			change.Details["source"] = c.source.String()
		}
		if c.reason != "" {
			change.Details["reason"] = c.reason
		}
		return write(ctx, tx, change)
	}
}

// accountKey is empty for the deployment token. It is long and random, and
// counting it would let anyone lock its owner out.
func (c credentials) accountKey() string {
	if c.account == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(strings.ToLower(c.account)))
	return "login:account:" + hex.EncodeToString(sum[:])
}

// sourceKey treats an IPv6 /64 as one address, because one host can use all of it.
func (c credentials) sourceKey() string {
	source := c.source.String()
	if c.source.Is6() {
		if network, err := c.source.Prefix(64); err == nil {
			source = network.String()
		}
	}
	return "login:source:" + source
}
