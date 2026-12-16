import { useCallback, useLayoutEffect, useRef, useState } from 'react';
import { Button, EmptyState, Notice, StatusBadge } from '@agent-gateway/ui';
import { AdminError } from '../api';
import type { AdminRequest } from '../api';
import { Panel, ReadFeedback, useAdminRead } from '../components';
import { LastSubmission } from './instances';
import { allowedActions, History, ImpactSummary, Management } from './management';
import { Batch, BatchTrial, Decisions } from './decisions';
import type { Workflow } from './workflow';
import type { Candidate, Preview } from './reviews';
import { dependencies, selection, blockers, kinds, needsMe, reference, states } from './reviews';
import type { Item, Review } from './reviews';

type Props = { flow?: Workflow; review: Review; actor: string; preview?: AdminRequest; path: string; onAccessLost: () => void };

function Label({ item }: { item: Item }) {
  return <>{item.name} · r{item.revision} <StatusBadge tone={item.error ? 'danger' :
    item.status === 'enabled' ? 'success' : 'neutral'}>{states[item.status]}</StatusBadge></>;
}

export function ReviewDetail({ flow, review, actor, preview, path, onAccessLost }: Props) {
  const { items, accessClient, submittedAt } = review;
  const [id, select] = useState(() => (items.find(i => needsMe(i, actor)) ?? items[0])?.itemId);
  const selected = items.find(i => i.itemId === id) ?? items[0];
  const heading = useRef<HTMLHeadingElement>(null);
  function open(item: Item) {
    select(item.itemId);
    requestAnimationFrame(() => {
      heading.current?.focus({ preventScroll: true });
      heading.current?.scrollIntoView({ block: 'nearest' });
    });
  }
  if (!selected) return <EmptyState title="這份申請沒有可見的項目" text="請向 Workspace 管理者確認項目權限。" />;
  const canReadBody = !flow || flow.can('resource.export');
  const agents = items.filter(i => i.kind === 'agent');
  const reasons = blockers(review);
  const dependents = items.filter(item => dependencies(item, items).includes(selected.itemId));
  const deps = dependencies(selected, items);
  const action = selected.actionRequired ?? selected.error?.actionRequired;
  return <>
    <Panel title={accessClient}>
      {submittedAt && <time dateTime={submittedAt}>{new Date(submittedAt).toLocaleString('zh-TW')} 提交</time>}
      <p>{agents.length} 項需求，已啟用 {agents.filter(i => i.status === 'enabled').length} 項，
        已核准 {agents.filter(i => i.status === 'approved').length} 項。共 {items.length} 個申請項目。</p>
      {reasons.length > 0 && <p>尚需確認 · {reasons.join('、')}</p>}
    </Panel>
    {flow && <History flow={flow} review={review} />}
    <div className="review-columns">
      <Panel title="需求與相依資源">
        {flow?.can('registration.test') && <fieldset disabled={flow.busy}><BatchTrial flow={flow} /></fieldset>}
        {flow?.can('registration.decide') && <fieldset disabled={flow.busy}><Batch flow={flow} review={review} /></fieldset>}
        <div className="review-index">{items.map(item => <Button key={item.itemId}
          aria-pressed={selected === item} onClick={() => open(item)}>
          <span>{kinds[item.kind]} · <Label item={item} />
            {needsMe(item, actor) && <strong> 需我處理</strong>}</span>
        </Button>)}</div>
      </Panel>
      <Panel title={selected.name} headingRef={heading}>
        <div className="ag-stack" key={selected.itemId}>
          <div>{kinds[selected.kind]} · <Label item={selected} /> <code>{selected.itemId}</code></div>
          <div>{action === 'admin' ? '管理者處理' : action === 'consumer' ? '消費端處理' :
            action === 'none' ? '無需處理' : '未提供處理角色'} · {selected.assignee ?? '未指定處理人'}</div>
          {selected.error && <div>
            <Notice message={selected.error.message} />
            {selected.error.reasons?.join('、')} <code>{selected.error.code} · {selected.error.traceId}</code>
            {selected.error.retryAfter !== undefined && <p>{selected.error.retryAfter} 秒後可重試</p>}
          </div>}
          {!!deps.length && <div><h3>相依項目</h3>
            {deps.map(id => {
              const item = items.find(i => i.itemId === id);
              return item ? <Button key={id} onClick={() => open(item)}><span><Label item={item} /></span></Button>
                : <p key={id}>{id} · 未提供相依明細</p>;
            })}
          </div>}
          {!!dependents.length && <div><h3>受影響項目（{dependents.length}）</h3>
            {dependents.map(item => <Button key={item.itemId} onClick={() => open(item)}><span><Label item={item} /></span></Button>)}
          </div>}
          <section>
            <h3>配給與權限</h3>
            {selected.bindingId && <p>配給 {selected.bindingId} · r{selected.bindingRevision}</p>}
            {selected.isDefault !== undefined && <p>標準協定預設配給 · {selected.isDefault ? '此版本' :
              selected.defaultBinding ? selected.defaultBinding.bindingId + ' r' + selected.defaultBinding.bindingRevision + '（其他版本）' : '尚未指定'}</p>}
            {selected.suggestion && <p>建議 · {selected.suggestion}</p>}
            {flow?.can('registration.test') && selected.evidenceId && <p>試跑證據 <code>{selected.evidenceId}</code></p>}
            {selected.requirement ? <Requirement data={canReadBody ? selected.requirement : { ...selected.requirement, inputSchema: undefined, outputSchema: undefined }} /> :
              selected.kind === 'agent' && <p>未提供需求與工具清單。</p>}
          </section>
          <VersionText item={canReadBody ? selected : { ...selected, content: undefined, previousContent: undefined }} />
          {flow?.can('registration.test') && selected.kind !== 'namespace' &&
            <TrialResults review={review} item={selected} />}
          <fieldset disabled={flow?.busy} key={flow?.epoch}>
            <Controls item={selected} review={review} path={path} request={preview} flow={flow} onAccessLost={onAccessLost} />
          </fieldset>
        </div>
      </Panel>
    </div>
  </>;
}

