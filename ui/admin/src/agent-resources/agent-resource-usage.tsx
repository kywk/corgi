import { useCallback, useState } from 'react';
import { Button, DataTable } from '@agent-gateway/ui';
import { DateTime, Panel, useAdminRead } from '../components';
import type { ReleaseTarget } from '../enterprise/model';
import { ResourceReadFeedback } from './agent-resource-content';
import { releaseTargetKey, upgradeTargetLimit } from './agent-resource-operations-api';
import type { ResourceOperationsAPI, ResourceUsageRow } from './agent-resource-operations-api';

export function useResourceUsage(api: ResourceOperationsAPI, revision?: number) {
  const [cursors, setCursors] = useState<(string | undefined)[]>([undefined]);
  const cursor = cursors.at(-1);
  const read = useAdminRead(useCallback(signal => api.usage(revision, cursor, signal), [api, revision, cursor]));
  const next = read.data?.next_cursor;
  return {
    read,
    page: cursors.length,
    fresh: Boolean(read.data && !read.loading && !read.failure),
    previous: () => setCursors(cursors.slice(0, -1)),
    next: next ? () => setCursors([...cursors, next]) : undefined,
    first: () => setCursors([undefined]),
  };
}

export function ResourceTargetScope({ target }: { target: ReleaseTarget }) {
  return target.project_id
    ? <>Project <code>{target.project_id}</code> · Workspace <code>{target.workspace_id}</code></>
    : '公司目錄';
}

export type ResourceUsageRead = ReturnType<typeof useResourceUsage>;

interface UsageSelection {
  targets: ReadonlyMap<string, ResourceUsageRow>;
  canSelect: (target: ReleaseTarget) => boolean;
  locked: boolean;
  toggle: (row: ResourceUsageRow) => void;
}

const usageLabels: Record<string, string> = {
  harness_refs: '使用 Harness', allowed_harness_refs: '允許 Workspace 選用 Harness',
  required_skill_refs: '必要 Skill', allowed_skill_refs: '允許 Workspace 選用 Skill', default_skill_refs: '預設 Skill',
  platform_skill_refs: '選用平台 Skill', project_skill_refs: '選用 Project 自有 Skill',
};

export function ResourceUsagePanel({ usage, versionHref, selection }: {
  usage: ResourceUsageRead;
  versionHref?: (revision: number) => string;
  selection?: UsageSelection;
}) {
  const { data, failure, loading, reload, updatedAt } = usage.read;
  const canGoBack = usage.page > 1;
  return <Panel title="使用位置" heading="h3" flush
    actions={<Button compact disabled={loading} onClick={reload}>重新整理</Button>}>
    {failure || loading && !data || data?.usage.length === 0 ? <div className="ag-panel-body resource-usage-intro">
      <ResourceReadFeedback read={usage.read} label="引用設定" />
      {failure && data ? <p className="ag-hint">上次更新 <DateTime value={updatedAt} /></p> : null}
      {failure && canGoBack ? <Button compact onClick={usage.first}>返回第一頁</Button> : null}
      {data?.usage.length === 0 ? <p className="ag-hint">{data.total ? '此頁沒有直接引用。' : '目前授權範圍內沒有引用這份資源的設定。'}</p> : null}
    </div> : null}
    {data?.usage.length ? <DataTable caption="授權範圍內的直接引用" className="resource-table resource-usage-table">
      <thead><tr><th scope="col">{selection ? '選擇要升級的 Agent' : 'Agent'}</th><th scope="col">引用方式</th>
        {versionHref ? <th scope="col">資源版本</th> : null}</tr></thead>
      <tbody>{data.usage.map(row => {
        const { target, ref } = row;
        const key = releaseTargetKey(target);
        const checked = selection?.targets.has(key) ?? false;
        const selectable = selection?.canSelect(target);
        const label = target.project_id ? `${target.agent_id}，${target.project_id}／${target.workspace_id}` : `${target.agent_id}，公司目錄`;
        const uses = [...new Set(row.fields.map(pointer => usageLabels[pointer.split('/').at(-2) ?? ''] ?? pointer))];
        return <tr key={`${key}/${ref.revision}`} className={checked ? 'admin-row-selected' : undefined}>
          <th scope="row">
            {selection && selectable ? <label className="admin-check resource-usage-choice">
              <input type="checkbox" aria-label={`選取 ${label}`} checked={checked}
                disabled={!usage.fresh || selection.locked || !checked && selection.targets.size >= upgradeTargetLimit}
                onChange={() => selection.toggle(row)} />
              <span>{target.agent_id}</span>
            </label> : target.agent_id}
            <span className="admin-subline"><ResourceTargetScope target={target} /> · 設定 v{row.target_revision}
              {selection && !selectable ? ' · 唯讀' : ''}</span>
          </th>
          <td>{uses.join('、')}<details><summary>引用欄位</summary>
            <ul className="admin-identifiers">{row.fields.map(pointer => <li key={pointer}><code>{pointer}</code></li>)}</ul>
          </details></td>
          {versionHref ? <td><a className="resource-action-link" href={versionHref(ref.revision)}>v{ref.revision}</a></td> : null}
        </tr>;
      })}</tbody>
    </DataTable> : null}
    {selection ? <p className="ag-panel-body ag-hint resource-usage-selection" role="status">
      已選 {selection.targets.size}／{upgradeTargetLimit} 個目標
    </p> : null}
    {canGoBack || usage.next ? <div className="ag-panel-body admin-pagination">
      {data ? <span className="admin-result-count" role="status">第 {usage.page} 頁 · 共 {data.total} 筆</span> : null}
      <nav className="ag-actions" aria-label="使用位置分頁">
        <Button compact aria-disabled={!canGoBack || loading} onClick={() => {
          if (canGoBack && !loading) usage.previous();
        }}>上一頁</Button>
        <Button compact aria-disabled={!usage.next || !usage.fresh} onClick={() => {
          if (usage.fresh) usage.next?.();
        }}>下一頁</Button>
      </nav>
    </div> : null}
  </Panel>;
}

export function ResourceUsage({ api, versionHref }: { api: ResourceOperationsAPI; versionHref: (revision: number) => string }) {
  const usage = useResourceUsage(api);
  return <ResourceUsagePanel usage={usage} versionHref={versionHref} />;
}
