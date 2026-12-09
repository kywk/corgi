package gateway

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"slices"
	"time"

	"github.com/lib/pq"
)

type a2aListParams struct {
	Tenant               string     `json:"tenant"`
	ContextID            string     `json:"contextId"`
	Status               string     `json:"status"`
	PageSize             *int       `json:"pageSize"`
	PageToken            string     `json:"pageToken"`
	HistoryLength        int32      `json:"historyLength"`
	StatusTimestampAfter *time.Time `json:"statusTimestampAfter"`
	IncludeArtifacts     bool       `json:"includeArtifacts"`
}

type a2aListResponse struct {
	Tasks         []a2aTask `json:"tasks"`
	NextPageToken string    `json:"nextPageToken"`
	PageSize      int       `json:"pageSize"`
	TotalSize     int       `json:"totalSize"`
}

type a2aPageCursor struct {
	At time.Time `json:"at"`
	ID string    `json:"id"`
}

func (p a2aListParams) list(op *operation) (reply, error) {
	pageSize := 50
	if p.PageSize != nil {
		pageSize = *p.PageSize
	}
	if p.Tenant != "" || (p.ContextID != "" && !validID(p.ContextID)) || p.HistoryLength < 0 || pageSize < 1 || pageSize > 100 {
		return reply{}, invalid("Invalid tenant, contextId, historyLength or pageSize")
	}
	statuses, err := a2aStatusFilter(p.Status)
	if err != nil {
		return reply{}, err
	}
	project, scope, err := op.a2aScope()
	if err != nil {
		return reply{}, err
	}
	asUTC(p.StatusTimestampAfter)
	args := append(scope, p.ContextID, pq.Array(statuses), p.StatusTimestampAfter)
	var at *time.Time
	var id string
	if p.PageToken != "" {
		cursor, err := op.gateway.a2a.decodePageToken(p.PageToken, args)
		if err != nil {
			return reply{}, err
		}
		at, id = &cursor.At, cursor.ID
	}
	const filters = ` AND ($7='' OR t.a2a_context_id=$7) AND ($8::text[] IS NULL OR t.status=ANY($8))
		AND ($9::timestamptz IS NULL OR t.updated_at >= $9)`
	page := a2aListResponse{PageSize: pageSize, Tasks: []a2aTask{}}
	if err := op.row(`SELECT count(*)`+a2aScopedTasks+filters, args...).Scan(&page.TotalSize); err != nil {
		return reply{}, err
	}
	rows, err := op.rows(a2aTaskSelect+filters+` AND ($10::timestamptz IS NULL OR (t.updated_at,t.id)<($10,$11))
		ORDER BY t.updated_at DESC,t.id DESC LIMIT $12`, append(args, at, id, pageSize+1)...)
	if err != nil {
		return reply{}, err
	}
	tasks, err := collect(rows, scanA2ATask)
	if err != nil {
		return reply{}, err
	}
	if len(tasks) > pageSize {
		last := tasks[pageSize-1]
		page.NextPageToken = op.gateway.a2a.encodePageToken(a2aPageCursor{last.updatedAt, last.id}, args)
		tasks = tasks[:pageSize]
	}
	for _, task := range tasks {
		view, err := op.a2aTaskView(project, task, p.IncludeArtifacts)
		if err != nil {
			return reply{}, err
		}
		page.Tasks = append(page.Tasks, view)
	}
	return respond(200, page), nil
}

func a2aStatusFilter(state string) ([]string, error) {
	switch state {
	case "", "TASK_STATE_UNSPECIFIED":
		return nil, nil
	case "TASK_STATE_REJECTED", "TASK_STATE_AUTH_REQUIRED":
		return []string{}, nil
	}
	var statuses []string
	for internal, external := range a2aStates {
		if external == state {
			statuses = append(statuses, internal)
		}
	}
	if len(statuses) == 0 {
		return nil, invalid("Invalid task status filter")
	}
	slices.Sort(statuses)
	return statuses, nil
}

func (a *a2aAgent) encodePageToken(cursor a2aPageCursor, scopeAndFilters []any) string {
	body, _ := json.Marshal(cursor)
	return base64.RawURLEncoding.EncodeToString(append(body, a.signPageToken(body, scopeAndFilters)...))
}

func (a *a2aAgent) decodePageToken(token string, scopeAndFilters []any) (a2aPageCursor, error) {
	var cursor a2aPageCursor
	if len(token) > 512 {
		return cursor, invalid("Invalid pageToken")
	}
	data, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(data) <= sha256.Size {
		return cursor, invalid("Invalid pageToken")
	}
	body, signature := data[:len(data)-sha256.Size], data[len(data)-sha256.Size:]
	if !hmac.Equal(signature, a.signPageToken(body, scopeAndFilters)) || json.Unmarshal(body, &cursor) != nil {
		return cursor, invalid("Invalid pageToken")
	}
	return cursor, nil
}

func (a *a2aAgent) signPageToken(body []byte, scopeAndFilters []any) []byte {
	mac := hmac.New(sha256.New, a.pageKey)
	mac.Write(jsonHash(scopeAndFilters))
	mac.Write(body)
	return mac.Sum(nil)
}
