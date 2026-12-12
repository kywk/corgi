import { AdminError } from './api';
import type { AdminScope, GatewayTask } from './api';
import { DateTime, Panel } from './components';
import type { EnterpriseResources, TaskDiagnostics } from './enterprise/model';
import { taskStatusLabels } from './operations';

const delivery = {
  pending: '等待送達確認', not_delivered: '未送達', rejected_before_start: '執行前拒絕',
  delivered: '已送達', unknown: '送達狀態未知',
};
const reconciliation = { none: '無需對帳', pending: '待對帳', resolved: '已對帳' };
const fees = { reserved: '預留中', settled: '已結算', released: '已釋放' };
const retention = { metadata: '僅保留中繼資料', timed: '限時保留', persistent: '永久保留' };
const artifactState = { retained: '保留中', expired: '已過期', purged: '已清除' };
const outcomes = { ...taskStatusLabels, not_sent: '未送出', unknown: '結果未知' };

export interface TaskTrace {
  publication_id: string | null;
  cancel_requested_at: string | null;
  cancel_pending: boolean;
  reconciliation_pending: boolean;
  payload_purged_at: string | null;
  attempts: {
    attempt_id: string; number: number; kind: 'managed' | 'remote'; agent_id: string | null;
    node_id: string | null; outcome: keyof typeof outcomes | null;
    started_at: string | null; ended_at: string | null; remote_revision: number | null;
    delivery: keyof typeof delivery | null; reconciliation: keyof typeof reconciliation | null;
    dispatch_id: string | null; usage_source: 'remote' | 'manual' | null; usage_count: string | null;
  }[];
  remote_fees: {
    agent_id: string; attempt_id: string | null; state: keyof typeof fees;
    amount_minor: string; currency: string | null; reserved_at: string;
  }[] | null;
  artifacts: {
    retention: keyof typeof retention; expires_at: string | null; purged_at: string | null;
    state: keyof typeof artifactState;
  }[];
  events: { seq: number; kind: 'status' | 'artifact'; status: keyof typeof taskStatusLabels; at: string }[];
  continuations: { seq: number; action: 'input' | 'auth'; at: string }[];
}

type TracedTask = GatewayTask & { trace?: TaskTrace };

// Use the detail page's abort signal and polling cycle. Never combine two scopes.
export async function readTaskTrace(resources: EnterpriseResources, id: string, scope: AdminScope,
  cursor: string | undefined, signal: AbortSignal): Promise<TaskDiagnostics & { task: TracedTask }> {
  if (scope.project_id && !scope.workspace_id) throw new AdminError(404, 'not_found');
  const [task, diagnostics] = await Promise.all([
    resources.task(id, signal, scope), resources.diagnostics?.(id, scope, cursor, signal),
  ]);
  if (task.task_id !== id || (scope.workspace_id && task.workspace_id !== scope.workspace_id)
    || (scope.project_id && task.project_id !== scope.project_id)
    || (diagnostics && (diagnostics.task.task_id !== id || diagnostics.task.workspace_id !== task.workspace_id
      || diagnostics.task.project_id !== task.project_id))) {
    throw new AdminError(404, 'not_found');
  }
  return diagnostics ? { ...diagnostics, task } : { task, config: {}, events: [], attempts: [], partial: true };
}

