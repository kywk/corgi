import { useCallback, useState } from 'react';
import { Button, DataTable } from '@agent-gateway/ui';
import { DateTime, Panel, useAdminRead } from './components';
import type { ReleaseTarget } from './enterprise/model';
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

export function ResourceUsagePanel({ usage, revision, versionHref, selection }: {
  usage: ResourceUsageRead;
  revision?: number;
  versionHref?: (revision: number) => string;
  selection?: UsageSelection;
}) {
  const { data, failure, loading, reload, updatedAt } = usage.read;
  const canGoBack = usage.page > 1;
  return <Panel title="使用位置" heading="h3" flush actions={<Button compact disabled={loading} onClick={reload}>重新整理</Button>}>
    <div className="ag-panel-body resource-usage-intro">
      <p className="ag-hint">{revision ? `v${revision} 在已發布設定中的直接引用` : '各版本在已發布設定中的直接引用'}，依目前授權範圍顯示。
        {selection ? '勾選要升級的發布目標。' : ''}</p>
      <ResourceReadFeedback read={usage.read} label="使用位置" />
      {failure && data ? <p className="ag-hint">上次更新 <DateTime value={updatedAt} /></p> : null}
      {failure && canGoBack ? <Button compact onClick={usage.first}>返回第一頁</Button> : null}
      {data?.usage.length === 0 ? <p>{data.total ? '此頁沒有直接引用。' : '目前授權範圍內沒有直接引用。'}</p> : null}
    </div>
    {data?.usage.length ? <DataTable caption="授權範圍內的直接引用" className="resource-table resource-usage-table">
      <thead><tr><th scope="col">發布目標</th><th scope="col">{versionHref ? '資源版本與引用欄位' : '引用欄位'}</th></tr></thead>
      <tbody>{data.usage.map(row => {
        const { target, ref } = row;
        const key = releaseTargetKey(target);
        const checked = selection?.targets.has(key) ?? false;
        const selectable = selection?.canSelect(target);
        const label = target.project_id ? `${target.agent_id}，${target.project_id}／${target.workspace_id}` : `${target.agent_id}，公司目錄`;
        return <tr key={`${key}/${ref.revision}`} className={checked ? 'admin-row-selected' : undefined}>
          <th scope="row">
            {selection && selectable ? <label className="admin-check resource-usage-choice">
              <input type="checkbox" aria-label={`選取 ${label}`} checked={checked}
                disabled={!usage.fresh || selection.locked || !checked && selection.targets.size >= upgradeTargetLimit}
                onChange={() => selection.toggle(row)} />
              <code>{target.agent_id}</code>
            </label> : <code>{target.agent_id}</code>}
            <span className="admin-subline"><ResourceTargetScope target={target} /></span>
            <span className="admin-subline">設定 v{row.target_revision}{selection && !selectable ? ' · 唯讀' : ''}</span>
          </th>
          <td>
            {versionHref ? <a className="resource-action-link" href={versionHref(ref.revision)}>v{ref.revision}</a> : null}
            <ul className="admin-identifiers">{row.fields.map(pointer => <li key={pointer}><code>{pointer}</code></li>)}</ul>
          </td>
        </tr>;
      })}</tbody>
    </DataTable> : null}
    {selection ? <p className="ag-panel-body ag-hint resource-usage-selection" role="status">
      已選 {selection.targets.size}／{upgradeTargetLimit} 個目標，換頁時保留選取。
    </p> : null}
    <div className="ag-panel-body admin-pagination">
      <span className="admin-result-count" role="status">
        {data ? `第 ${usage.page} 頁 · 此頁 ${data.usage.length} 筆 · 共 ${data.total} 筆` : ''}
      </span>
      {canGoBack || usage.next ? <nav className="ag-actions" aria-label="使用位置分頁">
        <Button compact aria-disabled={!canGoBack || loading} onClick={() => {
          if (canGoBack && !loading) usage.previous();
        }}>上一頁</Button>
        <Button compact aria-disabled={!usage.next || !usage.fresh} onClick={() => {
          if (usage.fresh) usage.next?.();
        }}>下一頁</Button>
      </nav> : null}
    </div>
  </Panel>;
}

export function ResourceUsage({ api, versionHref }: { api: ResourceOperationsAPI; versionHref: (revision: number) => string }) {
  const usage = useResourceUsage(api);
  return <ResourceUsagePanel usage={usage} versionHref={versionHref} />;
}
