package a2a

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const maxTokenResponseBytes = 1 << 20

var defaultTokenCache = NewTokenCache()

// TokenCache caches OAuth2 access tokens in memory keyed by (agentID, sha256(secret)).
type TokenCache struct {
	mu       sync.Mutex
	entries  map[tokenCacheKey]cachedToken
	inflight map[tokenCacheKey]*tokenFlight
}

type tokenCacheKey struct {
	agentID, tokenURL, clientID, scopes string
	secretHash                          [32]byte
}
type cachedToken struct {
	accessToken string
	expiresAt   time.Time
}
type tokenFlight struct {
	done  chan struct{}
	token string
	err   error
}

func NewTokenCache() *TokenCache {
	return &TokenCache{entries: map[tokenCacheKey]cachedToken{}, inflight: map[tokenCacheKey]*tokenFlight{}}
}

func cacheKey(agentID string, cfg AuthConfig) tokenCacheKey {
	return tokenCacheKey{agentID: agentID, tokenURL: cfg.TokenURL, clientID: cfg.ClientID, scopes: strings.Join(cfg.Scopes, " "), secretHash: sha256.Sum256([]byte(cfg.Secret))}
}

func (c *TokenCache) invalidate(agentID string, cfg AuthConfig, badToken string) {
	key := cacheKey(agentID, cfg)
	c.mu.Lock()
	defer c.mu.Unlock()
	if cur, ok := c.entries[key]; ok && cur.accessToken == badToken {
		delete(c.entries, key)
	}
}

func (c *TokenCache) getToken(ctx context.Context, agentID string, cfg AuthConfig, client *http.Client, force bool) (string, error) {
	key := cacheKey(agentID, cfg)
	c.mu.Lock()
	if !force {
		if cur, ok := c.entries[key]; ok && time.Now().Before(cur.expiresAt) {
			c.mu.Unlock()
			return cur.accessToken, nil
		}
	}
	if f, ok := c.inflight[key]; ok {
		c.mu.Unlock()
		select {
		case <-f.done:
			return f.token, f.err
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	f := &tokenFlight{done: make(chan struct{})}
	c.inflight[key] = f
	c.mu.Unlock()
	tok, ttl, err := fetchOAuth2Token(ctx, client, cfg)
	c.mu.Lock()
	delete(c.inflight, key)
	if err == nil {
		c.entries[key] = cachedToken{accessToken: tok, expiresAt: time.Now().Add(ttl)}
	}
	c.mu.Unlock()
	f.token, f.err = tok, err
	close(f.done)
	return tok, err
}

func fetchOAuth2Token(ctx context.Context, client *http.Client, cfg AuthConfig) (string, time.Duration, error) {
	form := url.Values{"grant_type": {"client_credentials"}, "client_id": {cfg.ClientID}, "client_secret": {cfg.Secret}}
	if len(cfg.Scopes) > 0 {
		form.Set("scope", strings.Join(cfg.Scopes, " "))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", 0, ErrTokenExchange
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return "", 0, fmt.Errorf("%w: %w", ErrTokenExchange, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", 0, fmt.Errorf("%w: HTTP %d", ErrTokenExchange, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxTokenResponseBytes+1))
	if err != nil || len(body) > maxTokenResponseBytes {
		return "", 0, ErrTokenExchange
	}
	var tok struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
	}
	if json.Unmarshal(body, &tok) != nil || tok.AccessToken == "" || hasControlChars(tok.AccessToken) {
		return "", 0, ErrTokenExchange
	}
	ttl := 5 * time.Minute
	if tok.ExpiresIn > 0 {
		rawTTL := time.Duration(tok.ExpiresIn) * time.Second
		ttl = max(rawTTL-min(30*time.Second, rawTTL/10), time.Second)
	}
	return tok.AccessToken, ttl, nil
}
