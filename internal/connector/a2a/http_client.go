package a2a

import (
	"cmp"
	"net/http"
	"time"

	"github.com/whippet/corgi/internal/platform/httpkit"
)

// NewHTTPClient returns the connection pool for Direct Agents. Create it once:
// the allowlist is fixed at startup and enforced whenever a connection is
// dialed. A zero timeout means 30 seconds.
func NewHTTPClient(allow httpkit.UpstreamAllowlist, timeout time.Duration) *http.Client {
	limit := cmp.Or(timeout, 30*time.Second)
	return &http.Client{
		Timeout: limit,
		Transport: &http.Transport{
			DialContext:           allow.DialContext,
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: limit,
			MaxIdleConns:          256,
			MaxIdleConnsPerHost:   16,
			IdleConnTimeout:       90 * time.Second,
		},
	}
}
