import { AdminError, json } from '../api';
import type { AdminClient, AdminScope } from '../api';
import type { AgentResourceRef } from '../agent-resources/agent-resource-config';
import { agentResourcesAPI } from '../agent-resources/agent-resources-api';
import { projectResourcePolicyAPI } from '../agent-resource-policy/api';
import { providerAPI, publicationAPI } from '../workbench/workbench-api';
import type { ProviderModelRef } from '../workbench/workbench-api';

export type Scope = Required<AdminScope>;
export const templates = {
  chat: { name: '對話', hint: '選擇可呼叫的 Agent，使用對話案例試跑。', skill: false },
  document: { name: '文件', hint: '選擇已授權的文件處理 Skill，以去識別文件驗證輸出。', skill: true },
  code: { name: '程式', hint: '選擇已授權的程式開發 Skill，以合成程式案例驗證結果。', skill: true },
  automation: { name: '自動化', hint: '請流程負責人核對宿主流程契約與執行紀錄，另做版本試跑。', skill: false },
  blank: { name: '空白', hint: '只建立專案，尚未配置模型、Agent、政策或發布。', skill: false },
};
export type Template = keyof typeof templates;
export const templateVersion = 1;
export interface Plan {
  template_key: Template;
  template_version: number;
  models: ProviderModelRef[];
  agents: { agent_id: string; revision: number }[];
  resources: AgentResourceRef[];
}
export type Setup = Omit<Plan, 'template_key' | 'template_version'> & Partial<Pick<Plan, 'template_key' | 'template_version'>> & {
  revision: number; partial: boolean; updated_by?: string;
};

export function planOf(setup: Setup, fallback: Template = 'blank'): Plan {
  const { models, agents, resources } = setup;
  return { template_key: setup.template_key ?? fallback, template_version: setup.template_version ?? templateVersion, models, agents, resources };
}

export function setupAPI(client: AdminClient, scope: Scope) {
  const path = `/workspaces/${encodeURIComponent(scope.workspace_id)}/projects/${encodeURIComponent(scope.project_id)}/setup`;
  return {
    read: (signal: AbortSignal) => client.request<Setup>(path, { signal }),
    save: (revision: number, plan: Plan) => client.request<Setup>(path, json('PUT', { expected_revision: revision, ...plan })),
  };
}

export async function createWithPlan(client: AdminClient, workspace: string, body: {
  id: string; name: string; background: string;
}, template: Template, signal: AbortSignal) {
  const scope = { workspace_id: workspace, project_id: body.id };
  const project = await client.createProject(workspace, body).catch(async error => {
    if (error instanceof AdminError && error.status >= 400 && error.status < 500 && error.status !== 409) throw error;
    // A matching ID after a lost POST does not prove ownership. Never PUT against it.
    try {
      await client.project(workspace, body.id, signal);
    } catch (lookup) {
      if (lookup instanceof AdminError && lookup.status === 404 && !(error instanceof AdminError && error.status === 409)) {
        return 'retry' as const;
      }
    }
    return 'uncertain' as const;
  });
  if (typeof project === 'string') return project;
  if (project.workspace_id !== workspace || project.id !== body.id) return 'uncertain' as const;
  if (signal.aborted || template === 'blank') return 'created' as const;
  try {
    await setupAPI(client, scope).save(0, { template_key: template, template_version: templateVersion, models: [], agents: [], resources: [] });
    return 'created' as const;
  } catch {
    return 'resume' as const;
  }
}

export interface ResourceChoice extends AgentResourceRef { name: string; kind: 'skill' | 'harness'; source: string }

async function catalog(client: AdminClient, scope: Scope, signal: AbortSignal, platform: boolean) {
  const result: ResourceChoice[] = [];
  let cursor: string | undefined;
  const library = agentResourcesAPI(client.request, scope);
  const policy = projectResourcePolicyAPI(client.request, scope);
  do {
    if (platform) {
      const page = await policy.list({ cursor }, signal);
      if (page.workspace_id !== scope.workspace_id || page.project_id !== scope.project_id) throw new AdminError(403);
      for (const item of page.resources) {
        if (item.effective_state !== 'enabled' && item.effective_state !== 'conditional') continue;
        for (const revision of item.eligible_revisions ?? [item.resource_revision]) {
          if (revision && revision > 0) result.push({ resource_id: item.resource_id, kind: item.kind, name: item.name, revision, source: '平台' });
        }
      }
      cursor = page.next_cursor;
    } else {
      const page = await library.list({ status: 'active', cursor }, signal);
      for (const item of page.resources) {
        if (item.scope === 'project' && (!item.workspace_id || item.workspace_id === scope.workspace_id) &&
          item.project_id === scope.project_id && item.latest_revision > 0) {
          result.push({ resource_id: item.resource_id, kind: item.kind, name: item.name, revision: item.latest_revision, source: '專案' });
        }
      }
      cursor = page.next_cursor;
    }
  } while (cursor && !signal.aborted);
  return result;
}

export async function readSetup(client: AdminClient, scope: Scope, signal: AbortSignal, canConfigure: boolean, canPublish: boolean) {
  const { workspace_id, project_id } = scope;
  const target = { ...scope, agent_id: '' };
  const api = publicationAPI(client.request);
  const [setup, models, assignments, local, platform, versions, drafts] = await Promise.all([
    setupAPI(client, scope).read(signal),
    canConfigure ? providerAPI(client.request).eligibleModels(workspace_id, signal).catch(() => undefined) : undefined,
    canConfigure ? client.workspaceAgents(workspace_id, project_id, signal)
      .then(rows => rows.filter(a => a.workspace_id === workspace_id && a.project_id === project_id)).catch(() => undefined) : undefined,
    catalog(client, scope, signal, false).catch(() => undefined),
    canConfigure ? catalog(client, scope, signal, true).catch(() => undefined) : undefined,
    api.versions(target, signal, { limit: 1 }).catch(() => undefined),
    canPublish ? api.drafts(target, signal).catch(() => undefined) : undefined,
  ]);
  const release = versions?.revisions[0];
  const waiting = versions && drafts?.drafts.find(d => d.state === 'draft' && d.base_revision === (release?.revision ?? 0)
    && d.preflight?.approval_required && !d.preflight.blocked && d.preflight.draft_version === d.draft_version &&
    d.preflight.base_revision === d.base_revision);
  const comparable = versions?.next_before_revision || drafts?.drafts.some(d => d.state !== 'published' && d.settings);
  return { setup, models, assignments, comparable: Boolean(comparable), resources: [...local ?? [], ...platform ?? []], limited: !local || !platform,
    release, known: Boolean(versions), waiting };
}

export type Snapshot = Awaited<ReturnType<typeof readSetup>>;
