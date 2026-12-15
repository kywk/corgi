package gateway

import "database/sql"

type namespacePermission string

const (
	namespaceManage    namespacePermission = "manage"
	namespaceSubmit    namespacePermission = "submit"
	namespaceReference namespacePermission = "reference"
)

// The caller must resolve the current credential in this transaction. A
// namespace grant cannot substitute for the action needed by the item.
// Even a manager needs an explicit grant to submit or reference content.
func (op *operation) authorizeNamespace(name, action string, permission namespacePermission) error {
	a := op.actor
	if !registrationAction(action) || !a.hasConsumerAction(action) || a.accessClientID == "" ||
		(permission == namespaceSubmit && action == "requestAgent") {
		return errForbidden
	}
	var manage, submit, reference bool
	err := op.row(`SELECT n.can_manage,n.can_submit,n.can_reference
 FROM gateway_namespace_grants n
 JOIN gateway_projects p ON (p.workspace_id,p.id)=(n.workspace_id,n.project_id) AND p.status='active'
 WHERE n.workspace_id=$1 AND n.project_id=$2 AND n.access_client_id=$3 AND n.namespace=$4 FOR SHARE`,
		a.WorkspaceID, a.ProjectID, a.accessClientID, name).Scan(&manage, &submit, &reference)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	switch permission {
	case namespaceManage:
		if manage {
			return nil
		}
	case namespaceSubmit:
		if submit {
			return nil
		}
	case namespaceReference:
		if reference {
			return nil
		}
	}
	return errNotFound
}
