import { useCallback, useEffect, useRef, useState } from 'react';
import { Button, Field, Notice, StatusBadge } from '@agent-gateway/ui';
import { AdminError } from './api';
import { DateTime, Panel, useAdminAction, useAdminRead } from './components';
import type { ReleaseTarget } from './enterprise/model';
import { releaseHref } from './enterprise/releases';
import { ResourceReadFeedback } from './agent-resource-content';
import { useResourceOperationKey } from './agent-resource-editor';
import { releaseTargetKey, upgradeTargetLimit } from './agent-resource-operations-api';
import type { ResourceOperationsAPI, ResourceUpgradePreview, ResourceUpgradeResult, ResourceUsageRow } from './agent-resource-operations-api';
import { ResourceTargetScope, ResourceUsagePanel } from './agent-resource-usage';
import type { ResourceUsageRead } from './agent-resource-usage';
import { describeResourceError, resourceProblemText } from './agent-resources-api';
import type { AgentResourcesAPI, ResourceProblem, ResourceVersion } from './agent-resources-api';

type UpgradeBatch = {
  to: number;
  results: ResourceUpgradeResult[];
  preview?: ResourceUpgradePreview;
  applyKey?: string;
};

const upgradeProblems: Record<string, string> = {
  not_found: '目前找不到可存取的引用目標。',
  forbidden: '目前身分無權變更此目標。',
  version_conflict: '目標的已發布設定版號已變更。',
  policy_denied: '目標的現行政策或委派設定阻擋此變更。',
  invalid_state: '目前設定或資源版本的狀態阻擋此變更。',
  resource_reference_conflict: '目標設定已有同一資源的其他版本。',
};

function blockerText(blocker: ResourceProblem) {
  const label = upgradeProblems[blocker.code];
  return label ? `${blocker.field ? `${blocker.field} · ` : ''}${label}（${blocker.code}）` : resourceProblemText(blocker);
}

function accessDenied(failure: unknown) {
  return failure instanceof AdminError && [401, 403, 404].includes(failure.status);
}

function mergeResults(previous: ResourceUpgradeResult[], next: ResourceUpgradeResult[]) {
  const replacements = new Map(next.map(result => [releaseTargetKey(result.target), result]));
  return previous.map(result => replacements.get(releaseTargetKey(result.target)) ?? result);
}

async function refreshUpgradeTargets(api: ResourceOperationsAPI, revision: number, results: ResourceUpgradeResult[]) {
  const pending = new Set(results.map(result => releaseTargetKey(result.target)));
  const latest = new Map<string, ResourceUsageRow>();
  let cursor: string | undefined;
  do {
    const page = await api.usage(revision, cursor, undefined, 200);
    for (const row of page.usage) {
      const key = releaseTargetKey(row.target);
      if (pending.delete(key)) latest.set(key, row);
    }
    cursor = page.next_cursor;
  } while (cursor && pending.size > 0);
  return latest;
}

