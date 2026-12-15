package gateway

import (
	"encoding/base64"
	"net/url"
	"regexp"
	"time"

	"github.com/lib/pq"
)

func (g *Gateway) consumerAvailabilityRoutes() {
	g.route("POST /v1/handshake", gateConsumer, "", consumerHandshake)
	g.route("GET /v1/projects", gateConsumer, "", consumerProjects)
	g.route("GET /v1/projects/{project}", gateConsumer, "", consumerProjectSummary)
	g.route("GET /v1/projects/{project}/availability", gateConsumer, "", consumerAvailability)
}

type consumerProject struct {
	ID              string  `json:"id"`
	Slug            *string `json:"slug"`
	Name            string  `json:"name"`
	ParentProjectID *string `json:"parentProjectId"`
}

const grantedProjects = ` FROM gateway_consumers c ` + activeClientJoin + `
 JOIN gateway_projects p ON (p.workspace_id,p.id)=(c.workspace_id,c.project_id)
 WHERE c.workspace_id=$1 AND c.lineage_id=$2 AND c.enabled AND p.status<>'archived' AND cardinality(` + effectiveActions + `)>0`

var consumerProjectID = regexp.MustCompile(`^prj_[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func consumerHandshake(op *operation) (reply, error) {
	var in struct {
		Projects []string `json:"projects"`
	}
	if err := decode(op.request, &in, false); err != nil {
		return reply{}, err
	}
	if len(in.Projects) == 0 || op.request.URL.RawQuery != "" {
		return reply{}, invalid("Expected projects")
	}
	for _, ref := range in.Projects {
		if !validProjectSlug(&ref) && !consumerProjectID.MatchString(ref) {
			return reply{}, invalid("Invalid project selector")
		}
	}
	a := op.actor
	var workspace, name string
	var expires time.Time
	err := op.row(`SELECT w.name,l.name,k.expires_at FROM gateway_keys k
 JOIN gateway_key_lineages l USING(workspace_id,lineage_id)
 JOIN gateway_workspaces w ON w.id=k.workspace_id
 WHERE k.workspace_id=$1 AND k.lineage_id=$2 AND k.id=$3`, a.WorkspaceID, a.keyLineageID, a.keyID).Scan(&workspace, &name, &expires)
	if err != nil {
		return reply{}, err
	}
	rows, err := op.rows(`SELECT p.id,p.slug,p.name,`+effectiveActions+grantedProjects+`
 AND (p.id=ANY($3::text[]) OR p.slug=ANY($3::text[]))`, a.WorkspaceID, a.keyLineageID, pq.Array(in.Projects))
	if err != nil {
		return reply{}, err
	}
	defer rows.Close()
	type grant struct {
		consumerProject
		AccessClient string         `json:"accessClient"`
		Index        int            `json:"index"`
		Permissions  map[string]any `json:"permissions"`
	}
	byRef := map[string]grant{}
	for rows.Next() {
		var item grant
		var actions []string
		if err := rows.Scan(&item.ID, &item.Slug, &item.Name, pq.Array(&actions)); err != nil {
			return reply{}, err
		}
		item.AccessClient = a.accessClientID
		item.Permissions = map[string]any{"access": true, "createSubproject": false, "actions": actions}
		byRef[item.ID] = item
		if item.Slug != nil {
			byRef[*item.Slug] = item
		}
	}
	if err := rows.Err(); err != nil {
		return reply{}, err
	}
	projects := []grant{}
	denied := []map[string]any{}
	for i, ref := range in.Projects {
		if item, ok := byRef[ref]; ok {
			item.Index = i
			projects = append(projects, item)
		} else {
			denied = append(denied, map[string]any{"index": i, "code": "project_inaccessible"})
		}
	}
	return respond(200, map[string]any{

		"workspace": map[string]string{"id": a.WorkspaceID, "name": workspace},
		"apiKey":    map[string]any{"name": name, "expiresAt": expires.UTC()},
		"projects":  projects,
		"errors":    denied,
	}), nil
}

func consumerQuery(op *operation, key string) (string, error) {
	q, err := url.ParseQuery(op.request.URL.RawQuery)
	if err != nil || len(q) > 0 && (len(q) != 1 || len(q[key]) != 1 || q.Get(key) == "") {
		return "", invalid("Invalid query")
	}
	return q.Get(key), nil
}

func consumerProjects(op *operation) (reply, error) {
	cursor, err := consumerQuery(op, "cursor")
	if err != nil {
		return reply{}, err
	}
	a := op.actor
	var revision int64
	if err := op.row("SELECT availability_revision FROM gateway_workspaces WHERE id=$1", a.WorkspaceID).Scan(&revision); err != nil {
		return reply{}, err
	}
	binding := base64.RawURLEncoding.EncodeToString(jsonHash([]any{a.WorkspaceID, a.keyLineageID, revision}))
	after := ""
	if cursor != "" {
		token, err := base64.RawURLEncoding.DecodeString(cursor)
		if err != nil {
			return reply{}, invalid("Invalid cursor")
		}
		after, err = op.gateway.openCredential("consumer-projects", binding, token)
		if err != nil {
			return reply{}, invalid("Invalid cursor")
		}
	}
	const size = 50
	rows, err := op.rows("SELECT p.id,p.slug,p.name"+grantedProjects+" AND p.id>$3 ORDER BY p.id LIMIT $4", a.WorkspaceID, a.keyLineageID, after, size+1)
	if err != nil {
		return reply{}, err
	}
	items, err := collect(rows, func(row scanner) (consumerProject, error) {
		var p consumerProject
		err := row.Scan(&p.ID, &p.Slug, &p.Name)
		return p, err
	})
	if err != nil {
		return reply{}, err
	}
	out := map[string]any{"items": items[:min(size, len(items))]}
	if len(items) > size {
		token, err := op.gateway.sealCredential("consumer-projects", binding, items[size-1].ID)
		if err != nil {
			return reply{}, err
		}
		out["next_cursor"] = base64.RawURLEncoding.EncodeToString(token)
	}
	return respond(200, out), nil
}

func consumerProjectSummary(op *operation) (reply, error) {
	if op.request.URL.RawQuery != "" {
		return reply{}, invalid("Invalid query")
	}
	var p consumerProject
	err := op.row("SELECT p.id,p.slug,p.name"+grantedProjects+" AND p.id=$3", op.actor.WorkspaceID, op.actor.keyLineageID, op.actor.ProjectID).Scan(&p.ID, &p.Slug, &p.Name)
	if err != nil {
		return reply{}, missing(err)
	}
	return respond(200, p), nil
}
