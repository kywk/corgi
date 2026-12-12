package gateway

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/lib/pq"
	"golang.org/x/oauth2"
)

const (
	oidcCallbackPath  = "/v1/admin/session/oidc/callback"
	oidcBrowserCookie = "gateway_oidc_browser"
	oidcLoginTTL      = 10 * time.Minute
)

type OIDCConfig struct {
	Issuer          string   `json:"issuer"`
	ClientID        string   `json:"client_id"`
	ClientSecret    string   `json:"client_secret,omitempty"`
	RedirectURL     string   `json:"redirect_url"`
	TokenAuthMethod string   `json:"token_auth_method,omitempty"`
	Scopes          []string `json:"scopes,omitempty"`
}

type oidcLogin struct {
	issuer   string
	oauth    oauth2.Config
	verifier *oidc.IDTokenVerifier
	client   *http.Client
}

func oidcURL(raw string) (*url.URL, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery ||
		strings.Contains(raw, "#") || u.Opaque != "" {
		return nil, false
	}
	ip := net.ParseIP(u.Hostname())
	return u, u.Scheme == "https" || u.Scheme == "http" && (u.Hostname() == "localhost" || ip.IsLoopback())
}

func adminPath(prefix string) (string, bool) {
	prefix = strings.TrimSuffix(prefix, "/")
	if prefix == "" {
		return "", true
	}
	path, ok := strings.CutPrefix(prefix, "/")
	if !ok {
		return "", false
	}
	for _, component := range strings.Split(path, "/") {
		if !validID(component) {
			return "", false
		}
	}
	return prefix, true
}

func configureOIDC(ctx context.Context, admin AdminConfig, origin string) (string, string, *oidcLogin, error) {
	basePath, ok := adminPath(admin.BasePath)
	if !ok {
		return "", "", nil, fmt.Errorf("configure an absolute admin base path")
	}
	cfg := admin.OIDC
	if cfg == nil {
		return basePath, origin, nil, nil
	}
	if _, ok := oidcURL(cfg.Issuer); !ok || !validLabel(cfg.ClientID, 512) {
		return "", "", nil, fmt.Errorf("configure an OIDC issuer URL and client ID")
	}
	redirect, ok := oidcURL(cfg.RedirectURL)
	if !ok || !strings.HasSuffix(redirect.Path, oidcCallbackPath) || redirect.RawPath != "" {
		return "", "", nil, fmt.Errorf("configure an OIDC redirect URL ending in %s", oidcCallbackPath)
	}
	prefix := strings.TrimSuffix(redirect.Path, oidcCallbackPath)
	if normalized, valid := adminPath(prefix); !valid || normalized != prefix || admin.BasePath != "" && basePath != prefix {
		return "", "", nil, fmt.Errorf("configure matching OIDC callback and admin base paths")
	}
	redirectOrigin := redirect.Scheme + "://" + redirect.Host
	if origin != "" && origin != redirectOrigin {
		return "", "", nil, fmt.Errorf("configure matching OIDC redirect and admin origins")
	}
	scopes := []string{oidc.ScopeOpenID}
	for _, scope := range cfg.Scopes {
		if !validLabel(scope, 256) || strings.ContainsAny(scope, " \t\r\n") {
			return "", "", nil, fmt.Errorf("configure individual OIDC scopes")
		}
		if !slices.Contains(scopes, scope) {
			scopes = append(scopes, scope)
		}
	}
	method := cfg.TokenAuthMethod
	if method == "" {
		method = "client_secret_basic"
		if cfg.ClientSecret == "" {
			method = "none"
		}
	}
	var style oauth2.AuthStyle
	switch {
	case method == "client_secret_basic" && cfg.ClientSecret != "":
		style = oauth2.AuthStyleInHeader
	case method == "client_secret_post" && cfg.ClientSecret != "", method == "none" && cfg.ClientSecret == "":
		style = oauth2.AuthStyleInParams
	default:
		return "", "", nil, fmt.Errorf("configure an OIDC token authentication method matching the client credentials")
	}
	client := &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	// Discovery is anchored to the configured issuer. Avoid surfacing provider payloads as startup errors.
	provider, err := oidc.NewProvider(oidc.ClientContext(ctx, client), cfg.Issuer)
	if err != nil {
		return "", "", nil, fmt.Errorf("could not discover the configured OIDC issuer")
	}
	endpoint := provider.Endpoint()
	var metadata struct {
		JWKS string `json:"jwks_uri"`
	}
	if err := provider.Claims(&metadata); err != nil {
		return "", "", nil, fmt.Errorf("invalid OIDC discovery metadata")
	}
	for _, raw := range []string{endpoint.AuthURL, endpoint.TokenURL, metadata.JWKS} {
		if u, ok := oidcURL(raw); !ok || strings.HasPrefix(cfg.Issuer, "https:") && u.Scheme != "https" {
			return "", "", nil, fmt.Errorf("invalid OIDC discovery endpoint")
		}
	}
	endpoint.AuthStyle = style
	flow := &oidcLogin{
		issuer: cfg.Issuer, client: client,
		oauth: oauth2.Config{ClientID: cfg.ClientID, ClientSecret: cfg.ClientSecret,
			Endpoint: endpoint, RedirectURL: cfg.RedirectURL, Scopes: scopes},
		verifier: provider.Verifier(&oidc.Config{ClientID: cfg.ClientID}),
	}
	return prefix, redirectOrigin, flow, nil
}