export function ResourceUpgrade({ api, library, version, usage, fresh, canSelect }: {
  api: ResourceOperationsAPI;
  library: AgentResourcesAPI;
  version: ResourceVersion;
  usage: ResourceUsageRead;
  fresh: boolean;
  canSelect: (target: ReleaseTarget) => boolean;
}) {
  const { resource_id: id, revision: from } = version;
  const [selected, setSelected] = useState(new Map<string, ResourceUsageRow>());
  const [destination, setDestination] = useState(0);
  const [older, setOlder] = useState<{ before: number; versions: ResourceVersion[] }>();
  const [batch, setBatch] = useState<UpgradeBatch>();
  const [expiredPreview, setExpiredPreview] = useState<string>();
  const resultHeading = useRef<HTMLHeadingElement>(null);
  const upgradeHeading = useRef<HTMLHeadingElement>(null);
  const { busy, failure, reset, run } = useAdminAction();
  const operationKey = useResourceOperationKey();
  const before = older?.before;
  const versions = useAdminRead(useCallback(signal => library.versions(id, before, signal), [library, id, before]));
  const loadedVersions = accessDenied(versions.failure) ? [] : [...(older?.versions ?? []), ...(versions.data?.versions ?? [])];
  const choices = loadedVersions.filter(item => item.revision !== from && item.status === 'published');
  const validDestination = choices.some(item => item.revision === destination);
  const eligible = [...selected.values()].filter(row => canSelect(row.target));
  const results = batch?.results;
  const preview = batch?.preview;
  const pendingReceipt = Boolean(batch?.applyKey);
  const expired = Boolean(preview && preview.preview_id === expiredPreview);
  const canPreview = fresh && !busy && usage.fresh;
  const canRetry = canPreview && !pendingReceipt && (!preview || expired);

  useEffect(() => {
    if (!preview) return;
    const timer = setTimeout(() => setExpiredPreview(preview.preview_id), Math.max(0, Date.parse(preview.expires_at) - Date.now()));
    return () => clearTimeout(timer);
  }, [preview]);
  useEffect(() => { if (results) resultHeading.current?.focus(); }, [results]);

  function toggle(row: ResourceUsageRow) {
    setSelected(current => {
      const key = releaseTargetKey(row.target);
      const next = new Map(current);
      if (!next.delete(key) && next.size < upgradeTargetLimit) next.set(key, row);
      return next;
    });
  }

  function previewSelection() {
    if (!canPreview || !validDestination || !eligible.length) return;
    void run(async () => {
      const plan = await api.preview(from, destination, eligible.map(row => ({ target: row.target, expected_revision: row.target_revision })));
      setBatch({ to: destination, results: plan.results, preview: plan.results.some(result => result.status === 'ready') ? plan : undefined });
    });
  }

  function retryTargets(retry: ResourceUpgradeResult[]) {
    if (!batch || !canRetry) return;
    const eligible = retry.filter(result => result.status !== 'draft_created' && canSelect(result.target));
    if (!eligible.length) return;
    void run(async () => {
      const latest = await refreshUpgradeTargets(api, from, eligible);
      const targets = eligible.flatMap(({ target }) => {
        const row = latest.get(releaseTargetKey(target));
        return row ? [{ target: row.target, expected_revision: row.target_revision }] : [];
      });
      const plan = targets.length ? await api.preview(from, batch.to, targets) : undefined;
      const missing: ResourceUpgradeResult[] = eligible.filter(({ target }) => !latest.has(releaseTargetKey(target)))
        .map(({ target, expected_revision }) => ({ target, expected_revision, status: 'blocked', changes: [], blockers: [{ code: 'not_found' }] }));
      setBatch({ to: batch.to, results: mergeResults(batch.results, [...(plan?.results ?? []), ...missing]),
        preview: plan?.results.some(result => result.status === 'ready') ? plan : undefined });
      usage.read.reload();
    });
  }

  function apply() {
    if (!batch || !preview || !fresh || busy) return;
    if (!pendingReceipt && (!usage.fresh || !(Date.now() < Date.parse(preview.expires_at)))) {
      if (usage.fresh) setExpiredPreview(preview.preview_id);
      return;
    }
    void run(async () => {
      // An interrupted request can already have committed some drafts. Replay the same preview and key.
      const applyKey = batch.applyKey ?? operationKey(preview.preview_id);
      setBatch({ ...batch, applyKey });
      try {
        const receipt = await api.apply(preview.preview_id, applyKey);
        setBatch({ to: batch.to, results: mergeResults(batch.results, receipt.results) });
      } catch (error) {
        if (accessDenied(error)) setBatch(undefined);
        else if (error instanceof AdminError && error.code === 'invalid_state') {
          setBatch({ ...batch, applyKey: undefined });
          setExpiredPreview(preview.preview_id);
        }
        throw error;
      }
    });
  }

  function startAnotherBatch() {
    reset();
    setSelected(new Map());
    setBatch(undefined);
    upgradeHeading.current?.focus();
  }

  const hiddenResults = accessDenied(usage.read.failure) || accessDenied(failure);
  const waiting = results?.filter(result => result.status !== 'draft_created' && canSelect(result.target)) ?? [];
  const readyTotal = preview?.results.filter(result => result.status === 'ready').length ?? 0;
  const draftTotal = results?.filter(result => result.status === 'draft_created').length ?? 0;
  const blockedTotal = results?.filter(result => result.status === 'blocked').length ?? 0;
  const failureMessage = failure instanceof AdminError && failure.code === 'invalid_state' && expired
    ? '這份預覽已過期或已被其他預覽取代。請重新預覽未建立草稿的目標。'
    : failure && pendingReceipt ? '尚未收到完整回執。請重取這次套用的結果。' : failure ? describeResourceError(failure) : undefined;

  return <>
    <ResourceUsagePanel usage={usage} revision={from} selection={{ targets: selected, canSelect,
      locked: !fresh || busy || Boolean(batch), toggle }} />
    <Panel title="批次升級引用" heading="h3" headingRef={upgradeHeading}>
      <div className="ag-stack resource-upgrade">
        <p className="ag-hint">套用預覽會逐一建立發布草稿。各草稿沿用原有的預檢、覆核及發布流程。</p>
        {failureMessage ? <Notice message={failureMessage} /> : null}
        {batch && hiddenResults && !pendingReceipt ? <div><Button onClick={startAnotherBatch}>重新選取目標</Button></div> : null}
        {!batch ? <form className="ag-stack" method="post" onSubmit={event => { event.preventDefault(); previewSelection(); }}>
          <div className="resource-operation-context">來源版本 <strong>v{from} · {version.name}</strong></div>
          <ResourceReadFeedback read={versions} label="可用版本" />
          <Field label="更換為版本" required>{control => <select {...control} name="to_revision" value={destination || ''}
            disabled={busy || choices.length === 0} onChange={event => setDestination(Number(event.currentTarget.value))}>
            <option value="">選擇可引用的版本</option>
            {choices.map(item => <option key={item.revision} value={item.revision}>v{item.revision} · {item.name}</option>)}
          </select>}</Field>
          {!versions.loading && !versions.failure && choices.length === 0 && !versions.data?.next_before_revision
            ? <p className="ag-hint">目前沒有其他可引用的版本。</p> : null}
          <div className="ag-actions">
            <Button variant="primary" type="submit" disabled={!canPreview || !validDestination || !eligible.length}>預覽選取的目標</Button>
            {versions.data?.next_before_revision ? <Button disabled={busy || versions.loading || Boolean(versions.failure)} onClick={() => {
              if (versions.data?.next_before_revision) setOlder({ before: versions.data.next_before_revision, versions: loadedVersions });
            }}>載入更早的可用版本</Button> : null}
          </div>
        </form> : null}
        {batch && !hiddenResults ? <>
          <div className="resource-upgrade-summary">
            <h4 ref={resultHeading} tabIndex={-1}>v{from} 更換為 v{batch.to}</h4>
            <p role="status">
              {preview && !expired && !pendingReceipt ? `${readyTotal} 個可建立草稿 · ` : ''}
              {draftTotal} 個已建立草稿 · {blockedTotal} 個有阻擋
            </p>
            {preview && !expired && !pendingReceipt ? <p className="ag-hint">預覽有效至 <DateTime value={preview.expires_at} /></p> : null}
            {preview && expired && !pendingReceipt ? <p className="ag-hint">預覽已失效。重新預覽會讀取最新的設定版號。</p> : null}
          </div>
          <ul className="resource-upgrade-results">
            {batch.results.map(result => <UpgradeResult key={releaseTargetKey(result.target)} result={result}
              awaitingApply={Boolean(preview && !expired && !pendingReceipt && preview.results.includes(result))}
              canRetry={canRetry && canSelect(result.target)} retry={() => retryTargets([result])} />)}
          </ul>
          <div className="ag-actions">
            {preview && !expired && !pendingReceipt ? <Button variant="primary" disabled={!canPreview} onClick={apply}>
              套用預覽並建立 {readyTotal} 份草稿
            </Button> : null}
            {pendingReceipt ? <Button variant="primary" disabled={busy || !fresh} onClick={apply}>重取套用回執</Button> : null}
            {waiting.length > 1 && (!preview || expired) && !pendingReceipt ? <Button disabled={!canRetry}
              onClick={() => retryTargets(waiting)}>重新預覽未建立草稿的目標</Button> : null}
            {!pendingReceipt ? <Button disabled={busy} onClick={startAnotherBatch}>{draftTotal ? '選取另一批目標' : '重新選取目標'}</Button> : null}
          </div>
        </> : null}
        {busy ? <p className="ag-hint" role="status">{pendingReceipt ? '正在取得逐項套用結果…' : '正在預覽升級…'}</p> : null}
      </div>
    </Panel>
  </>;
}

