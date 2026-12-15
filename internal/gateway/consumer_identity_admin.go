package gateway

import (
	"database/sql"
	"slices"
	"strings"

	"github.com/lib/pq"
)

type consumerGrant struct {
	AccessClient clientReference `json:"accessClient,omitempty"`
	Enabled      bool            `json:"enabled"`
	Actions      []string        `json:"actions"`
	Targets      []string        `json:"targets"`
	Issuer       string          `json:"issuer,omitempty"`
	ClientID     string          `json:"client_id,omitempty"`
}

type consumerView struct {
	ID string `json:"consumer_id"`
	consumerGrant
}

const consumerSelect = `SELECT c.id,c.access_client_id,c.enabled AND COALESCE(o.enabled,true),c.actions,c.targets,
 COALESCE(o.issuer,''),COALESCE(o.client_id,'')
 FROM gateway_consumers c LEFT JOIN gateway_oauth_clients o ON
 (c.workspace_id,c.project_id,c.id)=(o.workspace_id,o.project_id,o.consumer_id)
 WHERE c.lineage_id IS NULL AND c.workspace_id=$1 AND c.project_id=$2`

func scanConsumer(row scanner) (consumerView, error) {
	var c consumerView
	err := row.Scan(&c.ID, &c.AccessClient, &c.Enabled, pq.Array(&c.Actions), pq.Array(&c.Targets), &c.Issuer, &c.ClientID)
	return c, err
}

func getConsumers(op *operation) (reply, error) {
	p, err := op.pathProject(workbenchKeyIssue)
	if err != nil {
		return reply{}, err
	}
	if id := op.request.PathValue("consumer_id"); id != "" {
		c, err := scanConsumer(op.row(consumerSelect+" AND c.id=$3", p.WorkspaceID, p.ID, id))
		return respond(200, c), missing(err)
	}
	rows, err := op.rows(consumerSelect+" ORDER BY c.id", p.WorkspaceID, p.ID)
	if err != nil {
		return reply{}, err
	}
	items, err := collect(rows, scanConsumer)
	return respond(200, map[string][]consumerView{"consumers": items}), err
}

func (g *consumerGrant) validate() error {
	if g.Actions == nil || g.Targets == nil || g.Enabled && len(g.Actions) == 0 {
		return invalid("Specify actions and targets for the consumer")
	}
	for _, a := range g.Actions {
		if g.Enabled && len(g.Targets) == 0 && !registrationAction(a) {
			return invalid("Only registration actions allow empty targets")
		}
		if !consumerAction(a) {
			return invalid("Invalid consumer action")
		}
	}
	for _, target := range g.Targets {
		if !consumerAlias.MatchString(target) && !(target == "*" && len(g.Targets) == 1) {
			return invalid("Expected publication aliases or a single wildcard")
		}
	}
	if (g.Issuer == "") != (g.ClientID == "") || (g.ClientID != "" && (!validLabel(g.ClientID, 512) || strings.TrimSpace(g.ClientID) != g.ClientID)) {
		return invalid("Specify both issuer and client_id for OAuth")
	}
	slices.Sort(g.Actions)
	g.Actions = slices.Compact(g.Actions)
	slices.Sort(g.Targets)
	g.Targets = slices.Compact(g.Targets)
	return nil
}

func putConsumer(op *operation) (reply, error) {
	if !op.namedReleaseActor() {
		return reply{}, errForbidden
	}
	p, err := op.pathProject(workbenchKeyIssue)
	if err != nil {
		return reply{}, err
	}
	if err := p.checkWritable(); err != nil {
		return reply{}, err
	}
	id := op.request.PathValue("consumer_id")
	if !validID(id) {
		return reply{}, invalid("Invalid consumer_id")
	}
	var grant consumerGrant
	if err := decode(op.request, &grant, false); err != nil {
		return reply{}, err
	}
	if err := grant.validate(); err != nil {
		return reply{}, err
	}
	grants := []keyGrant{{ProjectID: p.ID, Enabled: grant.Enabled, Actions: grant.Actions, Targets: grant.Targets}}
	op.event.TargetActorID = id
	// A key family is created only by key issuance. Never attach an OAuth
	// credential to it, or let a new client inherit another principal's history.
	existing, err := scanConsumer(op.row(consumerSelect+" AND c.id=$3 FOR UPDATE OF c", p.WorkspaceID, p.ID, id))
	switch err {
	case nil:
		if existing.Issuer != grant.Issuer || existing.ClientID != grant.ClientID || grant.AccessClient != "" && grant.AccessClient != existing.AccessClient {
			return reply{}, errConflict
		}
		grant.AccessClient = existing.AccessClient
		// A pure disable must remain possible after a ceiling is reduced.
		if grant.Enabled || !subset(grant.Actions, existing.Actions) || !subset(grant.Targets, existing.Targets) {
			if err := op.checkCredentialClient(workbenchKeyIssue, p.WorkspaceID, string(grant.AccessClient), grants); err != nil {
				return reply{}, err
			}
		}
	case sql.ErrNoRows:
		if grant.Issuer == "" {
			return reply{}, errNotFound
		}
		if op.gateway.oauth == nil || grant.Issuer != op.gateway.oauth.issuer {
			return reply{}, invalid("Unknown OAuth issuer")
		}
		if grant.AccessClient == "" {
			client, err := op.createCredentialClient(p.WorkspaceID, id, grants)
			if err != nil {
				return reply{}, err
			}
			grant.AccessClient = clientReference(client)
		} else if err := op.checkCredentialClient(workbenchKeyIssue, p.WorkspaceID, string(grant.AccessClient), grants); err != nil {
			return reply{}, err
		}
		var inserted string
		err = op.row(`INSERT INTO gateway_consumers(id,workspace_id,project_id,created_at,access_client_id)
  VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING RETURNING id`, id, p.WorkspaceID, p.ID, op.now, grant.AccessClient).Scan(&inserted)
		if err == sql.ErrNoRows {
			return reply{}, errConflict
		}
		if err != nil {
			return reply{}, err
		}
	default:
		return reply{}, err
	}
	if grant.Issuer != "" {
		var bound string
		err = op.row(`INSERT INTO gateway_oauth_clients AS o(issuer,client_id,workspace_id,project_id,consumer_id,enabled)
  VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(issuer,client_id) DO UPDATE SET enabled=excluded.enabled
  WHERE o.workspace_id=$3 AND o.project_id=$4 AND o.consumer_id=$5 RETURNING consumer_id`,
			grant.Issuer, grant.ClientID, p.WorkspaceID, p.ID, id, grant.Enabled).Scan(&bound)
		if err == sql.ErrNoRows {
			return reply{}, errConflict
		}
		if err != nil {
			return reply{}, err
		}
	}
	_, err = op.exec(`UPDATE gateway_consumers SET enabled=$4,actions=$5,targets=$6
 WHERE lineage_id IS NULL AND workspace_id=$1 AND project_id=$2 AND id=$3`, p.WorkspaceID, p.ID, id, grant.Enabled, pq.Array(grant.Actions), pq.Array(grant.Targets))
	return respond(200, consumerView{id, grant}), err
}
