import { useCallback } from 'react';
import type { ReactNode } from 'react';
import { Button, DataTable, StatusBadge } from '@agent-gateway/ui';
import { formatAgentPrice } from '../agent-pricing';
import type { AgentResourceDelivery, AgentResourceEntryMetadata, AgentResourceManifestMetadata } from '../agent-resource-metadata';
import { PackageContent } from '../agent-resource-content';
import { resourceKindLabel, resourceProblemText } from '../agent-resources-api';
import type { ResourceProblem } from '../agent-resources-api';
import { AdminError } from '../api';
import type { ReportScope } from '../api';
import { modelRoutes } from '../company-agents';
import { DateTime, IdentifierList, Panel, ReadFeedback, useAdminRead } from '../components';
import { DetailHeader } from '../workbench-shell';
import { agentSelectionHref } from '../routes';
import type { TaskAgentConfiguration, TaskAgentSettings } from './model';
import { useAccessRecovery } from './scoped-client';
import type { PolicyDelivery, PolicySnapshot } from '../agent-resource-policy/api';
import { TaskPolicyComparison, TaskPolicyDeliveries } from '../agent-resource-policy/runtime';
import './releases.css';

type ResourceSettings = { agent_resources?: AgentResourceManifestMetadata; agent_resource_policy?: PolicySnapshot };

export interface TaskAgentConfigurationResponse extends TaskAgentConfiguration {
  snapshot: (TaskAgentSettings & ResourceSettings) | null;
  current: (NonNullable<TaskAgentConfiguration['current']> & ResourceSettings & {
    agent_resource_blockers?: ResourceProblem[];
  }) | null;
  agent_resource_deliveries?: AgentResourceDelivery[];
  agent_resource_policy_deliveries?: PolicyDelivery[];
}

export function TaskAgentConfigurationPage({ id, scope, readConfiguration, onAccessLost, taskHref }: {
  id: string; scope: ReportScope;
  readConfiguration?: (id: string, scope: ReportScope, signal: AbortSignal) => Promise<TaskAgentConfigurationResponse>;
  onAccessLost?: () => void; taskHref: string;
}) {
  const { project_id, workspace_id, workbench_project_id, workbench_workspace_id } = scope;
  const read = useCallback((signal: AbortSignal) => readConfiguration!(id,
    { project_id, workspace_id, workbench_project_id, workbench_workspace_id }, signal),
  [readConfiguration, id, project_id, workspace_id, workbench_project_id, workbench_workspace_id]);
  const result = useAdminRead(read, undefined, Boolean(readConfiguration));
  const unsupported = !readConfiguration || result.failure instanceof AdminError && result.failure.status === 404 && !result.failure.code;
  const denied = useAccessRecovery(unsupported ? undefined : result.failure, onAccessLost);
  if (denied && onAccessLost) return null;
  return <>
    <DetailHeader focusHeading title="比對目前配置與任務快照" id={id} idLabel="任務 ID" backHref={taskHref} backLabel="返回任務明細" />
    {unsupported ? <p>此 Gateway 尚未提供配置比對。</p> : <ReadFeedback resource={result} label="配置比對" />}
    {result.error && result.data ? <p className="ag-hint">畫面保留上一次成功查詢的配置。</p> : null}
    {result.data ? <>
      <ConfigurationComparison data={result.data} refresh={<Button compact disabled={result.loading} onClick={result.reload}>重新讀取配置</Button>} />
      {result.data.snapshot?.agent_resource_policy ? <TaskPolicyDeliveries snapshot={result.data.snapshot.agent_resource_policy}
        deliveries={result.data.agent_resource_policy_deliveries ?? []} task={result.data.task_id} /> : null}
      {result.data.agent_resource_deliveries?.length || result.data.snapshot?.agent_resources && !result.data.snapshot.agent_resource_policy
        ? <AgentResourceDeliveries deliveries={result.data.agent_resource_deliveries ?? []} /> : null}
    </> : null}
  </>;
}

function version(revision?: number, publishedAt?: string) {
  return <>{revision ? <code>{revision}</code> : '未記錄版本'}
    {publishedAt ? <span className="admin-subline">發布 <DateTime value={publishedAt} utc /></span> : null}</>;
}

function configured(value?: boolean) {
  return value === undefined ? null : value ? '已設定' : '未設定';
}

function identifiers(values?: string[] | null) {
  return values == null ? null : values.length ? <IdentifierList values={values} /> : '無';
}

function modelId(settings?: TaskAgentSettings | null) {
  return settings ? settings.model_id ? <code>{settings.model_id}</code> : '未設定' : null;
}

type ComparisonField = [label: string, current: ReactNode, snapshot: ReactNode];

