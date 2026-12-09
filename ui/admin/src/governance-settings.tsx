import { useState } from 'react';
import { PageHeader } from '@agent-gateway/ui';
import type { AdminClient, AdminSession } from './api';
import { AdminForm, field, Panel, ReadFeedback, TextField, useAdminRead } from './components';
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
        ? <AdminForm title="調整治理設定" submit="儲存設定" disabled={resource.loading}
          key={JSON.stringify(settings)} onSave={async data => {
            setMessage('');
            const next = { ...settings };
            for (const { fields } of dayFields) {
              for (const [name] of fields) next[name] = Number(field(data, name));
            }
            resource.replace(await client.saveGovernanceSettings(next));
            setMessage('治理設定已儲存。');
          }}>
          {dayFields.map(({ title, fields }) => <fieldset key={title} className="admin-options ag-stack">
            <legend>{title}</legend>
            <div className="admin-policy-grid admin-numeric">
              {fields.map(([name, label]) => <TextField key={name} name={name} label={`${label}（天）`}
                type="number" min={1} step={1} required defaultValue={settings[name]} />)}
            </div>
          </fieldset>)}
        </AdminForm>
        : <dl className="admin-key-dates">
          {dayFields.flatMap(({ fields }) => fields.map(([name, label]) =>
            <div key={name}><dt>{label}</dt><dd>{settings[name]} 天</dd></div>))}
        </dl> : null}
    </Panel>
  </>;
}
