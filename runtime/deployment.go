package runtime

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
)

// NewDeploymentNodeClient uses system trust and optionally adds a private CA
// for the Gateway alone. HTTP is allowed for loopback fixtures.
func NewDeploymentNodeClient(baseURL, nodeID, token, caFile string) (*NodeClient, error) {
	if !deploymentURL(baseURL) {
		return nil, errors.New("invalid Gateway URL: HTTPS or loopback HTTP is required, without user info, a query, or a fragment")
	}
	if caFile == "" {
		return NewNodeClient(baseURL, nodeID, token, nil)
	}
	pem, err := os.ReadFile(caFile)
	if err != nil {
		return nil, errors.New("could not read Gateway CA file")
	}
	roots, err := x509.SystemCertPool()
	if err != nil {
		return nil, errors.New("could not load system TLS roots")
	}
	if !roots.AppendCertsFromPEM(pem) {
		return nil, errors.New("Gateway CA file contains no valid PEM certificate")
	}
	transport, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return nil, errors.New("Gateway CA file requires the standard HTTP transport")
	}
	private := transport.Clone()
	private.TLSClientConfig = &tls.Config{RootCAs: roots}
	return NewNodeClient(baseURL, nodeID, token, &http.Client{Transport: private})
}

func deploymentURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.ForceQuery || u.RawQuery != "" || strings.Contains(raw, "#") {
		return false
	}
	return u.Scheme == "https" || u.Scheme == "http" &&
		(strings.EqualFold(u.Hostname(), "localhost") || net.ParseIP(u.Hostname()).IsLoopback())
}
