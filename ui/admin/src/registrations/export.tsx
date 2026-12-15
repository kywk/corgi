import { useCallback, useEffect, useRef, useState } from 'react';
import { Button, Field } from '@agent-gateway/ui';
import { AdminError, describeAdminError, json } from '../api';
import type { AdminRequest } from '../api';
import { ReadFeedback, useAdminRead } from '../components';
import { initial, listReviews, reference, reviewPath } from './reviews';
import type { Review, Scope } from './reviews';

type Props = { request: AdminRequest; scope: Scope; development: boolean; client?: string };
type Choice = { bindingId: string; bindingRevision: number; name: string; source?: string; target?: string };
type Manifest = {
  manifestVersion: string; project: { id: string }; accessClient: string; namespace?: string;
  agents: Choice[]; skills?: { name: string }[]; harnesses?: { name: string }[];
};
type Mode = 'consumer' | 'development';

export function choices(client: string, reviews: Review[]) {
  const result = new Map<string, Choice>();
  for (const review of reviews) {
    if (review.accessClient !== client) continue;
    for (const i of review.items) {
      const { bindingId, bindingRevision, name } = i;
      if (i.kind === 'agent' && i.status === 'enabled' && bindingId && bindingRevision)
        result.set(bindingId + '/' + bindingRevision, { bindingId, bindingRevision, name, source: review.registrationId, target: i.suggestion });
    }
  }
  return [...result.values()];
}

export function validateExport(data: Manifest, project: string, client: string, selected: Choice[], mode: Mode) {
  const fields = ['manifestVersion', 'project', 'accessClient', 'agents', 'namespace', 'skills', 'harnesses'];
  if (Object.keys(data).some(key => !fields.includes(key)) || data.manifestVersion !== '1.0' || data.accessClient !== client || data.project?.id !== project ||
    !selected.length || data.agents?.length !== selected.length || selected.some(pin => !data.agents.some(a =>
      a.name === pin.name && a.bindingId === pin.bindingId && a.bindingRevision === pin.bindingRevision)) ||
    (mode === 'consumer' && (data.skills?.length || data.harnesses?.length))) throw new AdminError(409);
  return {
    agents: data.agents,
    bodies: [...(data.skills ?? []), ...(data.harnesses ?? [])].map(r => data.namespace + '.' + r.name),
  };
}

export function ExportPanel(props: Props) {
  const [client, setClient] = useState(props.client ?? '');
  const [active, show] = useState('');
  return <details>
    <summary>匯出已啟用配給 · Manifest 1.0</summary>
    <form className="review-actions" onSubmit={e => { e.preventDefault(); show(client); }}>
      <Field label="Access Client ID">{control => <input {...control} value={client} required
        pattern="ac_[A-Za-z0-9_\-]{1,125}" placeholder="ac_…" onChange={e => { show(''); setClient(e.target.value); }} />}</Field>
      <Button type="submit">載入可選版本</Button>
    </form>
    {active && <ExportChoices {...props} key={active} client={active} />}
  </details>;
}

function ExportChoices({ request, scope, development, client }: Props & { client: string }) {
  const [limit, setLimit] = useState(1);
  const read = useAdminRead(useCallback(async (signal: AbortSignal) => {
    const reviews: Review[] = [];
    let cursor = '';
    for (let page = 0; page < limit; page++) {
      const result = await listReviews(request, scope, { ...initial, accessClient: client, kind: 'agent', status: 'enabled' }, cursor, signal);
      reviews.push(...result.registrations);
      cursor = result.nextCursor ?? '';
      if (!cursor) break;
    }
    return { options: choices(client, reviews), cursor };
  }, [request, scope, client, limit]));
  return <>
    <ReadFeedback resource={read} label="已啟用配給" />
    {read.data && <>
      {read.data.cursor && <Button onClick={() => setLimit(n => n + 1)}>載入更多版本（重新選取）</Button>}
      {read.data.options.length ? <Download request={request} scope={scope} client={client} development={development}
        options={read.data.options} reload={read.reload} /> : <p>未找到可匯出的配給，請確認消費端與啟用狀態。</p>}
    </>}
  </>;
}

