import { useCallback, useState } from 'react';
import { Button } from '@agent-gateway/ui';
import { ReferenceIdentity, ResourceDisclosure } from './agent-resource-controls';
import { requestResourcePreview } from './agent-resource-reads';
import type { ResourcePreviewInput, ResourcePreviewResult, ResourcePreviewTarget } from './agent-resource-reads';
import { AdminError } from './api';
import type { AdminRequest, WorkspaceAssignmentSettings } from './api';
import { IdentifierList, ReadFeedback, useAdminRead } from './components';
import { PolicyResolutionView } from './agent-resource-policy/runtime';
import { policyReason } from './agent-resource-policy/presentation';

export type ResourcePreviewScope = ResourcePreviewTarget & { agentRevision?: number; assignmentRevision?: number };

const unassigned: WorkspaceAssignmentSettings = {
  allow_project_customization: false, customization: { domain_instructions: '', skills: null },
};

function previewInput(agentRevision?: number, assignmentRevision?: number, assignment?: WorkspaceAssignmentSettings): ResourcePreviewInput | undefined {
  if (!agentRevision || assignmentRevision === undefined || (assignmentRevision === 0 && !assignment)) return undefined;
  return { agent_revision: agentRevision, assignment_revision: assignmentRevision, assignment };
}

export function useWorkspaceResourceOptions(request: AdminRequest | undefined, scope: ResourcePreviewScope, enabled: boolean) {
  const { project, workspace, agent, agentRevision, assignmentRevision } = scope;
  const read = useCallback((signal: AbortSignal) => requestResourcePreview(request!, { project, workspace, agent },
    previewInput(agentRevision, assignmentRevision, assignmentRevision === 0 ? unassigned : undefined)!, signal),
  [request, project, workspace, agent, agentRevision, assignmentRevision]);
  return useAdminRead(read, undefined, Boolean(enabled && request && agent && agentRevision && assignmentRevision !== undefined));
}

export function WorkspaceResourcePreview({ request, scope, assignment, explicitZero, label = '生效順序預覽' }: {
  request: AdminRequest; scope: ResourcePreviewScope; assignment?: WorkspaceAssignmentSettings; explicitZero?: boolean; label?: string;
}) {
  const { project, workspace, agent, agentRevision, assignmentRevision } = scope;
  const targetKey = JSON.stringify([project, workspace, agent, agentRevision, assignmentRevision]);
  const input = previewInput(agentRevision, assignmentRevision, assignment);
  const [submitted, setSubmitted] = useState<{ target: string; input: ResourcePreviewInput }>();
  const read = useCallback((signal: AbortSignal) => requestResourcePreview(
    request, { project, workspace, agent }, submitted!.input, signal,
  ), [request, project, workspace, agent, submitted]);
  const current = submitted?.target === targetKey && submitted.input.assignment === assignment;
  const response = useAdminRead(read, undefined, current);
  const stale = response.failure instanceof AdminError && response.failure.code === 'version_conflict';
  const noOptions = assignment?.customization.agent_resources?.platform_skill_refs?.length === 0;

  return <ResourceDisclosure label={label}>
    {input ? <div className="ag-actions">
      <Button compact onClick={() => setSubmitted({ target: targetKey, input })} disabled={response.loading}>
        {assignment ? '預覽這份設定' : '讀取生效順序'}
      </Button>
    </div> : <p className="ag-hint">取得目前的公司 Agent 與分配版本後即可預覽。</p>}
    {submitted && !current && input ? <p className="ag-hint">設定已變更，請重新預覽。</p> : null}
    {stale ? <p className="agent-delegation-warning" role="alert">生效版本已更新。請重新讀取公司 Agent 與分配設定後再預覽。</p>
      : <ReadFeedback resource={response} label="Gateway 預覽" />}
    {response.data && !response.error ? <PreviewResults result={response.data} explicitZero={explicitZero ?? noOptions} /> : null}
  </ResourceDisclosure>;
}