func (g *Gateway) oidcGET(w http.ResponseWriter, r *http.Request) bool {
	w.Header().Set("Referrer-Policy", "no-referrer")
	switch {
	case r.Method != http.MethodGet:
		w.Header().Set("Allow", http.MethodGet)
		writeReply(w, reply{status: http.StatusMethodNotAllowed})
	case g.oidc == nil:
		writeError(w, errNotFound)
	case !g.validAdminOrigin(r):
		writeError(w, errForbidden)
	default:
		return true
	}
	return false
}

func (g *Gateway) startOIDC(w http.ResponseWriter, r *http.Request) {
	if !g.oidcGET(w, r) {
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(query["return_to"]) > 1 {
		writeError(w, invalid("Invalid OIDC return_to"))
		return
	}
	returnTo := url.URL{Path: g.adminBasePath + "/"}
	if raw := query.Get("return_to"); raw != "" {
		fragment, err := url.Parse(raw)
		if err != nil || !strings.HasPrefix(raw, "#") || len(raw) > 2048 {
			writeError(w, invalid("return_to must be an admin page fragment"))
			return
		}
		returnTo.Fragment, returnTo.RawFragment = fragment.Fragment, fragment.RawFragment
	}
	state, stateErr := randomID("")
	nonce, nonceErr := randomID("")
	browser, browserErr := randomID("")
	if stateErr != nil || nonceErr != nil || browserErr != nil {
		writeError(w, errInternal)
		return
	}
	verifier := oauth2.GenerateVerifier()
	_, err = g.db.ExecContext(r.Context(), `WITH expired AS (
		DELETE FROM gateway_oidc_transactions WHERE expires_at<=clock_timestamp()
	)
	INSERT INTO gateway_oidc_transactions (state_hash,browser_hash,nonce,verifier,return_to,expires_at)
	VALUES ($1,$2,$3,$4,$5,clock_timestamp()+make_interval(secs=>$6))`,
		tokenHash(state), tokenHash(browser), nonce, verifier, returnTo.String(), oidcLoginTTL.Seconds())
	if err != nil {
		writeError(w, errInternal)
		return
	}
	http.SetCookie(w, g.adminCookie(r, oidcBrowserCookie, browser, int(oidcLoginTTL.Seconds()), http.SameSiteLaxMode))
	location := g.oidc.oauth.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier), oidc.Nonce(nonce))
	writeReply(w, reply{status: http.StatusFound, location: location})
}

type oidcBrowserIdentity struct {
	subject string
	groups  []string
	issued  time.Time
	expires time.Time
}

func (flow *oidcLogin) exchange(ctx context.Context, code, verifier, nonce string) (oidcBrowserIdentity, error) {
	ctx = oidc.ClientContext(ctx, flow.client)
	token, err := flow.oauth.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		return oidcBrowserIdentity{}, errUnauthenticated
	}
	raw, _ := token.Extra("id_token").(string)
	idToken, err := flow.verifier.Verify(ctx, raw)
	now := time.Now()
	if err != nil || idToken.Issuer != flow.issuer || len(idToken.Audience) != 1 ||
		!validLabel(idToken.Subject, 255) || idToken.IssuedAt.IsZero() || idToken.IssuedAt.After(now) ||
		!idToken.Expiry.After(now) || !idToken.Expiry.After(idToken.IssuedAt) ||
		subtle.ConstantTimeCompare([]byte(nonce), []byte(idToken.Nonce)) != 1 {
		return oidcBrowserIdentity{}, errUnauthenticated
	}
	var claims struct {
		Groups          []string `json:"groups"`
		AuthorizedParty *string  `json:"azp"`
		NotBefore       *int64   `json:"nbf"`
	}
	if err := idToken.Claims(&claims); err != nil ||
		claims.AuthorizedParty != nil && *claims.AuthorizedParty != flow.oauth.ClientID ||
		claims.NotBefore != nil && now.Before(time.Unix(*claims.NotBefore, 0)) {
		return oidcBrowserIdentity{}, errUnauthenticated
	}
	if idToken.AccessTokenHash != "" && idToken.VerifyAccessToken(token.AccessToken) != nil {
		return oidcBrowserIdentity{}, errUnauthenticated
	}
	groups := []string{}
	for _, group := range claims.Groups {
		if validLabel(group, 512) && !slices.Contains(groups, group) {
			groups = append(groups, group)
		}
	}
	return oidcBrowserIdentity{idToken.Subject, groups, idToken.IssuedAt, idToken.Expiry}, nil
}

