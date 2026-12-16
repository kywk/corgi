import { useCallback, useEffect, useState } from 'react';
import { Button, Field } from '@agent-gateway/ui';
import { ReadFeedback, useAdminRead } from '../components';
import { candidatePin, dependencies, selection, states, trialBody } from './reviews';
import type { Candidate, DispatchPolicy, Item, Review, TrialChoice } from './reviews';
import type { Trial, Workflow } from './workflow';

export function Reason({ flow, id }: { flow: Workflow; id: string }) {
  return <Field label="處理理由（必填）">{control => <textarea {...control} value={flow.notes[id] ?? ''}
    onChange={e => flow.edit(id, e.target.value)} />}</Field>;
}

function manage(item: Item) {
  return item.kind === 'agent' || item.kind === 'retirement' ? 'binding.manage' : 'resource.manage';
}

export function readiness(item: Item, items: Item[], enable: boolean, flow: Workflow,
  batch: Item[] = [], resolved = new Map<string, string>()) {
  const cached = resolved.get(item.itemId);
  if (cached !== undefined) return cached;
  resolved.set(item.itemId, '相依阻擋 · 循環參照');
  const result = checkReady();
  resolved.set(item.itemId, result);
  return result;

  function checkReady(): string {
    if (item.status !== 'testing' || item.kind === 'namespace') return states[item.status];
    if ((enable || item.kind === 'retirement') && !flow.can(manage(item))) return '缺少管理權限';
    const run = flow.runs[item.itemId]?.trial;
    if (!item.evidenceId || (item.evidenceExpiresAt && Date.parse(item.evidenceExpiresAt) <= Date.now()) || (run && (run.status === 'testing' ||
      (run.evidenceId === item.evidenceId && Date.parse(run.expiresAt ?? '') <= Date.now())))) return '需重新試跑';
    for (const id of dependencies(item, items)) {
      const dep = items.find(i => i.itemId === id);
      if (!dep || dep.status === 'enabled' || (!enable && dep.status === 'approved')) continue;
      if (!batch.includes(dep) || readiness(dep, items, enable, flow, batch, resolved))
        return '相依阻擋 · ' + dep.name;
    }
    return '';
  }
}

type Props = { item: Item; flow: Workflow; review: Review; candidate?: Candidate; policyRevision?: number };
type DispatchProps = Pick<Props, 'item' | 'review' | 'flow'>;

function dispatchChoice({ item, review, flow }: DispatchProps) {
  const key = item.itemId + ':' + item.revision;
  const approved = review.history?.find(e => e.target === 'item' && e.action === 'approve' &&
    e.itemId === item.itemId && e.revision + 1 === item.revision && e.evidenceId === item.evidenceId)?.dispatchPolicy;
  return { key, locked: !!approved, value: approved ?? flow.policies[key] ?? 'require-online' };
}

function DispatchField(props: DispatchProps) {
  const { key, locked, value } = dispatchChoice(props);
  return <Field label={props.item.name + ' 派工政策' + (locked ? '（沿用首審）' : '')}>{control =>
    <select {...control} disabled={locked} value={value} onChange={e => {
      const policy = e.target.value as DispatchPolicy;
      props.flow.setPolicies(previous => ({ ...previous, [key]: policy }));
    }}>
      <option value="require-online">僅在線時接受任務</option>
      <option value="allow-queue">離線或狀態未知時也允許排隊</option>
    </select>}</Field>;
}

export function approvalFields(item: Item, review: Review, flow: Workflow) {
  return { evidenceId: item.evidenceId, ...(item.kind === 'agent' && {
    dispatchPolicy: dispatchChoice({ item, review, flow }).value,
  }) };
}

