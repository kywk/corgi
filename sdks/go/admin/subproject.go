package admin

import (
	"context"
	"errors"
	"strings"
	"time"

	corgi "github.com/whippet/corgi/sdks/go"
)

type Subproject struct {
	corgi.SubprojectSummary
	WorkspaceID  string     `json:"workspaceId"`
	AccessClient string     `json:"accessClient"`
	CreatedAt    time.Time  `json:"createdAt"`
	LastUsedAt   *time.Time `json:"lastUsedAt"`
}

type SubprojectClientPolicy struct {
	AccessClient     string `json:"accessClient"`
	Name             string `json:"name"`
	CreateSubproject bool   `json:"createSubproject"`
	RateLimit        int    `json:"rateLimit"`
	Revision         int64  `json:"revision"`
}

type SubprojectRejection struct {
	At   time.Time `json:"at"`
	Code string    `json:"code"`
}

type SubprojectOverview struct {
	LatestRejection *SubprojectRejection     `json:"latestRejection,omitempty"`
	Revision        int64                    `json:"revision"`
	Limit           int                      `json:"limit"`
	ActiveCount     int                      `json:"activeCount"`
	PendingCount    int                      `json:"pendingCount"`
	Clients         []SubprojectClientPolicy `json:"clients"`
	Subprojects     []Subproject             `json:"subprojects"`
}

type UpdateSubprojectPolicyRequest struct {
	Revision         int64  `json:"revision"`
	Limit            *int   `json:"limit,omitempty"`
	AccessClient     string `json:"accessClient,omitempty"`
	CreateSubproject *bool  `json:"createSubproject,omitempty"`
}

type UpdateAccessClientSubprojectPolicyRequest struct {
	Revision  int64 `json:"revision"`
	RateLimit int   `json:"rateLimit"`
}

type SubprojectPolicyResult struct {
	Revision int64  `json:"revision"`
	AuditID  string `json:"auditId"`
}

func (c *Client) ListSubprojects(ctx context.Context, workspace, project string) (*SubprojectOverview, error) {
	return workspaceCall[SubprojectOverview](ctx, c, "GET", nil, nil, workspace, "projects", project, "subprojects")
}

func (c *Client) UpdateSubprojectPolicy(ctx context.Context, workspace, project string, req UpdateSubprojectPolicyRequest) (*SubprojectPolicyResult, error) {
	if req.Revision < 1 || req.Limit != nil && *req.Limit < 1 || req.Limit == nil && req.CreateSubproject == nil ||
		(req.AccessClient == "") != (req.CreateSubproject == nil) || strings.TrimSpace(req.AccessClient) != req.AccessClient {
		return nil, errors.New("corgi/admin: invalid subproject policy")
	}
	return workspaceCall[SubprojectPolicyResult](ctx, c, "PATCH", req, nil, workspace, "projects", project, "subproject-policy")
}

func (c *Client) UpdateAccessClientSubprojectPolicy(ctx context.Context, workspace, id string, req UpdateAccessClientSubprojectPolicyRequest) (*SubprojectPolicyResult, error) {
	if req.Revision < 1 || req.RateLimit < 1 {
		return nil, errors.New("corgi/admin: invalid subproject rate policy")
	}
	return workspaceCall[SubprojectPolicyResult](ctx, c, "PATCH", req, nil, workspace, "access-clients", id, "subproject-policy")
}