export function TaskTracePanel({ task }: { task: TracedTask }) {
  const trace = task.trace;
  if (!trace) return null;
  const pending = trace.reconciliation_pending || trace.attempts.some(a => a.reconciliation === 'pending');
  return <Panel title="派工與對帳">
    <div className="ag-stack" style={{ overflowWrap: 'anywhere' }}>
      <dl className="enterprise-values">
        {trace.publication_id && <div><dt>發布 ID</dt><dd><code>{trace.publication_id}</code></dd></div>}
        <div><dt>任務狀態</dt><dd>{taskStatusLabels[task.status]}</dd></div>
        {(trace.cancel_pending || trace.cancel_requested_at) && <div><dt>取消請求</dt>
          <dd>{trace.cancel_pending ? '取消待確認' : '已提出'} <DateTime value={trace.cancel_requested_at} /></dd></div>}
        {(pending || trace.attempts.some(a => a.kind === 'remote')) && <div><dt>遠端對帳狀態</dt><dd>{pending ? '待對帳' : '無待對帳項目'}</dd></div>}
        {trace.payload_purged_at && <div><dt>任務內容已清除</dt><dd><DateTime value={trace.payload_purged_at} /></dd></div>}
      </dl>
      {trace.attempts.length === 0 && <p>尚無派工紀錄。</p>}
      {trace.attempts.map(a => <div className="enterprise-attempt" key={a.attempt_id}>
        <h3>第 {a.number} 次嘗試 · {a.kind === 'managed' ? '受管' : '遠端'} Agent · <code>{a.agent_id ?? '未記錄'}</code></h3>
        <dl className="enterprise-values">
          <div><dt>嘗試 ID</dt><dd><code>{a.attempt_id}</code></dd></div>
          {a.node_id && <div><dt>節點</dt><dd><code>{a.node_id}</code></dd></div>}
          {a.outcome && <div><dt>執行結果</dt><dd>{outcomes[a.outcome]}</dd></div>}
          {a.started_at && <div><dt>開始或領件</dt><dd><DateTime value={a.started_at} /></dd></div>}
          {a.ended_at && <div><dt>結束</dt><dd><DateTime value={a.ended_at} /></dd></div>}
          {a.kind === 'remote' && <>
            <div><dt>遠端版本</dt><dd>{a.remote_revision}</dd></div>
            <div><dt>送達狀態</dt><dd>{a.delivery && delivery[a.delivery]}</dd></div>
            <div><dt>派工 ID</dt><dd><code>{a.dispatch_id}</code></dd></div>
            <div><dt>{a.usage_source === 'manual' ? '人工對帳用量' : '遠端回報用量'}</dt><dd>{a.usage_count ?? '無法取得'}</dd></div>
            <div><dt>遠端對帳</dt><dd>{a.reconciliation && reconciliation[a.reconciliation]}</dd></div>
          </>}
        </dl>
      </div>)}
      {trace.remote_fees?.map(f => <div className="enterprise-attempt" key={f.agent_id}>
        <h3>遠端任務費 · <code>{f.agent_id}</code> · {fees[f.state]}</h3>
        <dl className="enterprise-values">
          <div><dt>金額（最小貨幣單位）</dt><dd>{f.currency ? `${f.currency} ${f.amount_minor}` : '免費'}</dd></div>
          <div><dt>預留時間</dt><dd><DateTime value={f.reserved_at} /></dd></div>
          <div><dt>嘗試 ID</dt><dd><code>{f.attempt_id ?? '尚未派工'}</code></dd></div>
        </dl>
      </div>)}
      {trace.artifacts.map((f, i) => <div className="enterprise-attempt" key={i}>
        <h3>成果 {i + 1} · {artifactState[f.state]}</h3>
        <dl className="enterprise-values">
          <div><dt>保留政策</dt><dd>{retention[f.retention]}</dd></div>
          {f.expires_at && <div><dt>保留期限</dt><dd><DateTime value={f.expires_at} /></dd></div>}
          {f.purged_at && <div><dt>清除時間</dt><dd><DateTime value={f.purged_at} /></dd></div>}
        </dl>
      </div>)}
      {trace.continuations.length > 0 && <details className="admin-details">
        <summary>補件與補充授權（最近 {trace.continuations.length} 筆）</summary>
        <ul className="enterprise-events">{trace.continuations.map(m => <li key={m.seq}>
          訊息 #{m.seq} · {m.action === 'auth' ? '已收到補充授權' : '已收到補件'} · <DateTime value={m.at} />
        </li>)}</ul>
      </details>}
      <details className="admin-details">
        <summary>任務事件（最近 {trace.events.length} 筆）</summary>
        <ul className="enterprise-events">{trace.events.map(e => <li key={e.seq}>
          #{e.seq} · {e.kind === 'artifact' ? '成果建立' : taskStatusLabels[e.status]} · <DateTime value={e.at} />
        </li>)}</ul>
      </details>
    </div>
  </Panel>;
}
