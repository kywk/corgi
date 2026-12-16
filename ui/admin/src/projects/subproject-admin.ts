import { AdminError, json, type AdminRequest } from '../api';
import { validateBatch, type Batch } from './subproject-batch';
import type { BatchActions } from './subproject-batch-dialog';
import type { Grant, Impact, Management } from './subproject-management';
import { readSubprojects, type ParentScope, type Subproject } from './subproject-policy';

export function subprojectAdmin(request: AdminRequest, scope: ParentScope): Management & BatchActions {
  const workspace = '/workspaces/' + encodeURIComponent(scope.workspace_id);
  const project = (id: string) => workspace + '/projects/' + encodeURIComponent(id);
  function check(child: Subproject, grant?: Grant) {
    if (child.workspaceId !== scope.workspace_id || child.parentProjectId !== scope.project_id ||
      (grant && (grant.projectId !== child.id || grant.sourceWorkspaceId !== scope.workspace_id))) throw new AdminError(404);
  }
  return {
    async impact(accessClient, signal) {
      const path = project(scope.project_id) + '/subproject-access/impact?' + new URLSearchParams({ accessClient });
      return (await request<{ results: Impact[] }>(path, { signal })).results;
    },
    async grants(child, signal) {
      check(child);
      const { grants } = await request<{ grants: Grant[] }>(project(child.id) + '/subproject-access', { signal });
      grants.forEach(grant => check(child, grant));
      return grants;
    },
    async save(child, edit, grant) {
      check(child, grant);
      const { sourceWorkspaceId, accessClient, independent, denied, rename, archive, reason } = edit;
      if (sourceWorkspaceId !== scope.workspace_id || (grant && grant.accessClient !== accessClient)) throw new AdminError(404);
      const flags = { independent, denied, rename, archive, reason };
      const path = project(child.id) + '/subproject-access';
      const saved = grant
        ? await request<Grant>(path + '/' + encodeURIComponent(grant.grantId), json('PATCH', { ...flags, revision: grant.revision }))
        : await request<Grant>(path, json('POST', { ...flags, sourceWorkspaceId, accessClient, revision: child.revision }));
      check(child, saved);
      if (saved.accessClient !== accessClient || (grant && grant.grantId !== saved.grantId)) throw new AdminError(404);
    },
    async update(child, change) {
      check(child);
      const archive = 'reason' in change;
      const path = project(child.id) + '/subproject' + (archive ? '/archive' : '');
      const saved = await request<Pick<Subproject, 'id' | 'parentProjectId'>>(path,
        json(archive ? 'POST' : 'PATCH', { ...change, revision: child.revision }));
      if (saved.id !== child.id || saved.parentProjectId !== scope.project_id) throw new AdminError(404);
    },
    async send(items, batchId, signal) {
      if (!items.length || items.length > 100 || new Set(items.map(item => item.projectId)).size !== items.length ||
        items.some(item => batchId ? !item.previewHash || !item.bindings.length : !!item.previewHash)) throw new AdminError(400);
      const path = workspace + '/subproject-bindings/' + (batchId ? 'apply' : 'preview');
      const response = await request<Batch>(path, { ...json('POST', { items, batchId }), signal });
      return validateBatch(items, response, batchId);
    },
    async latest() {
      return (await readSubprojects(request, scope, new AbortController().signal)).subprojects;
    },
  };
}
