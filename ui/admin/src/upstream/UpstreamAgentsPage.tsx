import { useEffect, useState } from 'react';
import { message, type Client } from '../api';
import { DataEndpoints } from '../overview';
import { CreateUpstreamModal } from './CreateUpstreamModal';
import { UpstreamAgentDetail } from './UpstreamAgentDetail';
import {
  formatFreshness,
  modeLabels,
  roleLabels,
  statusLabels,
  type UpstreamAgentSummary,
} from './helpers';

export function UpstreamAgentsPage({
  client,
  workspaceId,
  projectId,
  onRequestReview,
}: {
  client: Client;
  workspaceId: string;
  projectId: string;
  onRequestReview: (agent: UpstreamAgentSummary) => void;
}) {
  const [items, setItems] = useState<UpstreamAgentSummary[]>();
  const [error, setError] = useState('');
  const [query, setQuery] = useState('');
  const [modeFilter, setModeFilter] = useState('');
  const [roleFilter, setRoleFilter] = useState('');
  const [statusFilter, setStatusFilter] = useState('');
  const [version, setVersion] = useState(0);
  const [creating, setCreating] = useState(false);
  const [selected, setSelected] = useState<{
    id: string;
    tab: 'settings' | 'runtime' | 'credentials';
  } | null>(null);
  const [deletingId, setDeletingId] = useState<string | null>(null);

  useEffect(() => {
    const abort = new AbortController();
    setItems(undefined);
    setError('');
    client
      .call('listUpstreamAgents', { path: { workspaceId, projectId } }, abort.signal)
      .then((res) => {
        if (!abort.signal.aborted) setItems(res.items);
      })
      .catch((err) => {
        if (!abort.signal.aborted) setError(message(err));
      });
    return () => abort.abort();
  }, [client, workspaceId, projectId, version]);

  async function remove(agent: UpstreamAgentSummary) {
    if (typeof window !== 'undefined' && typeof window.confirm === 'function') {
      if (!window.confirm(`確定要刪除上游 Agent「${agent.name}」（${agent.alias}）嗎？`)) return;
    }
    setDeletingId(agent.id);
    setError('');
    try {
      await client.call('deleteUpstreamAgent', {
        path: { workspaceId, projectId, agentId: agent.id },
      });
      if (selected?.id === agent.id) setSelected(null);
      setVersion((v) => v + 1);
    } catch (err) {
      setError(message(err));
    } finally {
      setDeletingId(null);
    }
  }

  const visible = (items ?? []).filter((a) => {
    if (modeFilter && a.connectionMode !== modeFilter) return false;
    if (roleFilter && a.role !== roleFilter) return false;
    if (statusFilter && a.status !== statusFilter) return false;
    if (!query.trim()) return true;
    const q = query.toLowerCase();
    return [a.name, a.alias, a.id, a.modelProfile ?? ''].some((v) => v.toLowerCase().includes(q));
  });

  return (
    <main>
      <div className="heading">
        <h1>上游 Agent</h1>
        <button type="button" className="primary" onClick={() => setCreating(true)}>
          新增上游 Agent
        </button>
      </div>
      <p>
        統一管理直連（Direct）與外連（Outbound）上游 Agent。發布與啟停須送交另一位管理者覆核。
      </p>

      <section>
        <div className="tools">
          <input
            type="search"
            placeholder="搜尋名稱、別名或模型"
            aria-label="搜尋上游 Agent"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
          />
          <select aria-label="連線模式篩選" value={modeFilter} onChange={(e) => setModeFilter(e.target.value)}>
            <option value="">全部模式</option>
            <option value="direct">直連 Direct</option>
            <option value="outbound">外連 Outbound</option>
          </select>
          <select aria-label="角色篩選" value={roleFilter} onChange={(e) => setRoleFilter(e.target.value)}>
            <option value="">全部角色</option>
            <option value="worker">工班 Worker</option>
            <option value="manager">工頭 Manager</option>
          </select>
          <select aria-label="狀態篩選" value={statusFilter} onChange={(e) => setStatusFilter(e.target.value)}>
            <option value="">全部狀態</option>
            <option value="online">在線</option>
            <option value="busy">忙碌</option>
            <option value="offline">離線</option>
          </select>
          <span>{visible.length} 筆</span>
          <button type="button" onClick={() => setVersion((v) => v + 1)}>
            重新整理
          </button>
        </div>

        {error ? (
          <p role="alert">{error}</p>
        ) : items === undefined ? (
          <p>載入中…</p>
        ) : !visible.length ? (
          <p className="empty">沒有符合條件的上游 Agent</p>
        ) : (
          <div className="table">
            <table>
              <thead>
                <tr>
                  <th>名稱 / 別名</th>
                  <th>連線模式</th>
                  <th>角色</th>
                  <th>即時狀態</th>
                  <th>最近心跳</th>
                  <th>模型設定檔</th>
                  <th>可用 / 總槽位</th>
                  <th>啟用 / 版本</th>
                  <th>管理</th>
                </tr>
              </thead>
              <tbody>
                {visible.map((agent) => (
                  <tr key={agent.id}>
                    <td>
                      <strong>{agent.name}</strong>
                      <div className="muted-meta">
                        <code>{agent.alias}</code> · <code>{agent.id}</code>
                      </div>
                    </td>
                    <td>
                      <span className={`badge badge-${agent.connectionMode}`}>
                        {modeLabels[agent.connectionMode]}
                      </span>
                    </td>
                    <td>
                      <span className={`badge badge-${agent.role}`}>{roleLabels[agent.role]}</span>
                    </td>
                    <td>
                      <span className={`badge badge-${agent.status}`}>{statusLabels[agent.status]}</span>
                    </td>
                    <td title={agent.lastSeenAt ?? ''}>{formatFreshness(agent.lastSeenAt)}</td>
                    <td>{agent.modelProfile ?? '—'}</td>
                    <td>
                      {agent.availableSlots} / {agent.capacity}
                    </td>
                    <td>
                      {agent.enabled ? '是' : '否'} · v{agent.revision}
                    </td>
                    <td>
                      <DataEndpoints projectId={projectId} alias={agent.alias} />
                      <div className="inline-actions">
                        <button
                          type="button"
                          onClick={() => setSelected({ id: agent.id, tab: 'settings' })}
                        >
                          詳情與探測
                        </button>
                        {agent.connectionMode === 'outbound' && (
                          <button
                            type="button"
                            onClick={() => setSelected({ id: agent.id, tab: 'credentials' })}
                          >
                            憑證管理
                          </button>
                        )}
                        <button type="button" onClick={() => onRequestReview(agent)}>
                          送交覆核
                        </button>
                        <button
                          type="button"
                          className="danger"
                          disabled={deletingId === agent.id}
                          onClick={() => remove(agent)}
                        >
                          {deletingId === agent.id ? '刪除中…' : '刪除'}
                        </button>
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>

      {selected && (
        <UpstreamAgentDetail
          key={`${selected.id}:${selected.tab}`}
          client={client}
          workspaceId={workspaceId}
          projectId={projectId}
          agentId={selected.id}
          initialTab={selected.tab}
          onClose={() => setSelected(null)}
          onUpdated={() => setVersion((v) => v + 1)}
          onRequestReview={onRequestReview}
        />
      )}

      {creating && (
        <CreateUpstreamModal
          client={client}
          workspaceId={workspaceId}
          projectId={projectId}
          onClose={() => setCreating(false)}
          onCreated={(created) => {
            setCreating(false);
            setVersion((v) => v + 1);
            setSelected({
              id: created.id,
              tab: created.connectionMode === 'outbound' ? 'credentials' : 'settings',
            });
          }}
        />
      )}
    </main>
  );
}
