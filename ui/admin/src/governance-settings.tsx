import { useRef, useState } from 'react';
import { Button, ChangeSummary, Field, PageHeader } from '@agent-gateway/ui';
import type { AdminClient, AdminSession } from './api';
import { AdminError, describeAdminError } from './api';
import { useUnsavedChanges } from './unsaved-changes';
import { Panel, ReadFeedback, useAdminRead } from './components';
import { anyWorkbenchAction, workbenchAction } from './workbench-auth';

const dayFields = [
  { title: '日常 · Key 核發與輪替', fields: [
    ['non_prod_max_days', '非正式環境期限上限'],
    ['rotation_overlap_default_days', '輪替重疊期預設'],
    ['rotation_overlap_max_days', '輪替重疊期上限'],
    ['request_ttl_days', '申請單有效期限'],
  ] },
  { title: '一般 · 交接與複核', fields: [
    ['handover_suspend_days', '待交接暫停門檻'],
    ['handover_revoke_days', '待交接撤銷寬限'],
    ['review_prod_days', '正式環境複核週期'],
    ['review_non_prod_days', '非正式環境複核週期'],
    ['review_grace_days', '複核寬限期'],
  ] },
  { title: '進階 · 閒置門檻', fields: [
    ['idle_prod_notify_days', '正式環境通知'],
    ['idle_prod_suspend_days', '正式環境暫停'],
    ['idle_non_prod_notify_days', '非正式環境通知'],
    ['idle_non_prod_suspend_days', '非正式環境暫停'],
  ] },
] as const;

export type GovernanceSettings = Record<typeof dayFields[number]['fields'][number][0], number>;

export function canReadGovernanceSettings(session: AdminSession) {
  return anyWorkbenchAction(session, 'settings.read', 'governance.settings.write');
}

export function canWriteGovernanceSettings(session: AdminSession) {
  return workbenchAction(session, 'governance.settings.write');
}

export function GovernanceSettingsPage({ client, editable }: { client: AdminClient; editable: boolean }) {
  const resource = useAdminRead(client.governanceSettings);
  const settings = resource.data;
  return <>
    <PageHeader title="治理設定" description="適用於整個平台的消費端 Key。" />
    <Panel title="消費端 Key 政策">
      <ReadFeedback resource={resource} label="治理設定" />
      {settings && !resource.error ? editable
        ? <GovernanceEditor settings={settings} client={client} replace={resource.replace} />
        : <dl className="admin-key-dates">
          {dayFields.flatMap(({ fields }) => fields.map(([name, label]) =>
            <div key={name}><dt>{label}</dt><dd>{settings[name]} 天</dd></div>))}
        </dl> : null}
    </Panel>
  </>;
}

type Day = keyof GovernanceSettings;
type Draft = Partial<Record<Day, string>>;
const allFields = dayFields.flatMap(group => [...group.fields]);

