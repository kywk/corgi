package gateway

import (
	"cmp"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"time"
)

// RudySandboxTestSite approves a dedicated HTTPS ticket adapter for one Workspace.
// Deployment administrators supply the credential through the named environment variable.
type RudySandboxTestSite struct {
	Scope
	ID            string `json:"id"`
	Name          string `json:"name"`
	Endpoint      string `json:"endpoint"`
	CredentialEnv string `json:"credential_env"`
	AllowCleanup  bool   `json:"allow_cleanup,omitempty"`
}

type sandboxTestSiteKey struct {
	Scope
	id string
}

type sandboxTestSiteView struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Destination  string `json:"destination"`
	AllowCleanup bool   `json:"allow_cleanup"`
}

type sandboxTestSite struct {
	sandboxTestSiteView
	endpoint   url.URL
	credential string
	binding    string
}

var (
	sandboxCredentialEnv = regexp.MustCompile(`^CORGI_SANDBOX_SITE_[A-Z0-9_]+$`)
	sandboxBearer        = regexp.MustCompile(`^[A-Za-z0-9._~+/\-]+=*$`)
	errSandboxTestSite   = &apiError{409, "sandbox_test_site_changed", "The approved test site or its credential changed"}
)

func configureSandboxTestSites(entries []RudySandboxTestSite, key []byte) (map[sandboxTestSiteKey]sandboxTestSite, error) {
	sites := make(map[sandboxTestSiteKey]sandboxTestSite, len(entries))
	for _, entry := range entries {
		endpoint, err := url.Parse(entry.Endpoint)
		if !validID(entry.ProjectID) || !validID(entry.WorkspaceID) || !validID(entry.ID) || !validLabel(entry.Name, 128) ||
			!sandboxCredentialEnv.MatchString(entry.CredentialEnv) || len(entry.Endpoint) > 2048 || err != nil ||
			endpoint.Scheme != "https" || endpoint.Hostname() == "" || endpoint.Opaque != "" || endpoint.User != nil ||
			endpoint.RawQuery != "" || endpoint.ForceQuery || endpoint.Fragment != "" || endpoint.RawPath != "" {
			return nil, fmt.Errorf("invalid Rudy Sandbox test site configuration")
		}
		scopeKey := sandboxTestSiteKey{entry.Scope, entry.ID}
		if _, exists := sites[scopeKey]; exists {
			return nil, fmt.Errorf("repeated Rudy Sandbox test site in the same Workspace")
		}
		credential := os.Getenv(entry.CredentialEnv)
		if len(credential) > 4096 || !sandboxBearer.MatchString(credential) {
			return nil, fmt.Errorf("missing or invalid dedicated credential for Rudy Sandbox test site %q", entry.ID)
		}
		view := sandboxTestSiteView{entry.ID, entry.Name, endpoint.String(), entry.AllowCleanup}
		digest := jsonHash(struct {
			Scope
			ID, Endpoint, Credential string
			AllowCleanup             bool
		}{entry.Scope, entry.ID, view.Destination, credential, entry.AllowCleanup})
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte("rudy-sandbox-test-site\x00"))
		mac.Write(digest)
		sites[scopeKey] = sandboxTestSite{view, *endpoint, credential, hex.EncodeToString(mac.Sum(nil))}
	}
	return sites, nil
}

func newSandboxTicketClient() *http.Client {
	return &http.Client{
		Transport:     &http.Transport{MaxIdleConns: 16, IdleConnTimeout: 30 * time.Second},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func (g *Gateway) sandboxTestSiteOptions(scope Scope) []sandboxTestSiteView {
	var options []sandboxTestSiteView
	for key, site := range g.sandboxTestSites {
		if key.Scope == scope {
			options = append(options, site.sandboxTestSiteView)
		}
	}
	slices.SortFunc(options, func(a, b sandboxTestSiteView) int { return cmp.Compare(a.ID, b.ID) })
	return options
}

func (g *Gateway) sandboxRunTestSite(run rudySandboxRun) (sandboxTestSite, error) {
	if run.TestSite == nil {
		return sandboxTestSite{}, errSandboxTestSite
	}
	site, ok := g.sandboxTestSites[sandboxTestSiteKey{run.Scope, run.TestSite.ID}]
	if !ok || site.binding != run.testSiteBinding {
		return sandboxTestSite{}, errSandboxTestSite
	}
	return site, nil
}

func (op *operation) requestedSandboxTestSite(scope Scope, id string) (*sandboxTestSite, error) {
	if id == "" {
		return nil, nil
	}
	site, found := op.gateway.sandboxTestSites[sandboxTestSiteKey{scope, id}]
	if !found {
		return nil, errNotFound
	}
	return &site, nil
}
