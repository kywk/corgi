import { useCallback, useContext } from 'react';
import { AdminError } from '../api';
import type { AdminRequest, AdminScope } from '../api';
import { DateTime, ReadFeedback, useAdminRead } from '../components';
import type { TaskDiagnostics } from '../enterprise/model';
import { taskReasons, taskStatusLabels } from '../operations';
import { scopedHref } from '../routes';
import { Rudy } from './rudy-context';
import type { Diagnosis, RudyQuery } from './rudy-model-diagnosis';

export const blockers: Record<string, [string, string]> = {
  provider_disabled: ['平台已停用 Provider', '請由平台管理者確認 Provider 的啟用設定。'],
  provider_unavailable: ['Provider 目前未就緒', '請由平台管理者檢查上游連線、憑證狀態與最近一次同步。'],
  model_disabled: ['平台已停用模型', '請由平台管理者確認模型的啟用設定。'],
  model_not_in_catalog: ['最近成功清冊未包含此模型', '請由平台管理者確認上游清冊與模型識別碼。'],
  workspace_grant_missing: ['目前 Workspace 尚未取得此 Provider 的使用權', '請由具備此 Workspace 授權管理權限的 AI 管理者確認。'],
  workspace_grant_revoked: ['目前 Workspace 的 Provider 使用權已撤回', '請由具備此 Workspace 授權管理權限的 AI 管理者確認。'],
  workspace_unavailable: ['Workspace 已停用', '請交由平台管理者確認工作區狀態。'],
  project_unavailable: ['Project 未啟用', '請交由 Workspace 管理者核對專案狀態。'],
  project_model_policy_denied: ['Project 政策未允許此模型', '請由 Workspace 管理者核對允許的模型清單。'],
  model_ineligible: ['Gateway 判定此模型目前不可用', '請由平台管理者核對目前的模型資格。'],
};

export function matchesDiagnosis(scope: AdminScope, data: Diagnosis) {
  // A Workspace-wide task lookup resolves its actual Project at the Gateway.
  return Boolean(scope.workspace_id && data.scope.workspace_id === scope.workspace_id &&
    (data.scope.project_id === scope.project_id || (!scope.project_id && data.task && data.scope.project_id)));
}

export async function readDiagnosis(request: AdminRequest, workspace: string, project: string | undefined,
  query: RudyQuery, signal: AbortSignal) {
  const params = new URLSearchParams();
  if (project) params.set('project_id', project);
  for (const [name, value] of Object.entries(query)) if (value) params.set(name, value);
  const data = await request<Diagnosis>(`/workspaces/${encodeURIComponent(workspace)}/rudy/model-diagnosis?${params}`, { signal });
  const matches = 'task_id' in query
    ? data.task?.task_id === query.task_id && data.task.attempt_id === query.attempt_id
    : !data.task && data.model?.provider_id === query.provider_id && data.model.model_id === query.model_id;
  if (!matches || !matchesDiagnosis({ workspace_id: workspace, project_id: project }, data)) throw new AdminError(404, 'not_found');
  return data;
}

export async function readTaskEvidence(request: AdminRequest, workspace: string, project: string | undefined,
  id: string, signal: AbortSignal) {
  const params = new URLSearchParams({ workspace_id: workspace, limit: '1' });
  if (project) params.set('project_id', project);
  const { task, queue } = await request<TaskDiagnostics>(`/tasks/${encodeURIComponent(id)}/diagnostics?${params}`, { signal });
  if (task.task_id !== id || task.workspace_id !== workspace || (project && task.project_id !== project)) {
    throw new AdminError(404, 'not_found');
  }
  return { id, workspace, project: task.project_id, status: task.status, reason: queue?.reason_code || task.reason_code,
    time: queue?.reason_code ? queue.observed_at ?? task.updated_at : task.updated_at };
}

export function DiagnosisLinks({ diagnosis }: { diagnosis: Diagnosis }) {
  const providers = useContext(Rudy)?.links.some(link => link.id === 'providers');
  const { actions, model, scope } = diagnosis;
  if (!providers || !actions.length) return null;
  return <div className="ag-actions">
    {actions.includes('workspace_provider_grants') && <a href={scopedHref('providers', scope)}>開啟 Workspace 使用權設定</a>}
    {model && actions.includes('provider_settings') && <a href={scopedHref('providers', scope, model.provider_id)}>開啟 Provider 與模型設定</a>}
  </div>;
}

export function ModelCitation({ diagnosis }: { diagnosis: Diagnosis }) {
  const { model, checked_at, status, blockers: codes } = diagnosis;
  return <>
    <p><strong>Gateway 模型資格</strong> · <DateTime value={checked_at} /></p>
    <p>{[diagnosis.scope.workspace_id, diagnosis.scope.project_id].filter(Boolean).join(' / ')}</p>
    {model && <p><code>{model.provider_id} / {model.model_id}</code> · Provider v{model.provider_version}</p>}
    {status === 'eligible' && <p>檢查時設定符合資格，實際執行結果請查任務紀錄。</p>}
    {status === 'unverified' && <p>無法確認當次模型，請核對任務的派送紀錄。</p>}
    {codes.map(code => <p key={code}><strong>{blockers[code]?.[0] ?? code}</strong> {blockers[code]?.[1]}</p>)}
    <DiagnosisLinks diagnosis={diagnosis} />
  </>;
}

export function TaskReason({ reason }: { reason?: string }) {
  if (!reason) return <p>紀錄未提供原因，請核對任務時間軸。</p>;
  return <p>{taskReasons[reason] ?? blockers[reason]?.[0] ?? '請核對任務時間軸與當時政策。'} <code>{reason}</code></p>;
}

function TaskEvidence({ request, workspace, project, id }: {
  request: AdminRequest; workspace: string; project?: string; id: string;
}) {
  const read = useCallback((signal: AbortSignal) => readTaskEvidence(request, workspace, project, id, signal),
    [request, workspace, project, id]);
  const resource = useAdminRead(read);
  const task = resource.data;
  const tasks = useContext(Rudy)?.links.some(link => link.id === 'tasks');
  return <>
    <ReadFeedback resource={resource} label="任務診斷" />
    {task && <>
      <p><strong>任務診斷 · {taskStatusLabels[task.status] ?? task.status}</strong> · <DateTime value={task.time} /></p>
      <TaskReason reason={task.reason} />
      {tasks ? <a href={scopedHref('tasks', { workspace_id: workspace, project_id: task.project }, id)}>查看任務 {id}</a> :
        <code>{id}</code>}
    </>}
  </>;
}

export function CurrentEvidence({ request, workspace, project, query }: {
  request: AdminRequest; workspace: string; project?: string; query: RudyQuery;
}) {
  const read = useCallback((signal: AbortSignal) => readDiagnosis(request, workspace, project, query, signal),
    [request, workspace, project, query]);
  const resource = useAdminRead(read);
  return <section className="rudy-chat-guide" aria-label="目前頁面診斷">
    <strong>目前頁面診斷</strong>
    {'task_id' in query && <TaskEvidence request={request} workspace={workspace} project={project} id={query.task_id} />}
    <ReadFeedback resource={resource} label="模型資格" />
    {resource.data?.task?.attempt_id && <>
      <p>指定 Attempt <code>{resource.data.task.attempt_id}</code> · {resource.data.task.status}</p>
      <TaskReason reason={resource.data.task.reason_code} />
    </>}
    {resource.data && <ModelCitation diagnosis={resource.data} />}
  </section>;
}
