package gateway

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"

	"github.com/whippet/corgi/internal/protocol"
)

// Only the exact registered endpoints set this marker. A requirements prefix
// alone must never authorize a new transport on a projected identity.
type childTaskRoute struct{}

const childTaskPath = "/v1/projects/{project}/requirements/{name}/tasks/{taskId}"

var (
	errChildTaskMissing = &apiError{404, "task_not_found", "Task not found"}
	errChildTaskDenied  = &apiError{403, "task_action_denied", "Task action denied"}
	errChildTaskProject = &apiError{403, "project_inaccessible", "Project inaccessible"}
	errChildTaskMoved   = &apiError{409, "task_project_transferred", "Task belongs to a previous ownership interval"}
	errChildTaskChanged = &apiError{409, "task_binding_changed", "Task binding changed"}
)

func (g *Gateway) childTaskRoutes() {
	g.mux.HandleFunc("GET "+childTaskPath, g.childTaskHandler("read", "", nil))
	g.mux.HandleFunc("POST "+childTaskPath+"/tool-results", g.childTaskHandler("resume", "task.resume", (*operation).submitChildToolResult))
	g.mux.HandleFunc("GET "+childTaskPath+"/resources", g.childTaskHandler("read", "", (*operation).childResources))
	g.mux.HandleFunc("POST "+childTaskPath+"/receipt:verify", g.childTaskHandler("read", "", (*operation).verifyChildReceipt))
	g.mux.HandleFunc("POST "+childTaskPath, g.childTaskHandler("cancel", "task.cancel", nil))
}

// Ordinary projects resolve the accepted requirement, never a current default
// or a publication that happens to share the requirement name.
func (op *operation) projectRequirementTask(name, id, action string) (protocol.Task, error) {
	var t protocol.Task
	a := op.actor
	// Existing tasks remain accessible through suspension, but only with
	// the canonical project ID and a consumer key, as for native sends.
	if a.keyID == "" {
		return t, errUnauthenticated
	}
	if op.request.PathValue("project") != a.ProjectID || !consumerProjectID.MatchString(a.ProjectID) {
		return t, errChildTaskProject
	}
	if !a.hasConsumerAction(action) {
		return t, errChildTaskDenied
	}
	err := op.row(`SELECT `+protocolTaskColumns+protocolTaskFrom+`
 AND t.id=$6 AND EXISTS (
 SELECT 1 FROM gateway_task_binding_pins pin
 JOIN gateway_agent_bindings b ON (b.workspace_id,b.project_id,b.access_client_id,b.id)=
 (pin.workspace_id,pin.project_id,pin.access_client_id,pin.binding_id)
 JOIN gateway_agent_requirements r ON (r.workspace_id,r.project_id,r.access_client_id,r.id)=
 (b.workspace_id,b.project_id,b.access_client_id,b.requirement_id)
 WHERE (pin.workspace_id,pin.project_id,pin.task_id,pin.consumer_id,pin.principal_id)=
 (t.workspace_id,t.project_id,t.id,t.consumer_id,t.principal_id)
 AND pin.access_client_id=$7 AND r.name=$8) FOR UPDATE OF t`,
		append(protocolArgs(a, ""), id, a.executionClient(), name)...).Scan(taskFields(&t)...)
	if err == sql.ErrNoRows || err == nil && !a.allows(action, t.Alias) {
		return protocol.Task{}, errChildTaskMissing
	}
	return t, err
}