const sources = {
  platform_resource: '平台資源庫',
  project_resource: 'Project 資源庫',
  catalog_harness: '公司 Harness',
  assignment_domain_instructions: 'Workspace 領域指示',
  assignment_harness: 'Workspace 手寫 Harness',
  catalog_manual_skill: '公司手寫 Skill',
  assignment_manual_skill: 'Workspace 手寫 Skill',
};

const blockerLabels: Record<string, string> = {
  invalid_request: '欄位格式或數量有誤',
  not_found: '找不到此引用或版本',
  policy_denied: '未通過委派或工具政策',
  resource_reference_conflict: '同一資源有不同的生效版本',
  resource_archived: '此資源已封存',
  resource_revoked: '此版本已撤銷',
  resource_content_too_large: '內容超出位元組上限',
};

function PreviewResults({ result, explicitZero }: { result: ResourcePreviewResult; explicitZero: boolean }) {
  const { resolution, blockers, policy_resolution: policy } = result;
  const count = policy?.resolution.instruction_layers.reduce((sum, layer) => sum + layer.entries.length, 0) ?? resolution?.entries.length ?? 0;
  const selection = result.platform_skill_selection === 'inherit' ? '繼承平台預設'
    : explicitZero ? '明確選用零個選用版本' : '明確選擇版本';
  return <div className="ag-stack">
    <p role="status">{blockers.length ? `Gateway 回報 ${blockers.length} 項阻擋。` : `Gateway 解析出 ${count} 項內容。`}</p>
    <dl className="enterprise-values">
      <div><dt>平台 Skill 選擇</dt><dd>{selection}</dd></div>
      {resolution ? <>
        <div><dt>公司 Agent 版本</dt><dd>{resolution.agent_revision}</dd></div>
        <div><dt>分配基準版本</dt><dd>{resolution.assignment_revision || '尚未分配'}</dd></div>
        <div><dt>正文大小</dt><dd>{resolution.resolved_text_size_bytes.toLocaleString('zh-TW')} 位元組</dd></div>
      </> : null}
    </dl>
    {policy ? <PolicyResolutionView snapshot={policy} /> : null}
    {blockers.length ? <ul className="resource-config-list">
      {blockers.map(({ code, field, actual_bytes, limit_bytes, resource_revision }, index) => <li key={index}>
        {blockerLabels[code] ?? policyReason(code)}{resource_revision ? ` · 固定資源 v${resource_revision}` : null}{field ? <> · <code>{field}</code></> : null}
        {limit_bytes !== undefined ? ` · 上限 ${limit_bytes.toLocaleString('zh-TW')} 位元組` : ''}
        {actual_bytes !== undefined ? ` · 目前 ${actual_bytes.toLocaleString('zh-TW')} 位元組` : ''}
      </li>)}
    </ul> : null}
    {resolution?.entries.length && (!policy || resolution.entries.some(entry => entry.text_body !== undefined)) ? <ol className="resource-config-list">
      {resolution.entries.map((entry, index) => <li key={index}>
        <strong>{entry.name || sources[entry.source]}</strong>
        <p className="ag-hint">{entry.kind === 'harness' ? 'Harness' : 'Skill'} · {entry.name ? `${sources[entry.source]} · ` : ''}
          信任層級 {entry.trust === 'platform' ? '平台' : 'Project'}
          {entry.required ? ' · 必要' : ''}</p>
        {entry.ref ? <p>{entry.name ? `固定資源 v${entry.ref.revision}` : <ReferenceIdentity reference={entry.ref} />}</p> : entry.manual_id ? <p><code>{entry.manual_id}</code></p> : null}
        {entry.text_body !== undefined ? <details className="admin-details resource-config-disclosure">
          <summary aria-label={`查看正文 · ${entry.name || sources[entry.source]}${entry.ref ? ` · ${entry.ref.resource_id}` : ''}`}>查看正文</summary>
          <p className="agent-inspector-instructions">{entry.text_body}</p>
        </details> : null}
        {entry.required_tools.length ? <div>必要工具 <IdentifierList values={entry.required_tools} /></div> : null}
      </li>)}
    </ol> : null}
  </div>;
}
