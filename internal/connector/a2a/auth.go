package a2a

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/whippet/corgi/internal/platform/httpkit"
	"github.com/whippet/corgi/internal/registry"
)

var (
	ErrInvalidAuth   = errors.New("a2a: invalid upstream auth configuration")
	ErrTokenExchange = errors.New("a2a: oauth2 token exchange failed")
)

// AuthConfig configures outbound authentication to a Direct Agent.
type AuthConfig struct {
	Type       string   `json:"type,omitempty"`
	HeaderName string   `json:"headerName,omitempty"`
	TokenURL   string   `json:"tokenUrl,omitempty"`
	ClientID   string   `json:"clientId,omitempty"`
	Scopes     []string `json:"scopes,omitempty"`
	Secret     string   `json:"-"`
}

func hasControlChars(s string) bool { return strings.ContainsAny(s, "\r\n\x00") }

func validHeaderName(name string) bool {
	if name == "" || hasControlChars(name) {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "host", "content-length", "content-type":
		return false
	}
	for i := range len(name) {
		c := name[i]
		isAlphaNum := (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
		if !isAlphaNum && !strings.ContainsRune("!#$%&'*+-.^_`|~", rune(c)) {
			return false
		}
	}
	return true
}

// Validate checks auth mode parameters and SSRF policy for OAuth2 token URLs.
func (c AuthConfig) Validate(allowlist httpkit.UpstreamAllowlist) error {
	switch c.Type {
	case "", "none":
		return nil
	case "bearer":
		if c.Secret == "" || hasControlChars(c.Secret) {
			return ErrInvalidAuth
		}
	case "api_key_header":
		if !validHeaderName(c.HeaderName) || c.Secret == "" || hasControlChars(c.Secret) {
			return ErrInvalidAuth
		}
	case "oauth2_client_credentials":
		if c.ClientID == "" || hasControlChars(c.ClientID) || c.Secret == "" || hasControlChars(c.Secret) || !registry.ValidEndpointURL(c.TokenURL, allowlist) {
			return ErrInvalidAuth
		}
	default:
		return ErrInvalidAuth
	}
	return nil
}

// WrapClient returns a copy of base whose transport injects c's upstream credentials.
func (c AuthConfig) WrapClient(agentID string, base *http.Client, allowlist httpkit.UpstreamAllowlist, cache *TokenCache) (*http.Client, error) {
	if err := c.Validate(allowlist); err != nil {
		return nil, err
	}
	if cache == nil {
		cache = defaultTokenCache
	}
	var hc http.Client
	if base != nil {
		hc = *base
	}
	if hc.Transport == nil {
		hc.Transport = &http.Transport{DialContext: allowlist.DialContext, TLSHandshakeTimeout: 10 * time.Second, IdleConnTimeout: time.Minute}
	}
	if c.Type == "" || c.Type == "none" {
		return &hc, nil
	}
	hc.Transport = &authTransport{base: hc.Transport, agentID: agentID, cfg: c, tokenClient: oauth2TokenClient(base, allowlist), cache: cache}
	return &hc, nil
}

func oauth2TokenClient(base *http.Client, allowlist httpkit.UpstreamAllowlist) *http.Client {
	tr := &http.Transport{DialContext: allowlist.DialContext, TLSHandshakeTimeout: 10 * time.Second, IdleConnTimeout: time.Minute}
	if base != nil {
		if bt, ok := base.Transport.(*http.Transport); ok && bt.TLSClientConfig != nil {
			tr.TLSClientConfig = bt.TLSClientConfig.Clone()
		}
	}
	return &http.Client{Timeout: 10 * time.Second, Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

type authTransport struct {
	base        http.RoundTripper
	agentID     string
	cfg         AuthConfig
	tokenClient *http.Client
	cache       *TokenCache
}

func (t *authTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	switch t.cfg.Type {
	case "bearer":
		r := req.Clone(req.Context())
		r.Header.Set("Authorization", "Bearer "+t.cfg.Secret)
		return t.base.RoundTrip(r)
	case "api_key_header":
		r := req.Clone(req.Context())
		r.Header.Set(t.cfg.HeaderName, t.cfg.Secret)
		return t.base.RoundTrip(r)
	case "oauth2_client_credentials":
		return t.roundTripOAuth2(req)
	default:
		return t.base.RoundTrip(req)
	}
}

func (t *authTransport) roundTripOAuth2(req *http.Request) (*http.Response, error) {
	token, err := t.cache.getToken(req.Context(), t.agentID, t.cfg, t.tokenClient, false)
	if err != nil {
		return nil, err
	}
	r1 := req.Clone(req.Context())
	r1.Header.Set("Authorization", "Bearer "+token)
	resp, err := t.base.RoundTrip(r1)
	if err != nil || resp.StatusCode != http.StatusUnauthorized || (req.Body != nil && req.Body != http.NoBody && req.GetBody == nil) {
		return resp, err
	}
	resp.Body.Close()
	t.cache.invalidate(t.agentID, t.cfg, token)
	fresh, err := t.cache.getToken(req.Context(), t.agentID, t.cfg, t.tokenClient, true)
	if err != nil {
		return nil, err
	}
	r2 := req.Clone(req.Context())
	if req.GetBody != nil {
		if r2.Body, err = req.GetBody(); err != nil {
			return nil, err
		}
	}
	r2.Header.Set("Authorization", "Bearer "+fresh)
	return t.base.RoundTrip(r2)
}
