package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"

	"github.com/whippet/corgi/runtime"
)

func callbackURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil && u.Fragment == ""
}

type domainCallbacks struct {
	client   http.Client
	projects map[runtime.ProjectKey]project
}

func (d *domainCallbacks) execute(ctx context.Context, grant runtime.ToolGrant, arguments json.RawMessage) (json.RawMessage, error) {
	p := d.projects[runtime.ProjectKey{WorkspaceID: grant.WorkspaceID, ProjectID: grant.ProjectID}]
	return d.post(ctx, p.ToolURLs[grant.ToolID], p.TokenEnv, struct {
		Grant     runtime.ToolGrant `json:"grant"`
		Arguments json.RawMessage   `json:"arguments"`
	}{grant, arguments})
}

func (d *domainCallbacks) store(ctx context.Context, a runtime.Assignment, text string) (string, error) {
	p := d.projects[runtime.ProjectKey{WorkspaceID: a.WorkspaceID, ProjectID: a.ProjectID}]
	data, err := d.post(ctx, p.ResultURL, p.TokenEnv, map[string]string{
		"project_id": a.ProjectID, "workspace_id": a.WorkspaceID, "user_id": a.UserID,
		"task_id": a.TaskID, "attempt_id": a.AttemptID, "output": text,
	})
	if err != nil {
		return "", err
	}
	var output struct {
		ResultRef string `json:"result_ref"`
	}
	if json.Unmarshal(data, &output) != nil || output.ResultRef == "" {
		return "", errors.New("invalid result callback response")
	}
	return output.ResultRef, nil
}

func (d *domainCallbacks) post(ctx context.Context, endpoint, tokenEnv string, payload any) (json.RawMessage, error) {
	if endpoint == "" {
		return nil, errors.New("domain callback is not configured")
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("could not prepare domain callback")
	}
	req.Header.Set("Content-Type", "application/json")
	if tokenEnv != "" {
		token := os.Getenv(tokenEnv)
		if token == "" {
			return nil, errors.New("domain callback credential is missing")
		}
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return nil, errors.New("domain callback failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("domain callback returned HTTP %d", resp.StatusCode)
	}
	const maxSize = 1 << 20
	output, err := io.ReadAll(io.LimitReader(resp.Body, maxSize+1))
	if err != nil || len(output) > maxSize || !json.Valid(output) {
		return nil, errors.New("invalid domain callback response")
	}
	return output, nil
}
