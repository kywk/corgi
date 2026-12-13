import { useEffect, useState } from 'react';
import { Button, ChangeSummary, DataTable, EmptyState, Notice, Stepper } from '@agent-gateway/ui';
import { AdminError } from '../api';
import { DateTime, Panel, TextField, useAdminAction } from '../components';
import { canApply, prepareApply, unfinished } from './providers-api';
import type { Apply, Observation, Operations, Preview, Result, Target } from './providers-api';
import { RudyEntry } from '../rudy/rudy-context';
import { useUnsavedChanges } from '../unsaved-changes';
import type { Provider } from '../workbench/workbench-api';

export function ConnectionSteps({ step, complete = false }: { step: number; complete?: boolean }) {
  return <Stepper current={String(step)} steps={['選來源', '設定連線', '確認清冊與選模型', '核對並套用'].map((label, index) =>
    ({ label, id: String(index + 1), complete: complete || index + 1 < step }))} />;
}

const kinds = { agent: '公司 Agent', assignment: '專案分配', user: '未結案任務使用者', grant: '團隊授權', rudy: 'Rudy 客服綁定' };
const status = { succeeded: '成功', failed: '失敗', conflict: '衝突', not_executed: '未執行' };
const reasons: Record<string, string> = {
  preview_expired: '預檢已過期', version_conflict: '模型版本已變更', impact_changed: '依賴或授權已改變',
  idempotency_conflict: '操作鍵與內容不符', model_unavailable: '請修復連線並更新清冊',
  not_found: '預檢項目不存在', forbidden: '請核對身分、權限及可見範圍',
};
const state = (enabled: boolean) => enabled ? '啟用' : '停用';

function Impact({ item }: { item: Observation }) {
  return <li><strong>{item.model_id}</strong> · {item.present ? '清冊內' : '清冊外'} · 觀察版本 {item.observed_version}
    {!item.impact_complete ? <Notice message="部分影響未知，無法套用。請洽有完整讀權的管理者。" />
      : !item.can_apply ? <Notice message="目前不可套用，請檢查來源及權限。" />
      : !item.dependencies?.length ? ' · 無依賴' : null}
    <ul>{item.dependencies?.map((d, i) => <li key={i}>{kinds[d.kind]}
      {d.workspace_id && ' · Workspace ' + d.workspace_id}{d.project_id && ' · Project ' + d.project_id}
      {d.agent_id && ' · Agent ' + d.agent_id}{d.user_id && ' · 使用者 ' + d.user_id}
    </li>)}</ul>
  </li>;
}

