import { useState } from 'react';
import { Button, Field, PageHeader } from '@agent-gateway/ui';
import type { AdminClient, AdminSession } from './api';
import { AdminForm, Panel, ReadFeedback, useAdminRead } from './components';
import { anyWorkbenchAction, workbenchAction } from './workbench-auth';

const dayFields = [
  { title: 'Key 核發與輪替', fields: [
    ['non_prod_max_days', '非正式環境期限上限'],
    ['rotation_overlap_default_days', '輪替重疊期預設'],
    ['rotation_overlap_max_days', '輪替重疊期上限'],
    ['request_ttl_days', '申請單有效期限'],
  ] },
  { title: '交接與複核', fields: [
    ['handover_suspend_days', '待交接暫停門檻'],
    ['handover_revoke_days', '待交接撤銷寬限'],
    ['review_prod_days', '正式環境複核週期'],
    ['review_non_prod_days', '非正式環境複核週期'],
    ['review_grace_days', '複核寬限期'],
  ] },
  { title: '閒置門檻', fields: [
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
  const [message, setMessage] = useState('');
  const settings = resource.data;
  return <>
    <PageHeader title="治理設定" description="適用於整個平台的消費端 Key。" />
    <Panel title="消費端 Key 政策">
      <ReadFeedback resource={resource} label="治理設定" />
      {message ? <p className="admin-success" role="status">{message}</p> : null}
      {settings && !resource.error ? editable
        ? <GovernanceEditor key={JSON.stringify(settings)} settings={settings} loading={resource.loading}
          onEdit={() => setMessage('')} onSave={async next => {
            resource.replace(await client.saveGovernanceSettings(next));
            setMessage('治理設定已儲存。');
          }} />
        : <dl className="admin-key-dates">
          {dayFields.flatMap(({ fields }) => fields.map(([name, label]) =>
            <div key={name}><dt>{label}</dt><dd>{settings[name]} 天</dd></div>))}
        </dl> : null}
    </Panel>
  </>;
}

function GovernanceEditor({ settings, loading, onEdit, onSave }: {
  settings: GovernanceSettings; loading: boolean; onEdit: () => void;
  onSave: (next: GovernanceSettings) => Promise<void>;
}) {
  const [draft, setDraft] = useState<Partial<Record<keyof GovernanceSettings, string>>>({});
  const next = { ...settings };
  const changes = dayFields.flatMap(({ fields }) => fields.flatMap(([name, label]) => {
    next[name] = Number(draft[name] ?? settings[name]);
    return next[name] === settings[name] ? [] : [{ name, label }];
  }));
  const validDays = (days: number) => Number.isSafeInteger(days) && days > 0;
  const overlapError = validDays(next.rotation_overlap_max_days) &&
    next.rotation_overlap_default_days > next.rotation_overlap_max_days;
  const disabled = loading || !changes.length || overlapError || changes.some(({ name }) => !validDays(next[name]));

  return <AdminForm title="調整治理設定" submit="儲存設定" disabled={disabled} onSave={() => onSave(next)}>
    {dayFields.map(({ title, fields }) => <fieldset key={title} className="admin-options ag-stack">
      <legend>{title}</legend>
      <div className="admin-policy-grid admin-numeric">
        {fields.map(([name, label]) => <Field key={name} label={`${label}（天）`} required
          error={!validDays(next[name]) ? '請輸入大於 0 的整數。'
            : name === 'rotation_overlap_default_days' && overlapError
              ? `輪替重疊期預設不得超過上限 ${next.rotation_overlap_max_days} 天。` : undefined}>
          {control => <input {...control} name={name} type="number" min={1} step={1}
            value={draft[name] ?? settings[name]} onChange={event => {
              onEdit();
              setDraft({ ...draft, [name]: event.currentTarget.value });
            }} />}
        </Field>)}
      </div>
    </fieldset>)}
    {changes.length > 0 ? <div className="ag-stack">
      <strong role="status">已修改 {changes.length} 項，儲存後將套用至全平台。</strong>
      <ul>{changes.map(({ name, label }) => <li key={name}>
        {label}由 {settings[name]} 天改為 {validDays(next[name]) ? `${next[name]} 天` : '無效值'}
      </li>)}</ul>
      <div className="ag-actions"><Button onClick={event => {
        event.currentTarget.form?.querySelector<HTMLInputElement>(`input[name="${changes[0].name}"]`)?.focus();
        setDraft({});
      }}>還原未儲存變更</Button></div>
    </div> : null}
  </AdminForm>;
}