function ConfigurationComparison({ data, refresh }: { data: TaskAgentConfigurationResponse; refresh: ReactNode }) {
  const { current, snapshot } = data;
  const fields: ComparisonField[] = [
    ['觀測／送件時間', <DateTime value={data.observed_at} utc />, <DateTime value={data.submitted_at} utc />],
    ['公司 Agent 版本', current && version(current.agent_revision, current.agent_published_at), snapshot && version(snapshot.agent_revision)],
    ['Workspace 分配版本', current && version(current.assignment_revision, current.assignment_published_at), snapshot && version(snapshot.assignment_revision)],
    ['Project 政策版本', current?.policy_version, data.submitted_policy_version],
    ['能力', current?.capability, snapshot?.capability],
    ['模型路由', current && modelRoutes[current.model_route], snapshot && modelRoutes[snapshot.model_route]],
    ['模型 ID', modelId(current), modelId(snapshot)],
    ['每件任務模型請求上限', current?.model_requests, snapshot?.model_requests],
    ['每筆成功任務費率', current?.pricing && formatAgentPrice(current.pricing), snapshot?.pricing && formatAgentPrice(snapshot.pricing)],
    ['工具白名單', identifiers(current?.tools), identifiers(snapshot?.tools)],
    ['Skill', current ? <>{identifiers(current.skills)}<span className="admin-subline">
      {current.inherits_skills ? '繼承公司 Skill' : 'Workspace 覆寫'}
    </span></> : null, identifiers(snapshot?.skills)],
    ['平台 Harness', configured(current?.harness_configured), configured(snapshot?.harness_configured)],
    ['領域指示', configured(current?.domain_instructions_configured), configured(snapshot?.domain_instructions_configured)],
    ['Workspace 委派', current ? current.allow_project_customization ? '已開啟' : '已關閉' : null, null],
  ];
  return <Panel title="配置對照" actions={<div className="ag-actions">
    {current && data.agent_id ? <a className="button secondary" href={agentSelectionHref(data.agent_id, data)}>查看 Workspace 分配</a> : null}{refresh}
  </div>}>
    <div className="ag-stack">
      <dl className="enterprise-values">
        <div><dt>任務 ID</dt><dd><code>{data.task_id}</code></dd></div>
        {data.agent_id ? <div><dt>Agent ID</dt><dd><code>{data.agent_id}</code></dd></div> : null}
        <div><dt>Project</dt><dd><code>{data.project_id}</code></dd></div>
        <div><dt>Workspace</dt><dd><code>{data.workspace_id}</code></dd></div>
      </dl>
      {data.agent_id && !current ? <p className="ag-hint">此 Workspace 目前未分配這個 Agent。</p> : null}
      {current?.agent_enabled === false ? <p className="ag-hint">公司 Agent 目前已停用。</p> : null}
      {!snapshot ? <p className="ag-hint">此任務沒有保存公司 Agent 配置快照。</p> : data.snapshot_purged
        ? <p className="ag-hint">送件快照的正文與附件已依保留政策清理。畫面顯示仍保留的資料。</p> : null}
      <TaskPolicyComparison current={current?.agent_resource_policy} snapshot={snapshot?.agent_resource_policy} />
      <ResourceManifestComparison current={current} snapshot={snapshot} purged={data.snapshot_purged} />
      <ComparisonTable caption="目前配置與任務快照" fields={fields} />
    </div>
  </Panel>;
}

function ComparisonTable({ caption, fields }: { caption: string; fields: ComparisonField[] }) {
  return <div className="release-table-wrap">
    <table className="release-table" role="table">
      <caption className="ag-sr-only">{caption}</caption>
      <thead><tr><th scope="col">欄位</th><th scope="col">目前配置</th><th scope="col">任務送件快照</th></tr></thead>
      <tbody role="rowgroup">{fields.map(([field, now, then]) => <tr key={field} role="row">
        <th scope="row" role="rowheader">{field}</th>
        <td role="cell"><span className="release-value-label">目前配置</span>{now ?? '—'}</td>
        <td role="cell"><span className="release-value-label">任務送件快照</span>{then ?? '—'}</td>
      </tr>)}</tbody>
    </table>
  </div>;
}