function TrialResults({ review, item }: { review: Review; item: Item }) {
  const trials = review.trials?.flatMap(t => t.results.filter(r => r.itemId === item.itemId).map(result => ({ ...t, result })));
  return <section>
    <h3>試跑結果</h3>
    {!trials?.length ? <p>尚無可見的試跑紀錄。</p> : <>
      <p>隔離環境使用替身工具。僅顯示已保存的驗證結果，輸入與輸出不公開。</p>
      {trials.map(({ trialId, actorId, createdAt, status, expiresAt, evidenceId, result: r }) =>
        <details key={trialId} open={trialId === trials[0].trialId}>
          <summary>{new Date(createdAt).toLocaleString('zh-TW')} · {r.passed ? '單項通過' : '單項失敗'} · {r.candidateId} r{r.candidateRevision}</summary>
          <p>{actorId} · {trialId} · 試跑時項目 r{r.itemRevision} · 政策 v{r.policyRevision}</p>
          <p>已驗證 {r.verifiedCases} 筆案例紀錄{r.missingSuites > 0 && '，缺少 ' + r.missingSuites + ' 組必要案例證據'}</p>
          {status === 'failed' && <p>整批未通過，未核發證據。請檢查配置後重跑或要求修改。</p>}
          {expiresAt && <p>{evidenceId} · {Date.parse(expiresAt) <= Date.now() ? '已過期' : '期限'} · {new Date(expiresAt).toLocaleString('zh-TW')}</p>}
        </details>)}
    </>}
  </section>;
}

function Requirement({ data }: { data: NonNullable<Item['requirement']> }) {
  return <>
    <p>{data.required === false ? '選用' : '必要'}需求 · {data.name}</p>
    {data.preferredAgent && <p>偏好 Agent · {data.preferredAgent}</p>}
    {data.bindingId && <p>指定配給 · {data.bindingId} r{data.bindingRevision}</p>}
    <dl>{Object.entries({
      '必要能力': data.requiredCapabilities, '必要工具': data.requiredTools,
      '必要 Skill': data.requiredSkills?.map(reference), '選用 Skill': data.optionalSkills?.map(reference),
      Harness: data.harnesses?.map(reference),
    }).map(([label, values]) => <div key={label}><dt>{label}</dt><dd>{values?.join('、') || '未指定'}</dd></div>)}</dl>
    {Object.entries({ '輸入契約': data.inputSchema, '輸出契約': data.outputSchema }).map(([label, schema]) =>
      schema !== undefined && <details key={label}><summary>{label}</summary><pre tabIndex={0}>{JSON.stringify(schema, null, 2)}</pre></details>)}
  </>;
}

