package identity

import (
	"cmp"
	"context"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-ldap/ldap/v3"
	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/platform/database"
)

type Session struct {
	UserID    string
	CSRF      string
	ExpiresAt time.Time
}

const SessionCookie = "gateway_admin_session"

type Directory struct {
	URL, BaseDN, BindDN, BindPassword string
	// UserAttribute holds the login name. The default is uid.
	UserAttribute string
	Roots         *x509.CertPool
}

func (d Directory) authenticate(ctx context.Context, login, password string) (string, error) {
	u, err := url.Parse(d.URL)
	if err != nil || u.Scheme != "ldaps" || u.Hostname() == "" || u.User != nil || !validID(d.BaseDN) || !validID(login) || password == "" {
		return "", ErrInvalid
	}
	dialer := tls.Dialer{NetDialer: &net.Dialer{Timeout: 5 * time.Second}, Config: &tls.Config{ServerName: u.Hostname(), RootCAs: d.Roots, MinVersion: tls.VersionTLS12}}
	raw, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(u.Hostname(), cmp.Or(u.Port(), "636")))
	if err != nil {
		return "", err
	}
	conn := ldap.NewConn(raw, true)
	conn.Start()
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { raw.Close() })
	defer stop()
	conn.SetTimeout(5 * time.Second)
	dn, err := d.find(conn, login)
	if err != nil {
		return "", err
	}
	if err = conn.Bind(dn, password); ldap.IsErrorWithCode(err, ldap.LDAPResultInvalidCredentials) {
		return "", ErrDenied
	}
	if err != nil {
		return "", err
	}
	return dn, nil
}

// find returns the DN of the only entry whose login attribute matches.
func (d Directory) find(conn *ldap.Conn, login string) (string, error) {
	if d.BindDN != "" {
		if err := conn.Bind(d.BindDN, d.BindPassword); err != nil {
			return "", err
		}
	}
	req := ldap.NewSearchRequest(d.BaseDN, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, 2, 5, false, "("+cmp.Or(d.UserAttribute, "uid")+"="+ldap.EscapeFilter(login)+")", []string{"1.1"}, nil)
	result, err := conn.Search(req)
	if ldap.IsErrorWithCode(err, ldap.LDAPResultSizeLimitExceeded) {
		return "", ErrDenied
	}
	if err != nil {
		return "", err
	}
	if len(result.Entries) != 1 || result.Entries[0].DN == "" {
		return "", ErrDenied
	}
	return result.Entries[0].DN, nil
}

// Origin is the configured public origin. Only trust forwarded headers
// behind a proxy that overwrites client-supplied X-Forwarded-Proto.
type Admin struct {
	Store     *Store
	Origin    string
	Directory *Directory
}

func (a Admin) validOrigin(r *http.Request) bool {
	u, err := url.Parse(a.Origin)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" &&
		a.Origin == u.Scheme+"://"+u.Host && len(r.Header.Values("Origin")) == 1 && r.Header.Get("Origin") == a.Origin
}

// Cookie carries a session token to the browser.
func (a Admin) Cookie(r *http.Request, value string, expires time.Time) *http.Cookie {
	secure := r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") || strings.HasPrefix(a.Origin, "https://")
	return &http.Cookie{Name: SessionCookie, Path: "/v1/admin", Value: value, HttpOnly: true, Secure: secure, SameSite: http.SameSiteStrictMode, Expires: expires}
}

// Verify checks the password against the company directory and returns the
// administrator linked to the account.
func (a Admin) Verify(ctx context.Context, login, password string) (string, error) {
	if a.Directory == nil || !validID(login) || password == "" {
		return "", ErrDenied
	}
	dn, err := a.Directory.authenticate(ctx, login, password)
	if err != nil {
		return "", err
	}
	var user string
	err = a.Store.pool.QueryRow(ctx, `SELECT user_id FROM identity_external_identities WHERE issuer=$1 AND subject=$2`, a.Directory.URL, dn).Scan(&user)
	return user, checked(err)
}

