package gateway

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-ldap/ldap/v3"
	"github.com/lib/pq"
)

type LDAPConfig struct {
	URL               string `json:"url"`
	BaseDN            string `json:"base_dn"`
	BindDN            string `json:"bind_dn"`
	BindPassword      string `json:"bind_password"`
	CAFile            string `json:"ca_file,omitempty"`
	UsernameAttribute string `json:"username_attribute,omitempty"`
	SubjectAttribute  string `json:"subject_attribute,omitempty"`
	GroupAttribute    string `json:"group_attribute,omitempty"`
}

type ldapLogin struct {
	issuer, configID string
	authenticate     func(context.Context, string, string) (ldapIdentity, error)
}

type ldapIdentity struct {
	subject string
	groups  []string
	issued  time.Time
}

var ldapAttribute = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]*$`)
var errDirectory = &apiError{503, "directory_unavailable", "Directory unavailable"}

func configureLDAP(admin AdminConfig, origin string) (string, string, *ldapLogin, error) {
	base, ok := adminPath(admin.BasePath)
	if !ok {
		return "", "", nil, fmt.Errorf("configure an absolute admin base path")
	}
	if admin.LDAP == nil {
		return base, origin, nil, nil
	}
	cfg := *admin.LDAP
	u, err := url.Parse(cfg.URL)
	if err != nil || u.Scheme != "ldaps" || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery || strings.Contains(cfg.URL, "#") {
		return "", "", nil, fmt.Errorf("configure an ldaps://host[:port] URL")
	}
	for _, dn := range []string{cfg.BaseDN, cfg.BindDN} {
		if parsed, err := ldap.ParseDN(dn); err != nil || len(parsed.RDNs) == 0 {
			return "", "", nil, fmt.Errorf("configure LDAP base_dn and bind_dn")
		}
	}
	if cfg.BindPassword == "" {
		return "", "", nil, fmt.Errorf("configure LDAP bind_password")
	}
	if cfg.UsernameAttribute == "" {
		cfg.UsernameAttribute = "uid"
	}
	if cfg.SubjectAttribute == "" {
		cfg.SubjectAttribute = "entryUUID"
	}
	if cfg.GroupAttribute == "" {
		cfg.GroupAttribute = "memberOf"
	}
	for _, attr := range []string{cfg.UsernameAttribute, cfg.SubjectAttribute, cfg.GroupAttribute} {
		if !ldapAttribute.MatchString(attr) {
			return "", "", nil, fmt.Errorf("invalid LDAP attribute name")
		}
	}
	tc := &tls.Config{ServerName: u.Hostname(), MinVersion: tls.VersionTLS12}
	if cfg.CAFile != "" {
		pem, err := os.ReadFile(cfg.CAFile)
		tc.RootCAs = x509.NewCertPool()
		if err != nil || !tc.RootCAs.AppendCertsFromPEM(pem) {
			return "", "", nil, fmt.Errorf("cannot load LDAP CA file")
		}
	}
	port := u.Port()
	if port == "" {
		port = "636"
	}
	addr := net.JoinHostPort(u.Hostname(), port)
	key := strings.Join([]string{cfg.URL, cfg.BaseDN, cfg.UsernameAttribute, cfg.SubjectAttribute, cfg.GroupAttribute}, "\x00")
	flow := &ldapLogin{issuer: cfg.URL, configID: fmt.Sprintf("%x", sha256.Sum256([]byte(key)))}
	flow.authenticate = func(ctx context.Context, user, password string) (ldapIdentity, error) {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		dialer := tls.Dialer{Config: tc}
		raw, err := dialer.DialContext(ctx, "tcp", addr)
		if err != nil {
			return ldapIdentity{}, errDirectory
		}
		stop := context.AfterFunc(ctx, func() { raw.Close() })
		defer stop()
		conn := ldap.NewConn(raw, true)
		conn.Start()
		defer conn.Close()
		if err := conn.Bind(cfg.BindDN, cfg.BindPassword); err != nil {
			return ldapIdentity{}, errDirectory
		}
		issued := time.Now().UTC()
		filter := "(" + cfg.UsernameAttribute + "=" + ldap.EscapeFilter(user) + ")"
		result, err := conn.Search(ldap.NewSearchRequest(cfg.BaseDN, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, 2, 8, false, filter, []string{cfg.SubjectAttribute, cfg.GroupAttribute}, nil))
		if ldap.IsErrorWithCode(err, ldap.LDAPResultSizeLimitExceeded) {
			return ldapIdentity{}, errUnauthenticated
		}
		if err != nil {
			return ldapIdentity{}, errDirectory
		}
		if len(result.Entries) != 1 || len(result.Referrals) != 0 {
			return ldapIdentity{}, errUnauthenticated
		}
		entry := result.Entries[0]
		ids := entry.GetEqualFoldAttributeValues(cfg.SubjectAttribute)
		if entry.DN == "" || len(ids) != 1 || !validLabel(ids[0], 255) || !utf8.ValidString(ids[0]) {
			return ldapIdentity{}, errUnauthenticated
		}
		if err := conn.Bind(entry.DN, password); err != nil {
			if ldap.IsErrorWithCode(err, ldap.LDAPResultInvalidCredentials) {
				return ldapIdentity{}, errUnauthenticated
			}
			return ldapIdentity{}, errDirectory
		}
		return ldapIdentity{subject: ids[0], groups: entry.GetEqualFoldAttributeValues(cfg.GroupAttribute), issued: issued}, nil
	}
	return base, origin, flow, nil
}

func (g *Gateway) loginLDAP(r *http.Request) (reply, error) {
	if g.ldap == nil {
		return reply{}, errNotFound
	}
	if !g.validAdminOrigin(r) {
		return reply{}, errForbidden
	}
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decode(r, &body, false); err != nil {
		return reply{}, err
	}
	if !validLabel(body.Username, 255) || body.Password == "" || len(body.Password) > 4096 {
		return reply{}, invalid("LDAP username and password required")
	}
	// Keep network I/O outside the database transaction.
	identity, err := g.ldap.authenticate(r.Context(), body.Username, body.Password)
	return g.execute(r, "", "auth.login", func(op *operation) (reply, error) {
		if err != nil {
			if err == errUnauthenticated {
				op.event.ReasonCode = "unauthenticated"
				return reply{}, errUnauthenticated
			}
			op.event.ReasonCode = "directory_unavailable"
			return reply{}, errDirectory
		}
		return op.finishLDAP(identity)
	})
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

func (op *operation) finishLDAP(identity ldapIdentity) (reply, error) {
	approved, err := op.approvedLDAPGroups(identity.groups)
	if err != nil {
		return reply{}, err
	}
	id, known, err := op.identifyLDAPActor(identity.subject, approved)
	if err != nil {
		op.event.ReasonCode = "group_not_approved"
		return reply{}, err
	}
	// Each cookie keeps its approved group snapshot; the latest directory
	// observation removes groups from older cookies.
	if _, err := op.exec(`UPDATE gateway_admin_actors SET ldap_groups=$2,ldap_config_id=$3,
		ldap_groups_issued_at=$4,pending_identity=false WHERE id=$1 AND
		(ldap_config_id<>$3 OR ldap_groups_issued_at IS NULL OR ldap_groups_issued_at<=$4)`,
		id, pq.Array(approved), op.gateway.ldap.configID, identity.issued); err != nil {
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
	return op.createAdminSession("ldap", p, nil, approved, adminSessionTTL)
}
