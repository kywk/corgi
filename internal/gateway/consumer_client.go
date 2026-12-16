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
	return op.checkClientGrants(action, w, id, grants, false)
}

func (op *operation) checkClientGrants(action, w, id string, grants []keyGrant, rotation bool) error {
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
		if !ok {
			return errNotFound
		}
		within := subset(g.Actions, ceiling.Actions) && (slices.Contains(ceiling.Targets, "*") || subset(g.Targets, ceiling.Targets))
		if within && (!g.Enabled || ceiling.Enabled) {
			continue
		}
		// Rotation never rewrites the lineage. Only an existing independent
		// mapping may keep its original ceiling when the parent is withdrawn.
		if rotation && g.Enabled {
			var independent bool
			if err := op.row(`SELECT EXISTS(SELECT FROM gateway_subprojects s
 JOIN gateway_subproject_access a ON (a.source_workspace_id,a.project_id)=(s.parent_workspace_id,s.project_id)
 JOIN gateway_subproject_mappings m ON (m.source_workspace_id,m.access_client_id,m.project_id,m.epoch,m.workspace_id)=
 (a.source_workspace_id,a.access_client_id,a.project_id,s.epoch,s.workspace_id)
 WHERE s.parent_workspace_id=$1 AND s.workspace_id=$1 AND s.parent_project_id=$2
 AND a.access_client_id=$3 AND a.independent AND NOT a.denied FOR SHARE OF s,a,m)`, w, g.ProjectID, id).Scan(&independent); err != nil {
				return err
			}
			if independent {
				continue
			}
		}
		if g.Enabled && !ceiling.Enabled {
			return errNotFound
		}
		return errForbidden
	}
	return nil
}
