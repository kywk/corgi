import { AdminError, describeAdminError, json } from '../api';
import type { AdminRequest, AdminScope } from '../api';
import { identifier, ordered } from './workflow-designer-model';
import type { Check, Definition, Graph } from './workflow-designer-model';

export type Action = 'save' | 'trial' | 'approve' | 'publish';

export function problem(error: unknown) {
  if (error instanceof AdminError) {
    if (error.status === 401) return '請重新登入，再確認變更。';
    if (error.status === 403) return '沒有權限或受政策限制，請洽 Workspace 管理者。';
    if (error.status === 404) return '找不到或無權存取。';
    if (error.code === 'model_budget_exhausted') return '模型請求超出額度，請調整流程或專案預算。';
    if (error.code === 'version_conflict') return '版本或前置條件已變更，請比對最新定義。';
  }
  return describeAdminError(error);
}

export function designerAPI(request: AdminRequest, scope: Required<AdminScope>) {
  const path = '/workspaces/' + encodeURIComponent(scope.workspace_id) +
    '/projects/' + encodeURIComponent(scope.project_id) + '/workflow-definitions';
  function url(id: string) {
    if (!identifier.test(id)) throw new AdminError(400, 'invalid_request');
    return path + '/' + encodeURIComponent(id);
  }
  function verify(def: Definition, id: string) {
    if (def.workspace_id !== scope.workspace_id || def.project_id !== scope.project_id ||
        def.definition_id !== id || !identifier.test(id)) throw new AdminError(404, 'not_found');
    return def;
  }
  async function read(id: string, version?: number) {
    const def = verify(await request<Definition>(url(id) + (version ? '/versions/' + version : '')), id);
    if (version !== undefined && def.revision !== version) throw new AdminError(409, 'version_conflict');
    const nodes = ordered(def.graph);
    if (!nodes) throw new AdminError(400, 'invalid_request');
    return { ...def, graph: { ...def.graph, nodes } };
  }
  return {
    read,
    async list(signal: AbortSignal) {
      const result = await request<{ definitions: Definition[] }>(path, { signal });
      return result.definitions.map(def => verify(def, def.definition_id).definition_id);
    },
    validate: (id: string, revision: number) => request<Check>(url(id) + '/validate', json('POST', { revision })),
    async write(action: Action, id: string, revision: number, graph: Graph) {
      const response = action === 'save'
        ? await request<Definition>(url(id), json('PUT', { expected_revision: revision, graph }))
        : await request<Definition>(url(id) + '/' + action, json('POST', { revision }));
      verify(response, id);
      const current = await read(id);
      if (current.revision !== response.revision || current.revision !== revision + Number(action === 'save') ||
          (action === 'trial' && !current.trial?.valid) || (action === 'approve' && !current.approved_by) ||
          (action === 'publish' && current.published_version !== revision))
        throw new AdminError(409, 'version_conflict');
      return current;
    },
  };
}