function Download({ options, client, request, scope, development, reload }: Props & {
  options: Choice[]; client: string; reload: () => void;
}) {
  const [selected, select] = useState<Choice[]>([]);
  const [mode, change] = useState<Mode>('consumer');
  const [preview, display] = useState<ReturnType<typeof validateExport> & { digest: string }>();
  const [targets, setTargets] = useState<string[]>([]);
  const [message, report] = useState('');
  const [busy, setBusy] = useState(false);
  const active = useRef<AbortController | null>(null);
  useEffect(() => () => active.current?.abort(), []);
  async function issue() {
    if (active.current) return;
    const controller = new AbortController();
    active.current = controller;
    setBusy(true);
    report('');
    try {
      const bindings = selected.map(({ bindingId, bindingRevision }) => ({ bindingId, bindingRevision }));
      const root = reviewPath(scope).slice(0, -'/registrations'.length);
      // Keep the original response bytes for schemas containing large integers.
      const raw = await request<string>(root + '/access-clients/' + encodeURIComponent(client) + '/export', {
        ...json('POST', { operationId: crypto.randomUUID(), bindings, mode }), signal: controller.signal,
      }, response => response.text());
      const summary = validateExport(JSON.parse(raw), scope.project_id, client, selected, mode);
      const digest = Array.from(new Uint8Array(await crypto.subtle.digest('SHA-256', new TextEncoder().encode(raw)))).join('.');
      controller.signal.throwIfAborted();
      if (!preview) {
        // The queue omits targets. Fetch only selected applications and keep
        // just the approved candidate and optional capability labels.
        const labels: string[] = [];
        for (const source of new Set(selected.map(o => o.source))) {
          const review = await request<Review>(reviewPath(scope, source), { signal: controller.signal });
          if (review.accessClient !== client || review.registrationId !== source) throw new AdminError(409);
          for (const pin of selected.filter(o => o.source === source)) {
            const item = review.items.find(i => i.kind === 'agent' && i.status === 'enabled' &&
              i.bindingId === pin.bindingId && i.bindingRevision === pin.bindingRevision);
            if (!item) throw new AdminError(409);
            labels.push(pin.name + ' · 核准目標 ' + (item.suggestion || '未提供') + ' · 申請選用 Skill ' +
              (item.requirement?.optionalSkills?.map(reference).join('、') || '無'));
          }
        }
        controller.signal.throwIfAborted();
        setTargets(labels);
        display({ ...summary, digest });
        return;
      }
      if (preview.digest !== digest) throw new AdminError(409);
      const link = document.createElement('a');
      link.download = 'manifest-' + mode + '.json';
      link.href = URL.createObjectURL(new Blob([raw], { type: 'application/json' }));
      link.click();
      setTimeout(() => URL.revokeObjectURL(link.href), 1000);
      report('已重新驗權並送出下載。');
    } catch (error) {
      if (controller.signal.aborted) return;
      display(undefined);
      if (error instanceof AdminError && [401, 403, 404, 409].includes(error.status)) select([]);
      report(error instanceof AdminError && error.status === 409 ?
        '匯出版本或內容不一致，請重新載入並選取。' : describeAdminError(error));
    } finally {
      active.current = null;
      setBusy(false);
    }
  }
  return <fieldset disabled={busy} className="ag-stack">
    <p>每項需求限一個版本，最多 100 項。預覽與下載都會重新驗權並記錄匯出。</p>
    {options.map(o => <label key={o.bindingId + '/' + o.bindingRevision} className="admin-check">
      <input type="checkbox" checked={selected.includes(o)} disabled={!selected.includes(o) &&
        (selected.length >= 100 || selected.some(s => s.name === o.name))} onChange={e => {
          display(undefined); report(''); select(e.target.checked ? [...selected, o] : selected.filter(s => s !== o));
        }} />{o.name} · {o.bindingId} r{o.bindingRevision} {o.target && ' · 目標 ' + o.target}</label>)}
    <Field label="匯出格式">{control => <select {...control} value={mode} onChange={e => {
      display(undefined); report(''); change(e.target.value === 'development' ? 'development' : 'consumer');
    }}>
      <option value="consumer">消費端（不含正文）</option>
      {development && <option value="development">開發用（包含授權正文）</option>}
    </select>}</Field>
    {!development && <p>開發用格式需另向 Workspace 管理者申請正文匯出權。</p>}
    {preview && <>
      <h3>下載預覽 · {client}</h3>
      {targets.map(label => <p key={label}>{label}</p>)}
      <p>包含正文 · {preview.bodies.join('、') || '無'}</p>
      <pre tabIndex={0}>{JSON.stringify(preview.agents, null, 2)}</pre>
    </>}
    <div className="review-actions">
      <Button onClick={() => { display(undefined); select([]); report(''); reload(); }}>重新載入</Button>
      <Button variant="primary" disabled={!selected.length} onClick={issue}>{preview ? '確認下載' : '預覽匯出'}</Button>
    </div>
    <p role="status">{busy ? '正在驗證匯出權限…' : message}</p>
  </fieldset>;
}
