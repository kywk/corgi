package gateway

import (
	"encoding/base64"
	"net/url"
	"regexp"
)

func (g *Gateway) consumerAvailabilityRoutes() {
	g.registrationAdminRoutes()
	g.route("POST /v1/handshake", gateConsumer, "", consumerHandshake)
	const p = "/v1/projects/{project}"
	g.route("POST "+p+"/registrations", gateConsumer, "registration.submit", consumerRegister)
	g.route("GET "+p+"/registrations/{registrationId}", gateConsumer, "", consumerRegistration)
	g.route("GET "+p+"/bindings", gateConsumer, "", consumerBindings)
	g.route("POST "+p+"/retirements", gateConsumer, "registration.retire", consumerRetire)
	g.route("GET /v1/projects", gateConsumer, "", consumerProjects)
	g.route("GET /v1/projects/{project}", gateConsumer, "", consumerProjectSummary)
	g.route("GET "+p+"/availability", gateConsumer, "", consumerAvailability)
	g.route("POST "+p+"/availability/query", gateConsumer, "", consumerAvailability)
}

type consumerProject struct {
	ID              string  `json:"id"`
	Slug            *string `json:"slug"`
	Name            string  `json:"name"`
	ParentProjectID *string `json:"parentProjectId"`
}

const grantedProjects = ` FROM gateway_consumers c ` + activeClientJoin + `
 JOIN gateway_projects p ON (p.workspace_id,p.id)=(c.workspace_id,c.project_id)
 WHERE c.workspace_id=$1 AND c.lineage_id=$2 AND c.enabled AND p.status<>'archived'
 AND NOT p.is_subproject
 AND cardinality(` + effectiveActions + `)>0`

var consumerProjectID = regexp.MustCompile(`^prj_[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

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
	if a := op.actor; a.parentProjectID != "" {
		if !a.hasConsumerAction("discover") {
			return reply{}, errRegistrationDenied
		}
		p.ID, p.ParentProjectID = a.ProjectID, &a.parentProjectID
		err := op.row("SELECT name,slug FROM gateway_projects WHERE workspace_id=$1 AND id=$2 AND is_subproject", a.WorkspaceID, a.ProjectID).Scan(&p.Name, &p.Slug)
		if err != nil {
			return reply{}, missing(err)
		}
		return respond(200, p), nil
	}
	err := op.row("SELECT p.id,p.slug,p.name"+grantedProjects+" AND p.id=$3", op.actor.WorkspaceID, op.actor.keyLineageID, op.actor.ProjectID).Scan(&p.ID, &p.Slug, &p.Name)
	if err != nil {
		return reply{}, missing(err)
	}
	return respond(200, p), nil
}