// Use the task's source lineage and original principal before checking for a
// transfer. A caller from another project must not see a conflict for this ID.
func (op *operation) childTask(name, id, action string) (protocol.Task, error) {
	var t protocol.Task
	a := op.actor
	if a.parentProjectID == "" {
		return t, errChildTaskProject
	}
	if !a.hasConsumerAction(action) {
		return t, errChildTaskDenied
	}
	from, args := a.taskQuery("", "read")
	var epoch int64
	err := op.row("SELECT "+protocolTaskColumns+",t.subproject_epoch"+from+" AND t.id=$6 FOR UPDATE OF t", append(args, id)...).Scan(append(taskFields(&t), &epoch)...)
	if err == sql.ErrNoRows || err == nil && !a.allows(action, t.Alias) {
		return t, errChildTaskMissing
	}
	if err != nil {
		return t, err
	}
	var pin reviewPin
	var inherited string
	err = op.row(`SELECT b.binding_id,b.binding_revision,b.inherited_id
 FROM gateway_task_binding_pins pin
 JOIN gateway_subproject_bindings b ON (b.workspace_id,b.project_id,b.local_access_client_id,b.binding_id,b.binding_revision)=
 (pin.workspace_id,pin.project_id,pin.access_client_id,pin.binding_id,pin.binding_revision)
 JOIN gateway_agent_requirements r ON (r.workspace_id,r.project_id,r.access_client_id,r.id)=
 (b.parent_workspace_id,b.parent_project_id,b.access_client_id,b.requirement_id)
 WHERE pin.task_id=$1 AND b.project_id=$2 AND b.epoch=$3 AND b.access_client_id=$4 AND r.name=$5`,
		id, a.ProjectID, epoch, a.accessClientID, name).Scan(&pin.ID, &pin.Revision, &inherited)
	if err == sql.ErrNoRows {
		return t, errChildTaskMissing
	}
	if err != nil {
		return t, err
	}
	if epoch != a.subprojectEpoch {
		return t, errChildTaskMoved
	}
	items, err := op.subprojectBindings(a.WorkspaceID, a.ProjectID, a.accessClientID, a.consumerTargets)
	if err != nil {
		return t, err
	}
	for _, b := range items {
		if b.Name == name && b.RequirementID == inherited && b.LocalClient == a.localAccessClientID && b.Pin == pin && b.Alias == t.Alias {
			return t, nil
		}
	}
	return t, errChildTaskChanged
}

func (g *Gateway) childTaskHandler(action, audit string, operationFn func(*operation, string) (crObject, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r = r.WithContext(context.WithValue(r.Context(), childTaskRoute{}, action))
		var task protocol.Task
		var extra crObject
		out, err := g.execute(r, gateConsumer, audit, func(op *operation) (reply, error) {
			name, id := r.PathValue("name"), r.PathValue("taskId")
			if action == "cancel" {
				var ok bool
				id, ok = strings.CutSuffix(id, ":cancel")
				if !ok {
					return reply{}, errChildTaskMissing
				}
				if e := decode(r, &struct{}{}, false); e != nil {
					return reply{}, e
				}
			}
			if !validID(id) || !nativeName.MatchString(name) || r.URL.RawQuery != "" || r.Method == http.MethodHead {
				return reply{}, invalid("Invalid task request")
			}
			var e error
			if op.actor.parentProjectID == "" && operationFn == nil {
				task, e = op.projectRequirementTask(name, id, action)
			} else {
				task, e = op.childTask(name, id, action)
			}
			if e != nil {
				return reply{}, e
			}
			if operationFn != nil {
				body, e := operationFn(op, id)
				return respond(200, body), e
			}
			if action == "cancel" && !task.Terminal() && task.Status != "cancelling" {
				if e = op.cancelPublished(task.Alias, id); e != nil {
					return reply{}, e
				}
				task, e = op.protocolTask(task.Alias, id, action)
				if e != nil {
					return reply{}, e
				}
			}
			if !op.actor.allows("read", task.Alias) {
				return respond(200, nativeTask(task)), nil
			}
			extra, e = op.nativeExtras(task)
			return reply{}, e
		})
		if errors.Is(err, errProjectInaccessible) {
			err = errChildTaskProject
		}
		if err != nil || out.body != nil {
			routeHandler(func(*http.Request) (reply, error) { return out, err })(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		g.writeNativeTask(w, r, task, extra, false)
	}
}

// Only completed child executions with current read access can carry proof.
func (op *operation) nativeExtras(t protocol.Task) (crObject, error) {
	if t.Status == "waiting_input" {
		call, err := op.nativeToolCall(t)
		if err != nil || call == nil {
			return nil, err
		}
		return crObject{"toolCall": call}, nil
	}
	if t.Status != "succeeded" || op.actor.parentProjectID == "" || !op.actor.allows("read", t.Alias) {
		return nil, nil
	}
	receipt, err := op.childReceipt(t.ID)
	if err != nil || receipt == nil {
		return nil, err
	}
	return crObject{"executionReceipt": receipt}, nil
}
