package main

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"

	corgi "github.com/whippet/corgi/sdks/go"
)

type report struct {
	Command        string `json:"command"`
	OK             bool   `json:"ok"`
	Code           string `json:"code"`
	RegistrationID string `json:"registrationId,omitempty"`
	TraceID        string `json:"traceId,omitempty"`
	RetryAfter     int    `json:"retryAfter,omitempty"`
	Items          []item `json:"items"`
	exit           int
}

type item struct {
	Name    string   `json:"name"`
	Status  string   `json:"status"`
	Kind    string   `json:"kind,omitempty"`
	Reasons []string `json:"reasons,omitempty"`
	*Dimensions
}

type Dimensions struct {
	Enabled   bool   `json:"enabled"`
	Online    string `json:"online"`
	Available bool   `json:"available"`
	Ready     bool   `json:"ready"`
}

var (
	traceID        = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
	registrationID = regexp.MustCompile(`^reg_[A-Za-z0-9_-]{1,124}$`)
)

// Only stable protocol values cross the output boundary. Messages, suggestions,
// raw errors and arbitrary server text can contain credentials or source data.
func classify(code string) (string, int) {
	switch code {
	case "unauthenticated", "credential_suspended", "key_invalid", "key_expired", "permission_denied", "access_client_mismatch", "not_found", "project_inaccessible", "project_suspended":
		return code, 3
	case "revision_conflict", "version_conflict", "version_mismatch", "binding_conflict", "evidence_expired", "idempotency_conflict", "rejected", "changes_requested", "resource_revoked", "revoked", "retired":
		return code, 5
	case "rate_limited", "quota_exceeded", "transport_error", "invalid_response", "internal_error", "service_unavailable":
		return code, 6
	case "invalid_request", "payload_too_large", "hash_mismatch", "invalid_manifest", "unsupported_version":
		return code, 2
	case "pending_review", "unassigned", "binding_disabled", "dependency_unavailable", "runtime_unavailable", "status_expired", "agent_offline", "online_unknown", "capacity_busy", "queue_full", "project_unavailable", "not_ready", "missing", "disabled", "submitted", "reviewing", "testing", "approved":
		return code, 4
	case "enabled", "available", "ready", "present", "valid", "":
		return code, 0
	}
	return "unknown", 4
}

func (r *report) fail(exit int, code string, e *corgi.SDKError) {
	r.exit, r.Code = exit, code
	r.TraceID, r.RetryAfter = "", 0
	if e != nil {
		if traceID.MatchString(e.TraceID) {
			r.TraceID = e.TraceID
		}
		r.RetryAfter = max(0, e.RetryAfter)
	}
}

func (r *report) problem(err error) {
	var e *corgi.SDKError
	switch {
	case errors.Is(err, context.Canceled):
		r.fail(130, "interrupted", nil)
	case errors.Is(err, context.DeadlineExceeded):
		r.fail(4, "timeout", nil)
	case errors.As(err, &e):
		code, n := classify(e.Code)
		if code == "unknown" || n == 0 {
			code, n = "invalid_response", 6
		}
		switch e.Category {
		case "ConfigurationError":
			n = 2
			if code == "invalid_response" {
				code = "invalid_request"
			}
		case "AuthenticationError", "AuthorizationError":
			n = 3
		case "VersionConflictError":
			n = 5
		case "TransportError", "RateLimitError":
			n = 6
		}
		r.fail(n, code, e)
	default:
		r.fail(6, "transport_error", nil)
	}
}

func (r *report) consider(raw string, e *corgi.SDKError, includePending bool) {
	code, n := classify(raw)
	if n == 0 || n == 4 && !includePending {
		return
	}
	priority := [...]int{2, 3, 5, 6, 4, 0}
	if slices.Index(priority[:], n) < slices.Index(priority[:], r.exit) {
		r.fail(n, code, e)
	}
}

func (v *item) explain(reason string, e *corgi.SDKError) {
	add := func(raw string) {
		code, _ := classify(raw)
		if code != "" && code != v.Status && !slices.Contains(v.Reasons, code) {
			v.Reasons = append(v.Reasons, code)
		}
	}
	add(reason)
	if e != nil {
		add(e.Code)
		for _, why := range e.Reasons {
			add(why)
		}
	}
}

func (r *report) redact(key string) {
	if key == "" {
		return
	}
	clean := func(s string) string {
		if strings.Contains(s, key) {
			return "[redacted]"
		}
		return s
	}
	r.RegistrationID = clean(r.RegistrationID)
	r.TraceID = clean(r.TraceID)
	for i := range r.Items {
		v := &r.Items[i]
		v.Name = clean(v.Name)
	}
}
