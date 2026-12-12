import { useEffect, useLayoutEffect, useState } from 'react';
import { AdminError, adminResources, readAgentConfig } from '../api';
import type { AdminConnection, AdminRequest } from '../api';
import { workflowReview } from './workflow-review';
import { evaluationAPI } from './evaluation-api';
import type { AuditResults, CostReport, EnterpriseResources, ProjectOption, ReleaseInbox, ScopeWorkspace, TaskAgentConfiguration, TaskDiagnostics, WorkflowRunView } from './model';
import type { OverviewReport } from './overview-model';
import { releaseEnabled, releaseGovernance } from './release-api';

function scopedRequest(request: AdminRequest, scopeSignal: () => AbortSignal): AdminRequest {
  return async (path, options, read) => {
    const scope = scopeSignal();
    scope.throwIfAborted();
    const signal = options?.signal;
    if (!signal) return request(path, { ...options, signal: scope }, read);
    if (typeof AbortSignal.any === 'function') {
      return request(path, { ...options, signal: AbortSignal.any([scope, signal]) }, read);
    }

    const combined = new AbortController();
    const abort = () => combined.abort();
    signal.throwIfAborted();
    scope.addEventListener('abort', abort, { once: true });
    signal.addEventListener('abort', abort, { once: true });
    try {
      return await request(path, { ...options, signal: combined.signal }, read);
    } finally {
      scope.removeEventListener('abort', abort);
      signal.removeEventListener('abort', abort);
    }
  };
}

export function useScopedClient(connection: Pick<AdminConnection, 'request'>) {
  const [scope] = useState(() => {
    const lifetime = { controller: new AbortController() };
    const request = scopedRequest(connection.request, () => lifetime.controller.signal);
    return { lifetime, client: adminResources(request), request };
  });
  useLayoutEffect(() => {
    scope.lifetime.controller = new AbortController();
    return () => scope.lifetime.controller.abort();
  }, [scope]);
  return scope;
}

export function gatewayEnterprise(client: ReturnType<typeof adminResources>, request: AdminRequest): EnterpriseResources {
  return {
    workspaces: async signal => (await request<{ workspaces: ScopeWorkspace[] }>(
      '/workspaces?view=menu', { signal })).workspaces,
    projects: async (workspace, signal) => (await request<{ projects: ProjectOption[] }>(
      `/workspaces/${encodeURIComponent(workspace)}/projects?view=menu`, { signal })).projects,
    tasks: client.tasks,
    task: client.task,
    companyAgents: client.companyAgents,
    companyAgent: client.companyAgent,
    workspaceAgents: client.workspaceAgents,
    releaseInbox: (query, signal) => request<ReleaseInbox>(`/release-inbox?${parameters({ ...query })}`, { signal }),
    governance: releaseGovernance(request),
    evaluation: evaluationAPI(request),
    releaseEnabled: (scope, signal) => releaseEnabled(request, scope, signal),
    diagnostics: (id, scope, cursor, signal) => request<TaskDiagnostics>(
      `/tasks/${encodeURIComponent(id)}/diagnostics?${parameters({ ...scope, cursor, limit: '50' })}`, { signal }),
    taskAgentConfiguration: (id, scope, signal) => request<TaskAgentConfiguration>(
      `/tasks/${encodeURIComponent(id)}/agent-configuration?${parameters({ ...scope })}`, { signal }, readAgentConfig),
    costs: (filters, signal) => request<CostReport>(`/costs?${parameters({ ...filters })}`, { signal }),
    overview: (filters, signal) => request<OverviewReport>(`/statistics?${parameters({ ...filters })}`, { signal }),
    workflows: {
      ...workflowReview(request),
      list: (scope, signal, options) => request<{ runs: WorkflowRunView[]; next_cursor?: string }>(
        `/workflow-runs?${parameters({ ...scope, cursor: options?.cursor, task_id: options?.taskId })}`, { signal }),
      detail: (id, scope, signal) => request<WorkflowRunView>(
        `/workflow-runs/${encodeURIComponent(id)}?${parameters({ ...scope })}`, { signal }),
    },
    audit: ({ query, reason, task, attempt, limit, ...filters }, signal) => request<AuditResults>(
      `/audit/events?${parameters({ ...filters, q: query, reason_code: reason, task_id: task, attempt_id: attempt, limit: String(limit) })}`, { signal }),
  };
}

function parameters(values: Record<string, string | undefined>) {
  return new URLSearchParams(Object.entries(values).filter((entry): entry is [string, string] =>
    Boolean(entry[1]) || entry[0] === 'agent_id' && entry[1] === ''));
}

export function useAccessRecovery(failure: unknown, onAccessLost?: () => void) {
  const denied = failure instanceof AdminError && (failure.status === 403 || failure.status === 404);
  useEffect(() => { if (denied) onAccessLost?.(); }, [denied, onAccessLost]);
  return denied;
}
