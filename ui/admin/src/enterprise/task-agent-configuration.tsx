import { useCallback, useEffect, useRef } from 'react';
import type { ReactNode } from 'react';
import { Button } from '@agent-gateway/ui';
import { formatAgentPrice } from '../agent-pricing';
import { AdminError } from '../api';
import type { AdminScope } from '../api';
import { modelRoutes } from '../company-agents';
import { DateTime, IdentifierList, Panel, ReadFeedback, useAdminRead } from '../components';
import { agentSelectionHref } from '../routes';
import type { EnterpriseResources, TaskAgentConfiguration, TaskAgentSettings } from './model';
import { useAccessRecovery } from './scoped-client';
import './releases.css';

export function TaskAgentConfigurationPage({ id, scope, readConfiguration, onAccessLost, taskHref }: {
  id: string; scope: AdminScope; readConfiguration: EnterpriseResources['taskAgentConfiguration'];
  onAccessLost: () => void; taskHref: string;
}) {
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => heading.current?.focus(), []);
  const { project_id: project, workspace_id: workspace } = scope;
  const read = useCallback((signal: AbortSignal) => readConfiguration!(id, { project_id: project, workspace_id: workspace }, signal),
    [readConfiguration, id, project, workspace]);
  const result = useAdminRead(read, undefined, Boolean(readConfiguration));
  const unsupported = !readConfiguration || result.failure instanceof AdminError && result.failure.status === 404 && !result.failure.code;
  const denied = useAccessRecovery(unsupported ? undefined : result.failure, onAccessLost);
  if (denied) return null;
  return <>
    <div className="ag-actions">
      <a className="button secondary" href={taskHref}>返回任務明細</a>
      {!unsupported ? <Button disabled={result.loading} onClick={result.reload}>重新讀取配置</Button> : null}
    </div>
    <h1 tabIndex={-1} ref={heading}>比對目前配置與任務快照</h1>
    {unsupported ? <p>此 Gateway 尚未提供配置比對。</p> : <ReadFeedback resource={result} label="配置比對" />}
    {result.error && result.data ? <p className="ag-hint">畫面保留上一次成功查詢的配置。</p> : null}
    {result.data ? <ConfigurationComparison data={result.data} /> : null}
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

function ConfigurationComparison({ data }: { data: TaskAgentConfiguration }) {
  const { current, snapshot } = data;
  const fields: [string, ReactNode, ReactNode][] = [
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
  return <Panel title="配置對照" actions={current && data.agent_id ?
    <a className="button secondary" href={agentSelectionHref(data.agent_id, data)}>查看 Workspace 分配</a> : undefined}>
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
        ? <p className="ag-hint">任務已依保留政策清理，快照顯示仍保留的資料。</p> : null}
      <div className="release-table-wrap">
        <table className="release-table" role="table">
          <caption className="ag-sr-only">目前配置與任務快照</caption>
          <thead><tr><th scope="col">欄位</th><th scope="col">目前配置</th><th scope="col">任務送件快照</th></tr></thead>
          <tbody role="rowgroup">{fields.map(([field, now, then]) => <tr key={field} role="row">
            <th scope="row" role="rowheader">{field}</th>
            <td role="cell"><span className="release-value-label">目前配置</span>{now ?? '—'}</td>
            <td role="cell"><span className="release-value-label">任務送件快照</span>{then ?? '—'}</td>
          </tr>)}</tbody>
        </table>
      </div>
    </div>
  </Panel>;
}