type Model = Target & { present: boolean };
type Outcome = Result & { enabled: boolean };
export function ProviderModels({ provider, operations, models, eligible, workspace, reasonCode, canPreview, writable, busy, refresh, editHref, evidence }: {
  provider: Provider; operations: Operations; models: Model[]; eligible?: Set<string>; workspace?: string;
  reasonCode?: string; canPreview: boolean; writable: boolean; busy: boolean; refresh: () => void; editHref: string; evidence: string;
}) {
  const action = useAdminAction();
  const [query, setQuery] = useState('');
  const [selected, setSelected] = useState<string[]>([]);
  const [review, setReview] = useState<{ preview: Preview; evidence: string }>();
  const [pending, setPending] = useState<Apply>();
  const [results, setResults] = useState<Outcome[]>([]);
  const [retry, setRetry] = useState<Target[]>([]);
  const [expired, setExpired] = useState(false);
  const preview = review?.preview;
  const stale = Boolean(review && review.evidence !== evidence);
  useEffect(() => {
    if (stale) setExpired(true);
  }, [stale]);
  useUnsavedChanges(Boolean(selected.length || pending || preview));
  useEffect(() => {
    if (!preview) return;
    const timer = window.setTimeout(() => setExpired(true), Math.max(0, Date.parse(preview.expires_at) - Date.now()));
    return () => window.clearTimeout(timer);
  }, [preview]);
  const locked = busy || action.busy || Boolean(pending);
  const filtered = models.filter(m => m.model_id.toLowerCase().includes(query.trim().toLowerCase()));
  const all = filtered.length > 0 && filtered.every(m => selected.includes(m.model_id));
  const combined = [...new Set([...selected, ...filtered.map(m => m.model_id)])];
  const confirmed = (row: Outcome) => models.some(model => model.model_id === row.model_id && model.enabled === row.enabled);
  const done = results.length > 0 && results.every(row => row.status === 'succeeded' && confirmed(row)) && !pending && !busy;
  function select(ids: string[]) {
    setSelected(ids);
    setReview(undefined);
    setResults([]);
    setRetry([]);
    action.reset();
  }
  function check(items: Target[]) {
    setReview(undefined);
    void action.run(async () => {
      const preview = await operations.preview(provider.id, items);
      setExpired(false);
      setReview({ preview, evidence });
    });
  }
  function apply(body: Apply) {
    // A lost response may follow a partial commit. Replay the exact request until its outcome is known.
    setPending(body);
    setReview(undefined);
    void action.run(async () => {
      const items = await operations.apply(provider.id, body);
      setPending(undefined);
      const outcomes = items.map((item, index) => ({ ...item, enabled: body.items[index].enabled }));
      setResults(previous => [...previous.filter(row => row.status === 'succeeded'), ...outcomes]);
      setRetry(unfinished(body.items, items));
      setSelected([]);
      refresh();
    });
  }
  const lost = action.failure instanceof AdminError && [401, 403, 404].includes(action.failure.status);
  const target = preview?.items[0]?.enabled;
  return <Panel title={'模型清冊 · ' + provider.id}>
    <div className="ag-stack provider-catalog">
      {canPreview && models.length > 0 && <ConnectionSteps step={preview || pending || results.length ? 4 : 3} complete={done} />}
      <p>首次探索的模型預設全域啟用。重新同步保留人工啟停設定。全域變更會影響所有已授權團隊，不會自動授權 Workspace。</p>
      {workspace && <p>Workspace {workspace} · {eligible ? '可選狀態依團隊模型清單顯示' : '模型可選狀態未知，需有團隊 Agent 寫入權並成功查詢'}</p>}
      <TextField type="search" label="搜尋模型 ID" value={query} onChange={e => setQuery(e.currentTarget.value)} />
      {canPreview && <div className="ag-actions">
        <Button disabled={locked || !filtered.length || (!all && combined.length > 100)}
          onClick={() => select(all ? selected.filter(id => !filtered.some(m => m.model_id === id)) : combined)}>
          {all ? '取消選取搜尋結果' : '全選搜尋結果'}</Button>
        <Button disabled={locked || !selected.length} onClick={() => select([])}>清除選取</Button>
        <span role="status">已選 {selected.length} / 100（含搜尋外）</span>
      </div>}
      {filtered.length ? <DataTable caption="Provider 模型清冊" className="provider-list">
        <thead><tr><th>來源 / 模型</th><th>最近成功清冊</th><th>全域設定</th>{eligible && <th>團隊可選</th>}</tr></thead>
        <tbody>{filtered.map(model => {
          const id = model.model_id;
          const checked = selected.includes(id);
          const reason = !model.present ? 'model_not_in_catalog' : !model.enabled ? 'model_disabled' : reasonCode;
          return <tr key={id}>
            <th scope="row"><label className="admin-check">{canPreview && <input type="checkbox" checked={checked}
              disabled={locked || (!checked && selected.length >= 100)}
              onChange={() => select(checked ? selected.filter(value => value !== id) : [...selected, id])} />}
              <code>{provider.id} / {id}</code></label></th>
            <td data-label="最近成功清冊">{model.present ? '有回報' : '未包含'}</td>
            <td data-label="全域設定">{state(model.enabled)}
              {reason && <RudyEntry source={{ providerId: provider.id, modelId: id, reasonCode: reason }} />}</td>
            {eligible && <td data-label="團隊可選">{eligible.has(id) ? '可選' : '不可選'}</td>}
          </tr>;
        })}</tbody>
      </DataTable> : <EmptyState heading="h3" title={models.length ? '沒有符合的模型' : '清冊尚無模型'} />}
      {canPreview && !preview && !pending && selected.length > 0 && <div className="ag-actions">
        {[true, false].map(enabled => <Button key={String(enabled)} disabled={locked}
          onClick={() => check(selected.map(model_id => ({ model_id, enabled })))}>預檢{state(enabled)} {selected.length} 個模型</Button>)}
      </div>}
      {action.error && <Notice message={action.error} />}
      {preview && canPreview && <div className="ag-stack" aria-live="polite">
        <ChangeSummary target={provider.name + ' / ' + provider.id} scope="全平台"
          changes={preview.items.map(item => ({ id: item.model_id, label: item.model_id,
            before: state(item.current_enabled), after: state(item.enabled) }))}
          impact={stale || expired ? '請重新查詢依賴' : <ul>{preview.items.map(item => <Impact key={item.model_id} item={item} />)}</ul>} />
        <p>預檢有效至 <DateTime value={preview.expires_at} />。套用不會發送推論請求。</p>
        {(expired || stale) && <Notice message="預檢已過期或資料已變更，請重新預檢。" />}
        <div className="ag-actions">
          {writable ? <Button disabled={locked || stale || expired || !canApply(preview, Date.now())}
            variant={target ? 'primary' : 'danger-outline'} onClick={() => {
              if (canApply(preview, Date.now())) apply(prepareApply(preview));
              else setExpired(true);
            }}>確認{target ? '啟用' : '停用'} {preview.items.length} 個模型</Button> : <span>僅可預檢，套用需要全域設定寫入權。</span>}
          <Button disabled={locked} onClick={() => check(preview.items.map(({ model_id, enabled }) => ({ model_id, enabled })))}>重新預檢</Button>
          <Button disabled={locked} onClick={() => setReview(undefined)}>返回選取</Button>
        </div>
      </div>}
      {pending && !action.busy && writable && <div>
        <Notice message="部分項目可能已提交。請確認身分及權限後以原鍵重送，離頁會失去本次操作鍵。" />
        <Button disabled={busy} onClick={() => apply(pending)}>以原鍵重送並查回結果</Button>
      </div>}
      {results.length > 0 && canPreview && !lost && <div role="status">
        <h3>逐項執行結果</h3>
        <ul>{results.map(row => <li key={row.model_id}>{provider.id} / {row.model_id} · {state(row.enabled)} · {status[row.status]}
          {row.status === 'succeeded' && (busy ? '（待讀回）' : confirmed(row) ? '（已讀回）' : '（目前設定已不同，請重新確認）')}
          {row.version && ' v' + row.version}{row.replayed && '（原鍵查回）'}
          {row.reason_code && ' · ' + (reasons[row.reason_code] ?? row.reason_code)}
        </li>)}</ul>
        {retry.length > 0 && !preview && writable && <div className="ag-actions">
          <Button disabled={locked} onClick={() => check(retry)}>重新預檢 {retry.length} 個未完成項目</Button>
          <a href={editHref}>修正服務設定</a>
        </div>}
      </div>}
    </div>
  </Panel>;
}
