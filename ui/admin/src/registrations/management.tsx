import { useCallback, useState } from 'react';
import { Button, Field, TaskStatusBadge } from '@agent-gateway/ui';
import { adminResources } from '../api';
import { ReadFeedback, useAdminRead } from '../components';
import { scopedHref } from '../routes';
import { Reason } from './decisions';
import type { Impact, Item, Preview, Review } from './reviews';
import { states } from './reviews';
import type { Workflow } from './workflow';

const actions = {
  enable: '啟用', disable: '停用', retire: '退役', revoke: '緊急撤銷',
  set_default: '指定標準協定預設配給', clear_default: '清除標準協定預設配給',
};
type Action = keyof typeof actions;
const effects: Record<Action, string> = {
  enable: '重新驗證政策、相依、試跑證據和覆核資格後啟用。',
  disable: '停止接受新工作，重新啟用前須重驗。',
  retire: '只允許既有工作完成，退役後無法重新啟用。',
  revoke: '撤銷後不可恢復。將阻擋新工作並要求取消排隊及中止執行，實際結果請逐項追蹤。',
  set_default: '標準協定將使用此版。若已有預設配給，請先清除原預設。',
  clear_default: '清除後，未指定配給的標準協定新工作將被拒絕，直到再次指定。',
};
export function allowedActions(item: Item): Action[] {
  if (item.kind === 'namespace' || item.kind === 'retirement') return [];
  switch (item.status) {
    case 'approved': return ['enable'];
    case 'enabled': {
      const options: Action[] = ['disable', 'retire', 'revoke'];
      if (item.kind === 'agent') {
        if (item.isDefault) options.push('clear_default');
        else if (item.isDefault === false && !item.defaultBinding) options.push('set_default');
      }
      return options;
    }
    case 'disabled': return ['enable', 'retire', 'revoke'];
    case 'retired': return ['revoke'];
    default: return [];
  }
}

export function managedVersion(item: Item, preview: Preview) {
  if (item.kind === 'agent' && item.bindingId && item.bindingRevision)
    return { collection: 'bindings', id: item.bindingId, revision: item.bindingRevision };
  if (item.kind === 'skill' || item.kind === 'harness') {
    const candidates = preview.candidates.filter(c => c.itemId === item.itemId && c.candidateId === item.suggestion);
    if (candidates.length === 1) return {
      collection: 'resources', id: candidates[0].candidateId, revision: candidates[0].candidateRevision,
    };
  }
}

export function ImpactSummary({ impact, flow }: { impact: Impact; flow: Workflow }) {
  const tasks = impact.tasks ?? [];
  return <div>
    <p>配給 · {impact.bindings.map(b => b.bindingId + ' r' + b.bindingRevision).join('、') || '無'}</p>
    {Object.entries({ Project: impact.projects, 消費端: impact.clients, '目標與群組成員': impact.targets })
      .map(([key, values]) => <p key={key}>{key} · {values?.join('、') || '無可見資料'}</p>)}
    <p>關聯任務（{tasks.length}）</p>
    {tasks.map(id => <Task key={id} id={id} flow={flow} />)}
  </div>;
}

function Task({ id, flow }: { id: string; flow: Workflow }) {
  const [enabled, setEnabled] = useState(false);
  const { scope, request, can } = flow;
  const read = useAdminRead(useCallback((signal: AbortSignal) =>
    adminResources(request).task(id, signal, scope), [id, request, scope]), undefined, enabled);
  if (!['settings.read', 'statistics.read', 'cost.read'].some(can)) return <p>{id} · 狀態未知</p>;
  return <div className="review-actions">
    <a href={scopedHref('tasks', scope, id)}>{id}</a>
    <Button disabled={read.loading} onClick={() => enabled ? read.reload() : setEnabled(true)}>查詢任務狀態</Button>
    <ReadFeedback resource={read} label="任務狀態" />
    {read.data && !read.error ? <span role="status"><TaskStatusBadge status={read.data.status} /> {read.data.reason_code}</span> : '結果未知'}
  </div>;
}