function GovernanceEditor({ settings, client, replace }: {
  settings: GovernanceSettings; client: AdminClient; replace: (settings: GovernanceSettings) => void;
}) {
  const [draft, setDraft] = useState<Draft>({});
  const [review, setReview] = useState(false);
  const [busy, setBusy] = useState(false);
  const [pending, setPending] = useState<'conflict' | 'unknown'>();
  const [latest, setLatest] = useState<GovernanceSettings>();
  const [error, setError] = useState('');
  const [message, setMessage] = useState('');
  const [denied, setDenied] = useState('');
  const form = useRef<HTMLFormElement>(null);
  const next = { ...settings };
  const errors: Draft = {};
  for (const [name] of allFields) {
    next[name] = Number(draft[name] ?? settings[name]);
    if (!Number.isSafeInteger(next[name]) || next[name] < 1) errors[name] = '請輸入大於 0 的整數，例如 7。';
  }
  if (!errors.rotation_overlap_max_days && next.rotation_overlap_default_days > next.rotation_overlap_max_days) {
    errors.rotation_overlap_default_days = `輪替重疊期預設不得超過上限 ${next.rotation_overlap_max_days} 天，請調低預設或提高上限。`;
  }
  const changes = allFields.flatMap(([id, label]) => next[id] === settings[id] ? [] : [{
    id, label, before: `${settings[id]} 天`, after: `${next[id]} 天`,
  }]);
  useUnsavedChanges(!denied && changes.length > 0);

  function focus(name?: Day) {
    requestAnimationFrame(() => form.current?.querySelector<HTMLElement>(
      name ? `input[name="${name}"]` : '[data-feedback]',
    )?.focus());
  }

  function accept(current: GovernanceSettings, keepDraft: boolean) {
    replace(current);
    const retained: Draft = {};
    if (keepDraft) {
      for (const { id } of changes) if (current[id] !== next[id]) retained[id] = draft[id];
    }
    setDraft(retained);
    setLatest(undefined);
    setPending(undefined);
    setError('');
    setMessage(keepDraft ? '已載入最新設定，請重新檢查保留的修改。' : '已載入目前生效值。');
    focus();
  }

  function accessLost(reason: unknown) {
    if (!(reason instanceof AdminError)) return false;
    switch (reason.status) {
      case 401: setDenied('請重新登入，再確認變更。'); return true;
      case 403: setDenied('目前無權操作治理設定，請由平台管理員接手。'); return true;
      case 404: setDenied('找不到或無權存取。'); return true;
      default: return false;
    }
  }

  async function submit(action: 'save' | 'read') {
    const write = action === 'save';
    if (busy || (write && (!review || pending || !changes.length || Object.keys(errors).length))) return;
    setBusy(true);
    setReview(false);
    setError('');
    setMessage('');
    try {
      if (write) {
        try {
          await client.saveGovernanceSettings({ expected: settings, settings: next });
        } catch (reason) {
          if (accessLost(reason)) return;
          if (reason instanceof AdminError && reason.status === 409) {
            setPending('conflict');
          } else if (reason instanceof AdminError && reason.status === 400) {
            setError(describeAdminError(reason));
          } else {
            setPending('unknown');
          }
          return;
        }
      }
      const current = await client.governanceSettings(new AbortController().signal);
      if (allFields.every(([id]) => current[id] === next[id])) {
        accept(current, false);
        setMessage(write ? '治理設定已儲存，已讀回核對生效值。' : '目前生效值與草稿一致。');
      } else {
        setLatest(current);
        setPending('conflict');
      }
    } catch (reason) {
      if (!accessLost(reason)) {
        setError('無法讀取目前生效值，請稍後再查詢。');
        setPending(pending ?? 'unknown');
      }
    } finally {
      setBusy(false);
      focus();
    }
  }

  if (denied) return <p role="alert">{denied}</p>;
  return <form ref={form} className="ag-stack admin-form admin-form-wide" aria-label="調整治理設定" noValidate
    onSubmit={event => {
      event.preventDefault();
      if (!changes.length || busy || pending || review) return;
      const invalid = allFields.find(([id]) => errors[id]);
      if (invalid) return focus(invalid[0]);
      setReview(true);
      focus();
    }}>
    {dayFields.map(({ title, fields }) => <fieldset key={title} disabled={busy || !!pending} className="admin-options ag-stack">
      <legend>{title}</legend>
      <div className="admin-policy-grid admin-numeric">
        {fields.map(([name, label]) => <Field key={name} label={`${label}（天）`} required
          hint={next[name] !== settings[name] ? `原生效值 ${settings[name]} 天` : undefined} error={errors[name]}>
          {control => <input {...control} name={name} type="number" min={1} step={1}
            value={draft[name] ?? settings[name]} onChange={event => {
              setReview(false);
              setError('');
              setMessage('');
              setDraft({ ...draft, [name]: event.currentTarget.value });
            }} />}
        </Field>)}
      </div>
    </fieldset>)}
    <div className="ag-stack" tabIndex={-1} data-feedback="">
      {message && <p className="admin-success" role="status">{message}</p>}
      {error && <p role="alert">{error}</p>}
      {busy ? <p role="status">正在核對治理設定…</p> : pending ? <>
        <p role="alert">{pending === 'unknown' ? '儲存結果未知，請先查詢生效值。' : '治理設定已變更，請比較最新生效值與草稿。'}</p>
        {latest ? <>
          <ul>{allFields.map(([id, label]) => latest[id] !== settings[id] || next[id] !== settings[id]
            ? <li key={id}>{label}（天）　原值 {settings[id]}、目前 {latest[id]}、草稿 {next[id]}</li> : null)}</ul>
          <div className="ag-actions">
            <Button onClick={() => accept(latest, false)}>放棄草稿並載入最新設定</Button>
            <Button onClick={() => accept(latest, true)}>僅保留我修改的欄位</Button>
          </div>
        </> : <Button onClick={() => void submit('read')}>{pending === 'unknown' ? '查詢生效值' : '重新載入並比較'}</Button>}
      </> : review ? <>
        <ChangeSummary target="消費端 Key 政策" scope="全平台" changes={changes}
          impact="所有 Workspace 與 Project 都會套用新的治理規則。" review="請確認天數與期限符合各環境的維運需求。" />
        <div className="ag-actions">
          <Button onClick={() => { setReview(false); focus(changes[0].id); }}>取消確認</Button>
          <Button variant="primary" onClick={() => void submit('save')}>套用 {changes.length} 項治理設定</Button>
        </div>
      </> : null}
    </div>
    {!busy && !pending && !review && changes.length > 0 && <div className="ag-actions"
      style={{ position: 'sticky', bottom: 0, background: 'var(--surface)', paddingBlock: 8, zIndex: 1 }}>
      <strong role="status">已修改 {changes.length} 項</strong>
      <Button onClick={() => {
        focus(changes[0].id);
        setDraft({});
        setError('');
        setMessage('');
      }}>還原未儲存變更</Button>
      <Button variant="primary" type="submit">檢查變更</Button>
    </div>}
  </form>;
}