function UpgradeResult({ result, awaitingApply, canRetry, retry }: {
  result: ResourceUpgradeResult;
  awaitingApply: boolean;
  canRetry: boolean;
  retry: () => void;
}) {
  const { target, expected_revision, changes, blockers, status, draft_id, draft_version } = result;
  return <li className="resource-upgrade-result">
    <div className="resource-operation-context">
      <strong>Agent <code>{target.agent_id}</code></strong>
      <StatusBadge tone={status === 'draft_created' ? 'success' : status === 'blocked' ? 'danger' : 'neutral'}>
        {status === 'draft_created' ? '已建立草稿' : status === 'blocked' ? '有阻擋' : awaitingApply ? '可建立草稿' : '等待套用結果或重新預覽'}
      </StatusBadge>
    </div>
    <p className="ag-hint"><ResourceTargetScope target={target} /> · 基準設定 v{expected_revision}</p>
    {blockers.length ? <ul className="resource-upgrade-blockers">{blockers.map((blocker, index) =>
      <li key={`${blocker.code}/${blocker.field ?? ''}/${index}`}>{blockerText(blocker)}</li>)}</ul> : null}
    {changes.length ? <details className="admin-details resource-upgrade-diff">
      <summary>檢視 {changes.length} 處引用差異</summary>
      <dl className="resource-content-fields">{changes.map(({ field, before, after }) => <div key={field}>
        <dt><code>{field}</code></dt>
        <dd className="resource-comparison">
          <div><strong>目前引用</strong><code>{before.resource_id}</code> · v{before.revision}</div>
          <div><strong>草稿引用</strong><code>{after.resource_id}</code> · v{after.revision}</div>
        </dd>
      </div>)}</dl>
    </details> : null}
    {status === 'draft_created' && draft_id && draft_version ? <div>
      <p className="ag-hint">草稿 <code>{draft_id}</code> · 第 {draft_version} 版</p>
      <a className="resource-action-link" href={releaseHref(target, draft_id)} target="_blank" rel="noopener">開啟發布草稿（新分頁）</a>
    </div> : null}
    {status !== 'draft_created' && canRetry ? <div><Button compact onClick={retry}>
      重新預覽此目標<span className="ag-sr-only"> {target.agent_id}</span>
    </Button></div> : null}
  </li>;
}