type Props = { item: Item; preview: Preview; flow: Workflow; client: string };
export function Management({ item, preview, flow, client }: Props) {
  const [action, choose] = useState<Action>();
  const [name, typeName] = useState('');
  const options = allowedActions(item);
  if (!options.length || !flow.can(item.kind === 'agent' ? 'binding.manage' : 'resource.manage')) return null;
  const target = managedVersion(item, preview);
  if (!target) return <p>無法確認核准的管理版號，請重新檢視申請。</p>;
  const { id, revision, collection } = target;
  const reason = flow.notes[item.itemId]?.trim();
  const evidenceId = item.evidenceId;
  const expired = flow.runs[item.itemId]?.trial;
  const invalid = action === 'enable' && (!evidenceId || (item.evidenceExpiresAt && Date.parse(item.evidenceExpiresAt) <= Date.now()) ||
    (expired?.evidenceId === evidenceId && Date.parse(expired.expiresAt ?? '') <= Date.now()));
  function submit(action: Action) {
    void flow.send<{ revision: number; status: Item['status']; impact: Impact }>(
      flow.root + '/' + collection + '/' + encodeURIComponent(id) + '/actions',
      { action, expectedRevision: revision, reason, ...(action === 'enable' && { evidenceId }) },
      result => ({ messages: [actions[action] + ' · ' + id + ' r' + result.revision + ' · ' + states[result.status],
        ...(action === 'revoke' ? ['撤銷不可恢復。任務中止結果待查，請展開操作歷程。'] : [])], impact: result.impact }),
      item.itemId);
  }
  return <section className="ag-stack">
    <h3>管理{collection === 'bindings' ? '配給' : '資源'} · {id} r{revision}</h3>

    <div className="review-actions">{options.map(a =>
      <Button key={a} aria-pressed={a === action} onClick={() => { choose(a); typeName(''); }}>{actions[a]}</Button>)}</div>
    {action && options.includes(action) && <div className="ag-stack">
      <strong>{client} ／ {item.name} · {id} r{revision}</strong>
      <p>{effects[action]}</p>
      <h4>可見影響範圍（預覽可能涵蓋其他版本）</h4>
      <ImpactSummary impact={preview.impact} flow={flow} />
      <Reason flow={flow} id={item.itemId} />
      {invalid && <p>請先取得有效的試跑證據。</p>}
      {action === 'revoke' && <Field label={'輸入目標名稱「' + item.name + '」確認不可恢復的撤銷'}>
        {control => <input {...control} autoComplete="off" value={name} onChange={e => typeName(e.target.value)} />}</Field>}
      <div className="review-actions"><Button onClick={() => choose(undefined)}>取消</Button>
        <Button disabled={!reason || invalid || (action === 'revoke' && name !== item.name)}
          onClick={() => submit(action)}>確認{actions[action]}</Button></div>
    </div>}
  </section>;
}

export function History({ flow, review }: { flow: Workflow; review: Review }) {
  const labels: Record<string, string> = { ...actions, review: '開始審核', approve: '核准', derive: '建立衍生草稿',
    reopen: '重開', reject: '拒絕', request_changes: '要求修改', assign_namespace: '指派 Namespace' };
  const names = new Map(review.items.map(i => [i.itemId, i.name]));
  const canTest = flow.can('registration.test');
  const events = (review.history ?? []).map(e => ({
    at: e.createdAt, actor: e.actorId,
    text: [names.get(e.itemId), labels[e.action], { item: '項目', resource: '資源', binding: '配給' }[e.target] + ' r' + e.revision,
      e.dispatchPolicy, canTest && e.evidenceId].filter(Boolean).join(' · '),
  }));
  if (canTest) for (const t of review.trials ?? []) events.push({
    at: t.createdAt, actor: t.actorId, text: '隔離試跑 · ' + t.trialId + ' · ' +
      t.results.map(r => names.get(r.itemId) + (r.passed ? ' 通過' : ' 失敗')).join('、'),
  });
  events.sort((a, b) => Date.parse(a.at) - Date.parse(b.at));
  return <details>
    <summary>操作歷程 · {review.registrationId}</summary>
    {review.submittedAt && <p>{new Date(review.submittedAt).toLocaleString('zh-TW')} · 提交申請</p>}
    <ol>{events.map((event, index) => <li key={index}>
      <time dateTime={event.at}>{new Date(event.at).toLocaleString('zh-TW')}</time> · {event.actor} · {event.text}
    </li>)}</ol>
    <p>目前版本與最近處理人</p>
    {review.items.map(i => <p key={i.itemId}>{i.name} r{i.revision} · {states[i.status]} · {i.assignee || '未提供'}
      {i.bindingId && ' · ' + i.bindingId + ' r' + i.bindingRevision} {canTest && i.evidenceId}</p>)}
    <h4>本次開啟申請後的操作</h4>
    {!flow.entries.length && <p>尚無操作。</p>}
    {flow.entries.map(entry => <details key={entry.operationId}>
      <summary>{entry.at} · {entry.actor} · {entry.messages.join('、')}</summary>
      <code>{entry.operationId}</code>
      {entry.impact && <ImpactSummary flow={flow} impact={entry.impact} />}
    </details>)}
    {flow.can('audit.read') ? <a href={scopedHref('audit', flow.scope)}>查詢專案稽核紀錄</a> : <p>完整稽核紀錄請洽稽核人員。</p>}
  </details>;
}