export function Decisions({ item, flow, review, candidate, policyRevision }: Props) {
  const [owner, setOwner] = useState('');
  const [clients, setClients] = useState('');
  const [confirmed, confirm] = useState(false);
  const { status, kind, itemId } = item;
  const reason = flow.notes[itemId]?.trim();
  const start = status === 'pending_review' || status === 'submitted';
  const reviewing = status === 'reviewing' || status === 'testing';
  const assign = kind === 'namespace' && flow.can('resource.manage') && (status === 'pending_review' || status === 'reviewing');
  const derive = candidate && reviewing && (kind === 'agent' ||
    ((kind === 'skill' || kind === 'harness') && flow.can('resource.manage') && flow.can('resource.export')));
  const submitters = [...new Set(clients.split(/[,，\s]+/).filter(Boolean))];
  const valid = /^[a-zA-Z0-9][a-zA-Z0-9_.:-]{0,127}$/.test(owner.trim()) &&
    submitters.every(id => /^ac_[A-Za-z0-9_-]{1,125}$/.test(id));
  function decide(action: string, extra = {}) {
    void flow.decide([{ ...selection(item), action, reason, ...extra }], itemId);
  }
  const blocked = readiness(item, review.items, false, flow);
  const activation = readiness(item, review.items, true, flow);
  return <>
    {kind !== 'namespace' && flow.can('registration.test') &&
      (reviewing || status === 'approved' || status === 'disabled') && <TrialPanel item={item} flow={flow} candidate={candidate} policyRevision={policyRevision} />}
    {flow.can('registration.decide') && (start || reviewing || status === 'rejected') && <section className="ag-stack">
      <h3>審核決策</h3>
      <Reason flow={flow} id={itemId} />
      {assign && <>
        <Field label="Namespace 負責人 ID">{control => <input {...control} value={owner} onChange={e => setOwner(e.target.value)} />}</Field>
        <Field label="允許提交與引用的 Access Client ID（以逗號分隔）">{control =>
          <input {...control} value={clients} placeholder={review.accessClient} onChange={e => setClients(e.target.value)} />}</Field>
        <p>指派後立即啟用。授權 {submitters.length} 個消費端，留空不授權。</p>
        <Button disabled={!reason || !valid} onClick={() => decide('assign_namespace', { ownerId: owner.trim(), submitters })}>指派 Namespace</Button>
      </>}
      {derive && <details><summary>建立受管草稿</summary>
        <p>從 {candidate.candidateId} r{candidate.candidateRevision} 衍生，保留共用版本與原文。
          {kind === 'agent' ? '只記錄專案配置，仍須重新試跑。' : '消費端須重新宣告受管版本。'}</p>
        <p>候選權限 · {candidate.permissions.join('、') || '無'}。待補 · {candidate.missing.join('、') || '無'}。</p>
        <label className="admin-check"><input type="checkbox" checked={confirmed} onChange={e => confirm(e.target.checked)} />已確認版本差異與權限</label>
        <Button disabled={!reason || !confirmed} onClick={() => decide('derive', candidatePin(candidate))}>儲存草稿</Button>
      </details>}
      <div className="review-actions">
        {start && <Button disabled={!reason} onClick={() => decide('review')}>開始審核</Button>}
        {status === 'rejected' && <Button disabled={!reason} onClick={() => decide('reopen')}>重新開案</Button>}
        {reviewing && <>
          <Button disabled={!reason} onClick={() => decide('request_changes')}>要求修改</Button>
          <Button disabled={!reason} onClick={() => decide('reject')}>拒絕</Button>
        </>}
      </div>
      {status === 'testing' && <>
        {kind === 'agent' && <DispatchField item={item} review={review} flow={flow} />}
        <p>作者不得自審。高風險項目由另一位具名管理者使用同一證據覆核。{blocked || activation}</p>
        {candidate && <p>核准時會核對所選候選與證據。更換配置請先重跑。</p>}
        <div className="review-actions">
          <Button disabled={!reason || !!blocked || !!candidate?.missing.length}
            onClick={() => decide('approve', { ...approvalFields(item, review, flow), ...(candidate && candidatePin(candidate)) })}>
            {kind === 'retirement' ? '核准退役' : '核准並視政策送交覆核'}</Button>
          {kind !== 'retirement' && flow.can(manage(item)) && <Button variant="primary"
            disabled={!reason || !!activation || !!candidate?.missing.length}
            onClick={() => decide('approve_and_enable', { ...approvalFields(item, review, flow), ...(candidate && candidatePin(candidate)) })}>核准並啟用</Button>}
        </div>
      </>}
    </section>}
  </>;
}

function executeTrial(flow: Workflow, choices: TrialChoice[]) {
  const body = trialBody(choices);
  if (!body) return;
  return flow.send<Trial>(flow.path + '/test', body, trial => {
    for (const { item, candidate, policyRevision } of choices) {
      flow.remember(item.itemId, { trial, candidate: candidate.candidateId + ' r' + candidate.candidateRevision, policy: policyRevision });
    }
    return { messages: choices.map(({ item }) => {
      const result = trial.results?.find(r => r.itemId === item.itemId);
      return item.name + ' · ' + (result?.passed ? (trial.status === 'passed' ? '試跑通過' : '單項通過，整批未取得證據') :
        result ? '試跑失敗' : trial.status === 'testing' ? '試跑中' : '未提供單項結果');
    }) };
  });
}

