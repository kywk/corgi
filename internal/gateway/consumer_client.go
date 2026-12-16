package gateway

import (
	"encoding/json"
	"regexp"
	"slices"

	"github.com/lib/pq"
)

// Only omission requests a fresh identity. Never silently allocate one for
// a malformed reference (including null).
type clientReference string

var clientReferencePattern = regexp.MustCompile(`^ac_[A-Za-z0-9_-]{1,125}$`)

func (id *clientReference) UnmarshalJSON(raw []byte) error {
	var s string
	if json.Unmarshal(raw, &s) != nil || !clientReferencePattern.MatchString(s) || *id != "" {
		return invalid("Invalid accessClient")
	}
	*id = clientReference(s)
	return nil
}

func (op *operation) createCredentialClient(w, name string, grants []keyGrant) (string, error) {
	id, err := randomID("ac_")
	if err != nil {
		return "", err
	}
	if _, err = op.exec(`INSERT INTO gateway_access_clients(workspace_id,id,name,enabled,created_at)
 VALUES($1,$2,$3,true,$4)`, w, id, name, op.now); err != nil {
		return "", err
	}
	for _, g := range grants {
		if _, err = op.exec(`INSERT INTO gateway_access_client_projects(workspace_id,access_client_id,project_id,enabled,actions,targets,created_at)
 VALUES($1,$2,$3,$4,$5,$6,$7)`, w, id, g.ProjectID, g.Enabled, pq.Array(g.Actions), pq.Array(g.Targets), op.now); err != nil {
			return "", err
		}
	}
	return id, nil
}

// Attaching a credential gives access to shared registration state. Require
// authority over the whole Client, even for a single-project credential.
func (op *operation) checkCredentialClient(action, w, id string, grants []keyGrant) error {
	if err := op.authorizeScope(action, w, ""); err != nil {
		return err
	}
	rows, err := op.rows(`SELECT cp.project_id,cp.enabled,cp.actions,cp.targets
 FROM gateway_access_clients ac JOIN gateway_access_client_projects cp
 ON (ac.workspace_id,ac.id)=(cp.workspace_id,cp.access_client_id)
 WHERE ac.workspace_id=$1 AND ac.id=$2 AND ac.enabled AND NOT ac.subproject_local ORDER BY cp.project_id FOR SHARE`, w, id)
	if err != nil {
		return err
	}
	ceilings, err := collect(rows, func(row scanner) (keyGrant, error) {
		var g keyGrant
		err := row.Scan(&g.ProjectID, &g.Enabled, pq.Array(&g.Actions), pq.Array(&g.Targets))
		return g, err
	})
	if err != nil {
		return err
	}
	if len(ceilings) == 0 || !op.coversGrants(action, w, ceilings) {
		return errNotFound
	}
	byProject := make(map[string]keyGrant, len(ceilings))
	for _, g := range ceilings {
		byProject[g.ProjectID] = g
	}
	for _, g := range grants {
		ceiling, ok := byProject[g.ProjectID]
		if !ok || g.Enabled && !ceiling.Enabled {
			return errNotFound
		}
		if !subset(g.Actions, ceiling.Actions) || !slices.Contains(ceiling.Targets, "*") && !subset(g.Targets, ceiling.Targets) {
			return errForbidden
		}
	}
	return nil
}
