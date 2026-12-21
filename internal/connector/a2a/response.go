package a2a

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
)

// Bound the wire payload before the SDK materializes base64 files and histories.
// The artifact store separately enforces the configured decoded output limit.
const maxResponseBytes = 64 << 20

type responseGuard struct {
	base http.RoundTripper
	rpc  bool
}

func (g responseGuard) RoundTrip(req *http.Request) (*http.Response, error) {
	base := g.base
	if base == nil {
		base = http.DefaultTransport
	}
	resp, err := base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream") {
		return resp, nil
	}
	resp.Body = http.MaxBytesReader(nil, resp.Body, maxResponseBytes)
	if !g.rpc || resp.StatusCode != http.StatusOK {
		return resp, nil
	}

	// a2a-go v2.9 generates a string ID but doesn't compare the response ID.
	// Read a copy of the SDK request locally, never issue a second HTTP call.
	defer resp.Body.Close()
	if req.GetBody == nil {
		return nil, errUnknown
	}
	body, err := req.GetBody()
	if err != nil {
		return nil, errUnknown
	}
	defer body.Close()
	var sent, received struct{ ID, JSONRPC string }
	if json.NewDecoder(body).Decode(&sent) != nil || sent.ID == "" {
		return nil, errUnknown
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil || json.Unmarshal(data, &received) != nil || received.JSONRPC != "2.0" || received.ID != sent.ID {
		return nil, errUnknown
	}
	copyResp := *resp
	copyResp.Body = io.NopCloser(bytes.NewReader(data))
	return &copyResp, nil
}