export function BatchTrial({ flow }: { flow: Workflow }) {
  const { planned, plan } = flow;
  if (!planned.length) return null;
  const body = trialBody(planned);
  return <section>
    <h3>批次試跑（{planned.length}）</h3>
    {planned.map(({ item, candidate, policyRevision }) =>
      <p key={item.itemId}>{item.name} r{item.revision} · {candidate.candidateId} r{candidate.candidateRevision} · 政策 v{policyRevision}
        <Button onClick={() => plan(planned.filter(c => c.item !== item))}>移除 {item.name}</Button></p>)}
    {!body && <p>政策版號不一致，請移除舊版並重新預覽。</p>}
    <Button disabled={!body} onClick={() => executeTrial(flow, planned)}>執行批次隔離試跑</Button>
  </section>;
}

function TrialPanel({ item, flow, candidate, policyRevision }: Omit<Props, 'review'>) {
  const { request, path, runs, remember, refresh } = flow;
  const last = runs[item.itemId];
  const run = last?.trial.status === 'testing' ? last : undefined;
  const trialId = run?.trial.trialId;
  const polling = run?.trial.status === 'testing';
  const progress = useAdminRead(useCallback((signal: AbortSignal) =>
    request<Trial>(path + '/trials/' + encodeURIComponent(trialId!), { signal }), [request, path, trialId]), 2500, polling);
  useEffect(() => {
    const trial = progress.data;
    if (run && trial && trial.trialId === trialId && trial.status !== 'testing') {
      remember(item.itemId, { ...run, trial });
      refresh();
    }
  }, [run, trialId, progress.data, item.itemId, remember, refresh]);
  const choice = candidate && policyRevision !== undefined ? { item, candidate, policyRevision } : undefined;
  const disabled = !choice || !trialBody([choice]) || polling;
  return <section>
    <h3>隔離試跑</h3>
    <p>使用替身工具檢查組合。</p>
    {run && <p role="status">{run.candidate} · 政策 v{run.policy} · {trialId} · 試跑中</p>}
    {progress.failure != null && <ReadFeedback resource={progress} label="試跑結果" />}
    {!candidate ? <p>請先預覽並選取候選。</p> :
      !Number.isSafeInteger(policyRevision) || !policyRevision || policyRevision < 1 ?
        <p>預覽未回傳有效政策版號，請重新載入。</p> : <p>預覽政策 v{policyRevision}</p>}
    <div className="review-actions">
      <Button disabled={disabled} onClick={() => choice && flow.plan([
        ...flow.planned.filter(c => c.item.itemId !== item.itemId), choice,
      ])}>加入批次試跑</Button>
      <Button variant="primary" disabled={disabled} onClick={() => choice && executeTrial(flow, [choice])}>執行隔離試跑</Button>
    </div>
  </section>;
}

export function Batch({ review, flow }: { review: Review; flow: Workflow }) {
  const [enable, setEnable] = useState(false);
  const { checked, check } = flow;
  const selected = review.items.filter(i => checked.includes(i.itemId));
  const resolved = new Map<string, string>();
  const reasonFor = (i: Item) => readiness(i, review.items, enable, flow, selected, resolved);
  const eligible = selected.filter(i => !reasonFor(i));
  const count = selected.filter(i => reasonFor(i).startsWith('相依')).length;
  const reason = flow.notes.batch?.trim();
  return <details>
    <summary>批次決策（已選 {selected.length}）</summary>
    <label className="admin-check"><input type="checkbox" checked={enable}
      onChange={e => setEnable(e.target.checked)} />核准後一併啟用</label>
    {review.items.filter(i => i.kind !== 'namespace' && i.kind !== 'retirement').map(i =>
      <label className="admin-check" key={i.itemId}><input type="checkbox" checked={checked.includes(i.itemId)}
        onChange={e => check(e.target.checked ? [...checked, i.itemId] : checked.filter(id => id !== i.itemId))} />
        {i.name} r{i.revision} · {reasonFor(i) || i.evidenceId}</label>)}
    {eligible.filter(i => i.kind === 'agent').map(i =>
      <DispatchField key={i.itemId} item={i} review={review} flow={flow} />)}
    <p>可執行 {eligible.length} · 跳過 {selected.length - eligible.length}（相依阻擋 {count}）。逐項重驗證據及覆核資格。</p>
    <Reason flow={flow} id="batch" />
    <Button disabled={!reason || !eligible.length} onClick={() => flow.decide(eligible.map(i => ({
      ...selection(i), action: enable ? 'approve_and_enable' : 'approve', ...approvalFields(i, review, flow), reason,
    })), 'batch')}>確認批次{enable ? '核准並啟用' : '核准'}</Button>
  </details>;
}