function ResourceManifestComparison({ current, snapshot, purged }: Pick<TaskAgentConfigurationResponse, 'current' | 'snapshot'> & { purged: boolean }) {
  const live = current?.agent_resources;
  const submitted = snapshot?.agent_resources;
  const blockers = current?.agent_resource_blockers;
  if (!live && !submitted && !blockers?.length) return null;

  const fields: ComparisonField[] = [
    ['Manifest SHA-256',
      live ? <code>{live.manifest_sha256}</code> : current && (blockers?.length ? '目前配置解析受阻' : '目前配置無資源清單'),
      submitted ? <code>{submitted.manifest_sha256}</code> : purged ? '送件資源清單已無可用的中繼資料' : '送件時未記錄資源清單'],
  ];
  if (blockers?.length) fields.push(['解析阻擋', <ul className="enterprise-events">
    {blockers.map((blocker, index) => <li key={index}>{resourceProblemText(blocker)} <code>{blocker.code}</code></li>)}
  </ul>, null]);
  if (live || submitted) {
    fields.push(
      ['Manifest／解析器版本', manifestVersions(live), manifestVersions(submitted)],
      ['正文大小', live && `${live.resolved_text_size_bytes} 位元組`, submitted && `${submitted.resolved_text_size_bytes} 位元組`],
    );
    const count = Math.max(live?.entries.length ?? 0, submitted?.entries.length ?? 0);
    for (let index = 0; index < count; index += 1) {
      const current = live?.entries[index];
      const previous = submitted?.entries[index];
      fields.push([`來源 ${index + 1}`, current && <ResourceEntry entry={current} />, previous && <ResourceEntry entry={previous} />]);
    }
  }
  return <>
    <h3>Agent 資源對照</h3>
    <ComparisonTable caption="Agent 資源的目前配置與任務送件快照" fields={fields} />
  </>;
}

function manifestVersions(manifest?: AgentResourceManifestMetadata) {
  return manifest && <code>{manifest.manifest_version}／{manifest.resolver_version}</code>;
}

const resourceSources: Record<string, string> = {
  platform_resource: '平台資源', project_resource: 'Project 資源', catalog_harness: '公司 Harness',
  assignment_domain_instructions: 'Workspace 領域指示', assignment_harness: 'Workspace 手寫 Harness',
  catalog_manual_skill: '公司手寫 Skill', assignment_manual_skill: 'Workspace 手寫 Skill',
  workbench_agent_shared: 'Agent 共用掛載', workbench_agent_private: 'Agent 專屬掛載',
  workbench_group_shared: 'Group 共用掛載', workbench_group_private: 'Group 專屬掛載',
};

export function ResourceEntry({ entry }: { entry?: AgentResourceEntryMetadata }) {
  if (!entry) return null;
  return <>
    <span>{resourceSources[entry.source] ?? entry.source} · {resourceKindLabel[entry.kind]}</span>
    {entry.ref ? <span className="admin-subline"><code>{entry.ref.resource_id}</code> · 版本 <code>{entry.ref.revision}</code></span> : null}
    {entry.manual_id ? <code className="admin-subline">{entry.manual_id}</code> : null}
    <span className="admin-subline ag-hint">{entry.trust === 'platform' ? '平台信任' : 'Project 信任'}{entry.required ? ' · 必要' : ''} · {entry.text_size_bytes} 位元組</span>
    <span className="admin-subline ag-hint">正文 SHA-256 <code>{entry.text_sha256}</code></span>
    {entry.package ? <PackageContent manifest={entry.package} /> : null}
  </>;
}

export function AgentResourceDeliveries({ deliveries, title = 'Agent 資源下發紀錄' }: {
  deliveries: AgentResourceDelivery[]; title?: string;
}) {
  return <Panel title={title} flush={deliveries.length > 0}>
    {deliveries.length ? <DataTable caption={title}>
      <thead><tr><th scope="col">Attempt／節點</th><th scope="col">Gateway 下發時間</th><th scope="col">宿主載入回報</th></tr></thead>
      <tbody>{deliveries.map(({ attempt_id, node_id, dispatched_at, loaded_event }) => <tr key={attempt_id}>
        <th scope="row"><code>{attempt_id}</code><code className="admin-subline">{node_id}</code></th>
        <td><DateTime value={dispatched_at} utc /></td>
        <td>{loaded_event ? <>
          <StatusBadge tone={loaded_event.status === 'loaded' ? 'success' : 'danger'}>
            {loaded_event.status === 'loaded' ? '宿主回報已載入' : '宿主回報載入失敗'}
          </StatusBadge>
          <span className="admin-subline"><DateTime value={loaded_event.reported_at} utc /> · <code>{loaded_event.event_id}</code></span>
          {loaded_event.error_code ? <code className="admin-subline">{loaded_event.error_code}</code> : null}
          <span className="admin-subline ag-hint">Manifest SHA-256 <code>{loaded_event.manifest_sha256}</code></span>
        </> : <span className="ag-hint">尚未收到宿主載入回報</span>}</td>
      </tr>)}</tbody>
    </DataTable> : <p className="ag-hint">尚無資源下發紀錄。</p>}
  </Panel>;
}