// Only a top-level browser navigation returns to the login screen. Never
// reflect callback parameters or an IdP error description in the Location.
func (g *Gateway) oidcFailure(w http.ResponseWriter, r *http.Request, fault *apiError, returnTo string) {
	if r.Header.Get("Sec-Fetch-Mode") != "navigate" || r.Header.Get("Sec-Fetch-Dest") != "document" {
		writeError(w, fault)
		return
	}
	reason := "server_error"
	if fault.status == http.StatusUnauthorized {
		reason = "expired"
		if returnTo != "" {
			reason = "unauthenticated"
			switch code := r.URL.Query().Get("error"); code {
			case "access_denied", "temporarily_unavailable", "server_error":
				reason = code
			}
		}
	} else if fault.status == http.StatusForbidden {
		reason = "forbidden"
	}
	target := url.URL{Path: g.adminBasePath + "/", RawQuery: "oidc_error=" + reason}
	if saved, err := url.Parse(returnTo); err == nil && saved.Path == target.Path {
		target.Fragment, target.RawFragment = saved.Fragment, saved.RawFragment
	}
	writeReply(w, reply{status: http.StatusSeeOther, location: target.String()})
}

func (g *Gateway) finishOIDC(w http.ResponseWriter, r *http.Request) {
	if !g.oidcGET(w, r) {
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	browser, cookieErr := r.Cookie(oidcBrowserCookie)
	state := query.Get("state")
	if err != nil || cookieErr != nil || len(query["state"]) != 1 || len(state) != 43 {
		g.oidcFailure(w, r, errUnauthenticated, "")
		return
	}
	var nonce, verifier, returnTo string
	err = g.db.QueryRowContext(r.Context(), `DELETE FROM gateway_oidc_transactions
		WHERE state_hash=$1 AND browser_hash=$2 AND expires_at>clock_timestamp()
		RETURNING nonce,verifier,return_to`, tokenHash(state), tokenHash(browser.Value)).
		Scan(&nonce, &verifier, &returnTo)
	if err != nil {
		fault := errInternal
		if errors.Is(err, sql.ErrNoRows) {
			fault = errUnauthenticated
		}
		g.oidcFailure(w, r, fault, "")
		return
	}
	http.SetCookie(w, g.adminCookie(r, oidcBrowserCookie, "", -1, http.SameSiteLaxMode))
	var identity oidcBrowserIdentity
	var exchangeErr error = errUnauthenticated
	if code := query.Get("code"); len(query["code"]) == 1 && code != "" && len(code) <= 4096 &&
		!query.Has("error") && (!query.Has("iss") || len(query["iss"]) == 1 && query.Get("iss") == g.oidc.issuer) {
		identity, exchangeErr = g.oidc.exchange(r.Context(), code, verifier, nonce)
	}
	// The back-channel call runs before opening a Gateway transaction.
	out, err := g.execute(r, "", "auth.login", func(op *operation) (reply, error) {
		if exchangeErr != nil || !identity.expires.After(op.now) {
			op.event.ReasonCode = "unauthenticated"
			return reply{}, errUnauthenticated
		}
		return op.finishOIDC(identity, returnTo)
	})
	if err != nil {
		var fault *apiError
		if !errors.As(err, &fault) {
			fault = errInternal
		}
		g.oidcFailure(w, r, fault, returnTo)
		return
	}
	writeReply(w, out)
}

func (op *operation) finishOIDC(identity oidcBrowserIdentity, returnTo string) (reply, error) {
	approved, err := op.approvedOIDCGroups(identity.groups)
	if err != nil {
		return reply{}, err
	}
	id, known, err := op.identifyOIDCActor(identity.subject, approved)
	if err != nil {
		op.event.ReasonCode = "group_not_approved"
		return reply{}, err
	}
	// Each cookie keeps its approved group snapshot; the latest signed
	// observation removes groups from older cookies.
	if _, err := op.exec(`UPDATE gateway_admin_actors SET oidc_groups=$2,oidc_client_id=$3,
		oidc_groups_issued_at=$4,pending_identity=false WHERE id=$1 AND
		(oidc_client_id<>$3 OR oidc_groups_issued_at IS NULL OR oidc_groups_issued_at<=$4)`,
		id, pq.Array(approved), op.gateway.oidc.oauth.ClientID, identity.issued); err != nil {
		return reply{}, err
	}
	assignments, err := op.currentAssignments(id, approved, true)
	if err != nil {
		return reply{}, err
	}
	actor := Actor{Kind: "human", ID: id, Role: displayRole(assignments)}
	op.event.Actor = &actor
	if len(assignments) == 0 {
		op.event.ReasonCode = "grant_revoked"
		if len(approved) == 0 {
			op.event.ReasonCode = "group_not_approved"
		}
		if known {
			// Keep the verified loss of group membership even if no session can be issued.
			op.event.Outcome = errForbidden.Code
			return respond(http.StatusForbidden, map[string]*apiError{"error": errForbidden}), nil
		}
		return reply{}, errForbidden
	}
	op.event.ReasonCode = "authenticated"
	p := principal{AdminIdentity: AdminIdentity{actor, assignments}}
	out, err := op.createAdminSession("oidc", p, nil, approved, adminSessionTTL)
	out.status, out.location, out.body = http.StatusSeeOther, returnTo, nil
	return out, err
}