function Controls({ request, path, item, onAccessLost, flow, review }: {
  request?: AdminRequest; path: string; item: Item; onAccessLost: () => void; flow?: Workflow; review: Review;
}) {
  const [candidate, choose] = useState<Candidate>();
  const [enabled, setEnabled] = useState(false);
  // The frozen preview operation is read-only and takes a versioned JSON selection.
  const read = useAdminRead(useCallback((signal: AbortSignal) => request!<Preview>(path + '/preview', {
    method: 'POST', signal, body: JSON.stringify({ items: [selection(item)] }),
  }), [request, path, item]), undefined, enabled);
  const status = read.failure instanceof AdminError ? read.failure.status : undefined;
  useLayoutEffect(() => {
    if (status === 401 || status === 403 || status === 404) onAccessLost();
  }, [status, onAccessLost]);
  const { candidates = [], impact } = read.data ?? {};
  return <div className="ag-stack">
    {item.kind !== 'namespace' && (!request ? <p>未獲候選預覽權限，請洽 Workspace 管理者。</p> :
      !enabled ? <Button onClick={() => setEnabled(true)}>{allowedActions(item).length ? '預覽影響與管理版本' : '預覽候選與權限'}</Button> :
      status === 409 ? <><Notice message="設定已更新，請重新檢視差異。" /><Button onClick={flow?.refresh}>重新載入申請</Button></> :
      !read.data ? <ReadFeedback resource={read} label="候選與權限" /> : <>
    {[true, false].map(ready => {
      const group = candidates.filter(c => c.itemId === item.itemId && ((c.missing ?? []).length === 0) === ready);
      return <div key={String(ready)}><h4>{ready ? '全部符合' : '需補配置'}（{group.length}）</h4>
        {group.map(c => <p key={c.candidateId + ':' + c.candidateRevision}>{c.candidateId} r{c.candidateRevision}
          <br />權限 · {c.permissions?.join('、') || '未列出'}
          {flow && <Button aria-pressed={candidate?.candidateId === c.candidateId && candidate.candidateRevision === c.candidateRevision}
            onClick={() => choose({ ...c, missing: c.missing ?? [], permissions: c.permissions ?? [] })}>選取 {c.candidateId} r{c.candidateRevision}</Button>}
          {!ready && <><br />缺口 · {c.missing.join('、')}</>}</p>)}</div>;
    })}
    {flow && impact && item.kind === 'agent' && item.bindingId &&
      <LastSubmission key={item.itemId} flow={flow} item={item} client={review.accessClient} impact={impact} />}
    {flow && impact && <details><summary>影響範圍</summary><ImpactSummary flow={flow} impact={impact} /></details>}
    {flow && <Management flow={flow} preview={read.data} item={item} client={review.accessClient} />}
    </>)}
    {flow && status !== 409 && <Decisions key={JSON.stringify(candidate)} item={item} flow={flow} review={review} candidate={candidate} policyRevision={read.data?.policyRevision} />}
  </div>;
}

export function VersionText({ item }: { item: Item }) {
  const [full, setFull] = useState(!item.diff?.length);
  const [spaces, setSpaces] = useState(false);
  const [copied, setCopied] = useState('');
  const body = useRef<HTMLPreElement>(null);
  const top = useRef(0);
  useLayoutEffect(() => {
    if (body.current) body.current.scrollTop = top.current;
  }, [spaces, full]);
  const changes = item.diff?.map(line => line === 'version_mismatch' ? '相同版本標籤對應不同內容' :
    line.startsWith('added ') ? '無較早的啟用版 · ' + line.slice(6) : line);
  if (changes && item.previousContent && item.content) {
    changes.push(...changedLines(item.previousContent, item.content));
  }
  const text = full ? item.content : changes?.join('\n');
  const summary = [item.name + ' r' + item.revision, states[item.status], item.contentHash,
    item.bindingId && item.bindingId + ' r' + item.bindingRevision, item.suggestion].filter(Boolean).join(' · ');
  return <section>
    <h3>內容差異</h3>
    <p>{summary}</p>
    <div className="review-actions">
      <Button onClick={async () => {
        try { await navigator.clipboard.writeText(summary); setCopied('已複製摘要'); }
        catch { setCopied('無法存取剪貼簿，請手動複製。'); }
      }}>複製摘要</Button>
      <span role="status">{copied}</span>
    </div>
    {text && <>
      <div className="review-actions">
        {item.content && !!item.diff?.length && <Button onClick={() => {
          top.current = body.current?.scrollTop ?? 0;
          setFull(!full);
        }}>{full ? '查看版本差異' : '查看完整原文'}</Button>}
        <label className="admin-check"><input type="checkbox" checked={spaces} onChange={e => {
          top.current = body.current?.scrollTop ?? 0;
          setSpaces(e.target.checked);
        }} />顯示空白與換行</label>
      </div>
      <h4>{full ? '申請原文' : '版本差異'} · r{item.revision}</h4>
      <pre tabIndex={0} ref={body}>{spaces ? text.replaceAll(' ', '·').replaceAll('\t', '→').replaceAll('\r', '␍').replaceAll('\n', '↵\n') : text}</pre>
    </>}
    {!item.content && <p>未提供原文。如需檢視，請洽 Workspace 管理者確認正文權限。</p>}
    {!item.diff && <p>未提供版本差異。</p>}
    {item.diff?.length === 0 && <p>沒有差異項目。</p>}
  </section>;
}

// Trim only the shared prefix and suffix so large rewrites stay linear.
function changedLines(before: string, after: string) {
  const a = before.split('\n'), b = after.split('\n');
  let start = 0;
  while (start < a.length && a[start] === b[start]) start++;
  while (a.length > start && b.length > start && a.at(-1) === b.at(-1)) {
    a.pop();
    b.pop();
  }
  if (a.length === start && b.length === start) return ['正文相同'];
  return ['第 ' + (start + 1) + ' 行起（− 較早啟用版 ／ + 申請版）',
    ...a.slice(start).map(line => '− ' + line), ...b.slice(start).map(line => '+ ' + line)];
}
