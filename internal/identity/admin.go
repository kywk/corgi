package identity

import (
	"context"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-ldap/ldap/v3"
	"github.com/whippet/corgi/internal/platform/httpkit"
	"golang.org/x/crypto/bcrypt"
)

type AdminUser struct {
	ID, Login string
	Enabled   bool
}

type Session struct {
	UserID    string
	CSRF      string
	ExpiresAt time.Time
}

const SessionCookie = "gateway_admin_session"

func (s *Store) CreateAdmin(ctx context.Context, u AdminUser, password string) error {
	if !validID(u.ID) || !validID(u.Login) {
		return ErrInvalid
	}
	// A NULL hash permits external authentication only.
	var hash *string
	if password != "" {
		b, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
		if err != nil {
			return err
		}
		h := string(b)
		hash = &h
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO identity_admin_users(user_id,login,password_hash,enabled) VALUES($1,$2,$3,$4)`, u.ID, u.Login, hash, u.Enabled)
	return err
}

func (s *Store) BindExternal(ctx context.Context, user, issuer, subject string) error {
	if !validID(issuer) || !validID(subject) {
		return ErrInvalid
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO identity_external_identities(issuer,subject,user_id) VALUES($1,$2,$3)`, issuer, subject, user)
	return err
}

type Directory struct {
	URL, BaseDN, BindDN, BindPassword string
	Roots                             *x509.CertPool
}

func (d Directory) authenticate(ctx context.Context, login, password string) (string, error) {
	u, err := url.Parse(d.URL)
	if err != nil || u.Scheme != "ldaps" || u.Hostname() == "" || u.User != nil || !validID(d.BaseDN) || !validID(login) || password == "" {
		return "", ErrInvalid
	}
	port := u.Port()
	if port == "" {
		port = "636"
	}
	dialer := tls.Dialer{NetDialer: &net.Dialer{Timeout: 5 * time.Second}, Config: &tls.Config{ServerName: u.Hostname(), RootCAs: d.Roots, MinVersion: tls.VersionTLS12}}
	raw, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(u.Hostname(), port))
	if err != nil {
		return "", err
	}
	conn := ldap.NewConn(raw, true)
	conn.Start()
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { raw.Close() })
	defer stop()
	conn.SetTimeout(5 * time.Second)
	if d.BindDN != "" {
		if err = conn.Bind(d.BindDN, d.BindPassword); err != nil {
			return "", err
		}
	}
	req := ldap.NewSearchRequest(d.BaseDN, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, 2, 5, false, "(uid="+ldap.EscapeFilter(login)+")", []string{"1.1"}, nil)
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
	dn := result.Entries[0].DN
	if err = conn.Bind(dn, password); err != nil {
		if ldap.IsErrorWithCode(err, ldap.LDAPResultInvalidCredentials) {
			return "", ErrDenied
		}
		return "", err
	}
	return dn, nil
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

func (a Admin) cookie(r *http.Request, value string, expires time.Time) *http.Cookie {
	secure := r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") || strings.HasPrefix(a.Origin, "https://")
	return &http.Cookie{Name: SessionCookie, Path: "/v1/admin", Value: value, HttpOnly: true, Secure: secure, SameSite: http.SameSiteStrictMode, Expires: expires}
}

// Login requires a trusted choice of authentication backend. Return CSRF
// in the login response and require it in X-CSRF-Token on subsequent writes.
func (a Admin) Login(w http.ResponseWriter, r *http.Request, login, password string) (Session, error) {
	if !a.validOrigin(r) || !validID(login) || password == "" {
		return Session{}, ErrDenied
	}
	ctx := r.Context()
	var user string
	if a.Directory != nil {
		dn, err := a.Directory.authenticate(ctx, login, password)
		if err != nil {
			return Session{}, err
		}
		err = a.Store.pool.QueryRow(ctx, `SELECT user_id FROM identity_external_identities WHERE issuer=$1 AND subject=$2`, a.Directory.URL, dn).Scan(&user)
		if err != nil {
			return Session{}, checked(err)
		}
	} else {
		var hash string
		err := a.Store.pool.QueryRow(ctx, `SELECT user_id,password_hash FROM identity_admin_users WHERE login=$1 AND enabled AND password_hash IS NOT NULL`, login).Scan(&user, &hash)
		if err != nil {
			return Session{}, checked(err)
		}
		if len(password) > 72 || bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
			return Session{}, ErrDenied
		}
	}
	session, token, err := a.Store.StartSession(ctx, user)
	if err != nil {
		return Session{}, err
	}
	http.SetCookie(w, a.cookie(r, token, session.ExpiresAt))
	return session, nil
}

// Derive a separate CSRF token so a session refresh can restore it without
// storing plaintext or rotating the token in other tabs.
func sessionCSRF(token string) string { return digest("admin-csrf:" + token) }

// StartSession exchanges an already authenticated user ID for an opaque cookie.
func (s *Store) StartSession(ctx context.Context, user string) (Session, string, error) {
	token := secret()
	session := Session{user, sessionCSRF(token), time.Now().UTC().Add(8 * time.Hour)}
	tag, err := s.pool.Exec(ctx, `INSERT INTO identity_admin_sessions(session_hash,user_id,csrf_hash,expires_at)
 SELECT $1,user_id,$2,$3 FROM identity_admin_users u WHERE user_id=$4 AND enabled
 AND EXISTS(SELECT 1 FROM identity_workspace_members m JOIN identity_workspaces w USING(workspace_id)
 WHERE m.user_id=u.user_id AND w.enabled)`, digest(token), digest(session.CSRF), session.ExpiresAt, user)
	if err != nil {
		return Session{}, "", err
	}
	if tag.RowsAffected() != 1 {
		return Session{}, "", ErrDenied
	}
	return session, token, nil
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

func (a Admin) Logout(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodDelete {
		return ErrDenied
	}
	if _, err := a.Authenticate(r); err != nil {
		return err
	}
	c, _ := r.Cookie(SessionCookie)
	_, err := a.Store.pool.Exec(r.Context(), "DELETE FROM identity_admin_sessions WHERE session_hash=$1", digest(c.Value))
	if err != nil {
		return err
	}
	expired := a.cookie(r, "", time.Unix(1, 0))
	expired.MaxAge = -1
	http.SetCookie(w, expired)
	return nil
}

func (a Admin) RequireSession(next func(http.ResponseWriter, *http.Request, Session)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		session, err := a.Authenticate(r)
		if err != nil {
			status := http.StatusForbidden
			if err != ErrDenied {
				status = http.StatusServiceUnavailable
			}
			httpkit.WriteProblem(w, httpkit.ProblemDetail{Status: status})
			return
		}
		next(w, r, session)
	})
}