// Derive a separate CSRF token so a session refresh can restore it without
// storing plaintext or rotating the token in other tabs.
func sessionCSRF(token string) string { return digest("admin-csrf:" + token) }

// StartSession exchanges an already authenticated user ID for an opaque cookie.
func (s *Store) StartSession(ctx context.Context, user string) (Session, string, error) {
	token := secret()
	session := Session{user, sessionCSRF(token), time.Now().UTC().Add(cmp.Or(s.SessionTTL, 8*time.Hour))}
	err := database.WithTx(ctx, s.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `INSERT INTO identity_admin_sessions(session_hash,user_id,csrf_hash,expires_at)
 SELECT $1,user_id,$2,$3 FROM identity_admin_users u WHERE user_id=$4 AND enabled
 AND EXISTS(SELECT 1 FROM identity_workspace_members m JOIN identity_workspaces w USING(workspace_id)
 WHERE m.user_id=u.user_id AND w.enabled)`, digest(token), digest(session.CSRF), session.ExpiresAt, user)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return ErrDenied
		}
		return recordForMember(ctx, tx, user)
	})
	if err != nil {
		return Session{}, "", err
	}
	return session, token, nil
}

// RecordBlockedLogin files the block under the workspaces of the account. An
// unknown account has none.
func (s *Store) RecordBlockedLogin(ctx context.Context, login string) error {
	return database.WithTx(ctx, s.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		var user string
		err := tx.QueryRow(ctx, "SELECT user_id FROM identity_admin_users WHERE lower(login)=lower($1) ORDER BY user_id LIMIT 1", login).Scan(&user)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		return recordForMember(ctx, tx, user)
	})
}

func validCSRF(r *http.Request, hash string) bool {
	token := r.Header.Get("X-CSRF-Token")
	return token != "" && len(r.Header.Values("X-CSRF-Token")) == 1 && subtle.ConstantTimeCompare([]byte(hash), []byte(digest(token))) == 1
}

// Browsers can omit Origin on same-origin reads. Reject conflicting origins.
func (a Admin) sessionOriginOK(r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		return len(r.Header.Values("Origin")) == 0 || a.validOrigin(r)
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return a.validOrigin(r)
	default:
		return false
	}
}

func (a Admin) Authenticate(r *http.Request) (Session, error) {
	cookies := r.CookiesNamed(SessionCookie)
	if !a.sessionOriginOK(r) || len(cookies) != 1 || cookies[0].Value == "" {
		return Session{}, ErrDenied
	}
	var session Session
	var hash string
	err := a.Store.pool.QueryRow(r.Context(), `SELECT user_id,csrf_hash,expires_at FROM identity_admin_sessions
 JOIN identity_admin_users USING(user_id) WHERE enabled AND session_hash=$1 AND expires_at>now()`, digest(cookies[0].Value)).Scan(&session.UserID, &hash, &session.ExpiresAt)
	if err != nil {
		return Session{}, checked(err)
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead && !validCSRF(r, hash) {
		return Session{}, ErrDenied
	}
	session.CSRF = sessionCSRF(cookies[0].Value)
	return session, nil
}

// Logout ends the session of a request that Authenticate accepted.
func (a Admin) Logout(w http.ResponseWriter, r *http.Request) error {
	c, err := r.Cookie(SessionCookie)
	if err != nil {
		return ErrDenied
	}
	ctx := r.Context()
	err = database.WithTx(ctx, a.Store.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		var user string
		err := tx.QueryRow(ctx, "DELETE FROM identity_admin_sessions WHERE session_hash=$1 RETURNING user_id", digest(c.Value)).Scan(&user)
		if err != nil {
			return checked(err)
		}
		return recordForMember(ctx, tx, user)
	})
	if err != nil {
		return err
	}
	expired := a.Cookie(r, "", time.Unix(1, 0))
	expired.MaxAge = -1
	http.SetCookie(w, expired)
	return nil
}
