package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"

	"github.com/whippet/corgi"
)

// Only the host may attach a verified administrator to its internal requests.
type adminKey struct{}

func hostAdminIdentity(req *http.Request) (gateway.AdminIdentity, error) {
	id, _ := req.Context().Value(adminKey{}).(string)
	if id == "" {
		return gateway.AdminIdentity{}, nil
	}
	return gateway.AdminIdentity{
		Actor:       gateway.Actor{Kind: "human", ID: id},
		Assignments: []gateway.RoleAssignment{{ID: id, Role: "superadmin"}},
	}, nil
}

var projectRef = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{2,62}$`)
var publicationAlias = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,127}$`)

type task struct {
	ID     string `json:"id"`
	Status struct {
		State string `json:"state"`
	} `json:"status"`
}

type host struct {
	handler               http.Handler
	base                  url.URL
	project, alias, token string
}

func (h host) call(ctx context.Context, command, id, input string) (task, error) {
	u := h.base
	// The host has already removed the external mount prefix at this boundary.
	if !projectRef.MatchString(h.project) || !publicationAlias.MatchString(h.alias) {
		return task{}, errors.New("invalid project or alias")
	}
	u.Path = "/v1/projects/" + h.project + "/agents/" + h.alias + "/http"
	u.RawPath = ""
	method := http.MethodGet
	var body bytes.Buffer
	var result struct {
		Task task `json:"task"`
	}
	var target any = &result.Task
	if command == "run" {
		method = http.MethodPost
		u.Path += "/message:send"
		target = &result
		if err := json.NewEncoder(&body).Encode(map[string]any{
			"message": map[string]any{"messageId": id, "role": "ROLE_USER",
				"parts": []any{map[string]any{"data": map[string]string{"text": input}}}},
		}); err != nil {
			return task{}, err
		}
	} else {
		if id == "" || id == "." || id == ".." || url.PathEscape(id) != id {
			return task{}, errors.New("invalid task ID")
		}
		u.Path += "/tasks/" + id
	}
	req := httptest.NewRequestWithContext(ctx, method, u.String(), &body)
	req.Header.Set("Authorization", "Bearer "+h.token)
	req.Header.Set("A2A-Version", "1.0")
	req.Header.Set("Accept", "application/a2a+json")
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/a2a+json")
	}
	response := httptest.NewRecorder()
	h.handler.ServeHTTP(response, req)
	if err := ctx.Err(); err != nil {
		return task{}, err
	}
	if response.Code != http.StatusOK {
		return task{}, fmt.Errorf("A2A HTTP %d", response.Code)
	}
	if json.NewDecoder(response.Body).Decode(target) != nil || result.Task.ID == "" || result.Task.Status.State == "" {
		return task{}, errors.New("invalid A2A Task")
	}
	return result.Task, nil
}
