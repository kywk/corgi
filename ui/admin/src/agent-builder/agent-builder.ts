import type { AdminRequest, AdminScope, WorkspaceAgentAssignment } from '../api';
import type { EffectiveResource } from '../agent-resource-policy/api';
import { projectResourcePolicyAPI } from '../agent-resource-policy/api';
import type { ProviderModelRef, PublicationAgent, PublicationMount, PublicationSettings } from '../workbench/workbench-api';

export type Scope = Required<AdminScope>;

export function availableAssignments(scope: Scope, assignments: WorkspaceAgentAssignment[], models: ProviderModelRef[]) {
  return assignments.filter(({ workspace_id, project_id, agent_id, agent, provider_id, model_id, revision }) =>
    workspace_id === scope.workspace_id && project_id === scope.project_id && agent_id === agent.id &&
    agent.enabled && agent.provider_id === provider_id && agent.model_id === model_id &&
    (agent.revision ?? 0) > 0 && (revision ?? 0) > 0 &&
    models.some(model => model.provider_id === provider_id && model.model_id === model_id));
}

export function matchesPin(pin: PublicationAgent, assignment: WorkspaceAgentAssignment) {
  return pin.company_revision === assignment.agent.revision && pin.assignment_revision === assignment.revision;
}

export function modelLabel(item: WorkspaceAgentAssignment) {
  return `${item.agent_id} · ${item.provider_id}／${item.model_id} · 公司 v${item.agent.revision}／分配 v${item.revision}`;
}

export async function platformResources(request: AdminRequest, scope: Scope, signal: AbortSignal) {
  const api = projectResourcePolicyAPI(request, scope);
  const resources: EffectiveResource[] = [];
  let cursor: string | undefined;
  do {
    const page = await api.list({ cursor }, signal);
    if ((page.project_id && page.project_id !== scope.project_id) ||
        (page.workspace_id && page.workspace_id !== scope.workspace_id)) throw new Error('資源範圍不符');
    resources.push(...page.resources);
    cursor = page.next_cursor;
  } while (cursor);
  return resources;
}

export function restriction(item: EffectiveResource, members: WorkspaceAgentAssignment[]) {
  if (item.state === 'blocked' || item.effective_state === 'blocked') return '政策封鎖';
  if (item.selection === 'off' || item.effective_state === 'disabled') return '專案已停用';
  if (item.state === 'required') return '平台強制套用';
  if (!item.resource_revision || !['conditional', 'enabled'].includes(item.effective_state ?? '')) return '無可用版本';
  if (!members.length || members.some(member =>
    (item.agent_ids?.length && !item.agent_ids.includes(member.agent_id)) ||
    (item.capabilities?.length && !item.capabilities.includes(member.agent.capability)))) return '成員不符合政策範圍';
}

export function mountId(mount: PublicationMount) {
  return mount.ref ? mount.ref.resource_id : mount.private.manual_id.trim();
}

export function publicationIssue(settings: PublicationSettings, policies: EffectiveResource[], pinned: WorkspaceAgentAssignment[]) {
  const groups = Object.values(settings.groups);
  const direct = settings.direct_agent_ids;
  if (groups.length + direct.length > 64) return '直呼與 Group 合計最多 64 個目標。';
  const paths = [...direct, ...groups.flatMap(group => group.agent_ids)];
  if (paths.length > 128) return '直呼與 Group 成員合計最多 128 條路徑。';
  if (groups.some(group => !group.agent_ids.length || new Set(group.agent_ids).size !== group.agent_ids.length))
    return '每個 Group 至少需要一位成員，且不能重複。';
  const used = new Set(paths);
  if (used.size !== Object.keys(settings.agents).length || paths.some(id => !Object.hasOwn(settings.agents, id)))
    return '每個 Agent 都要設為直呼或加入 Group，請檢查成員。';
  const targets = [
    ...groups.map(group => ({ ids: group.agent_ids, resources: group.resources })),
    ...Object.entries(settings.agents).map(([id, agent]) => ({ ids: [id], resources: agent.resources })),
  ];
  for (const target of targets) {
    const members = pinned.filter(item => target.ids.includes(item.agent_id));
    for (const mount of [target.resources?.harness, ...(target.resources?.skills ?? [])]) {
      if (!mount?.ref) continue;
      const policy = policies.find(item => item.resource_id === mount.ref.resource_id);
      if (!policy) continue;
      const reason = restriction(policy, target.ids.length === members.length ? members : []);
      if (reason || policy.resource_revision !== mount.ref.revision)
        return `${policy.name} · ${reason ?? '固定版本與政策不符'}，請調整掛載。`;
    }
    const ids = target.resources?.skills?.map(mountId) ?? [];
    if (new Set(ids).size !== ids.length) return '同一目標的 Skill ID 不可重複。';
  }
}

// Keep the free-form tools field editable until submission, then serialize the API list.
export function normalizeSettings(settings: PublicationSettings): PublicationSettings {
  const result = structuredClone(settings);
  for (const { resources } of [...Object.values(result.agents), ...Object.values(result.groups)]) {
    for (const mount of [resources?.harness, ...(resources?.skills ?? [])]) {
      const content = mount?.private;
      if (content) content.required_tools = (content.required_tools ?? []).join(',').split(/[\s,]+/).filter(Boolean);
    }
  }
  return result;
}
