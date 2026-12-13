import { useCallback, useState } from 'react';
import { Button, Field, Notice } from '@agent-gateway/ui';
import type { AdminRequest, AdminScope } from '../api';
import { field, identifier, idHint, ReadFeedback, TextField, useAdminRead } from '../components';
import { rudyChatAPI } from './rudy-chat-api';
import type { RudyChatRoute } from './rudy-chat-api';
import { actionAPI, moveRoute } from './rudy-action-preview-api';
import type { Action, Preview, Thresholds } from './rudy-action-preview-api';

interface EditorProps {
  request: AdminRequest;
  scope: AdminScope;
  submit: (action: Action) => void;
  changed: () => void;
}

const check = <Button type="submit" variant="primary">預覽變更</Button>;

export function ProjectEditor({ scope, submit, changed }: EditorProps) {
  const [id] = useState(() => 'p-' + crypto.randomUUID());
  return <form className="ag-stack" onChange={changed} onSubmit={event => {
    event.preventDefault();
    const data = new FormData(event.currentTarget);
    submit({ action: 'project.create', workspace_id: scope.workspace_id!,
      project_id: field(data, 'project_id'), name: field(data, 'name').trim() });
  }}>
    <p>在 {scope.workspace_id} 建立空專案。授權與發布需另行設定。</p>
    <details><summary>進階識別碼</summary><TextField label="新專案 ID" name="project_id" defaultValue={id} required hint={idHint} {...identifier} /></details>
    <TextField label="專案名稱" name="name" required pattern=".*\S.*" />
    {check}
  </form>;
}

export function BudgetEditor({ request, scope, submit, changed }: EditorProps) {
  const workspace_id = scope.workspace_id!;
  const project_id = scope.project_id!;
  const read = useCallback((signal: AbortSignal) =>
    actionAPI(request).budgets({ workspace_id, project_id }, signal), [request, workspace_id, project_id]);
  const resource = useAdminRead(read);
  const [currency, setCurrency] = useState('');
  const current = resource.data?.find(row => row.currency === currency);
  const version = current ? current.version : 0;
  return <>
    <ReadFeedback resource={resource} label="專案預算" />
    {resource.data && !resource.failure && <form className="ag-stack" onChange={changed} onSubmit={event => {
      event.preventDefault();
      const data = new FormData(event.currentTarget);
      const warning = BigInt(field(data, 'warning_micros'));
      const limit = BigInt(field(data, 'limit_micros'));
      const input = event.currentTarget.elements.namedItem('limit_micros') as HTMLInputElement;
      input.setCustomValidity(limit < warning ? '上限須大於或等於警示門檻。' :
        limit > 9223372036854775807n ? '金額超過可用範圍。' : '');
      if (!input.reportValidity() || !Number.isSafeInteger(version)) return;
      submit({ action: 'budget.update', workspace_id, project_id, currency, expected_version: version,
        period: field(data, 'period') === 'day' ? 'day' : 'month', mode: field(data, 'mode') === 'hard' ? 'hard' : 'shadow',
        warning_micros: String(warning), limit_micros: String(limit) });
    }}>
      <p>{workspace_id}／{project_id}</p>
      <TextField label="幣別" hint="輸入三碼幣別，例如 TWD。切換幣別會重新帶入現值。" required
        value={currency} pattern="[A-Z]{3}" maxLength={3} onChange={event => setCurrency(event.currentTarget.value.toUpperCase())} />
      {/^[A-Z]{3}$/.test(currency) && (Number.isSafeInteger(version) ?
        <div key={currency} className="ag-stack">
          <p role="status">{current ? `目前版本 ${version}` : '尚未設定此幣別的預算'}。金額以 micros（最小貨幣單位的百萬分之一）輸入。</p>
          <Field label="週期">{props => <select {...props} name="period" defaultValue={current?.period ?? 'month'}>
            <option value="month">每月（UTC）</option><option value="day">每日（UTC）</option>
          </select>}</Field>
          <Field label="超額處理">{props => <select {...props} name="mode" defaultValue={current?.mode ?? 'shadow'}>
            <option value="shadow">僅警示</option><option value="hard">強制上限</option>
          </select>}</Field>
          {(['warning_micros', 'limit_micros'] as const).map(name => <TextField key={name} name={name}
            label={name === 'warning_micros' ? '警示門檻（micros）' : '上限（micros）'}
            required inputMode="numeric" pattern="[0-9]+" maxLength={19} defaultValue={current?.[name]}
            onChange={event => (event.currentTarget.form!.elements.namedItem('limit_micros') as HTMLInputElement).setCustomValidity('')} />)}
          {check}
        </div> : <Notice message="無法取得預算版本，請重新載入。" retry={resource.reload} />)}
    </form>}
  </>;
}

function RouteInfo({ route }: { route: RudyChatRoute }) {
  return <><strong>{route.provider_id}／{route.model_id}</strong>
    <div>{route.data_policy === 'platform_only' ? '僅限平台' : '平台與已授權的 Workspace'}</div>
    <small>實測 {route.verification_work_id}</small></>;
}

export function OrderEditor({ request, submit, changed }: EditorProps) {
  const read = useCallback(async (signal: AbortSignal) => {
    const { version, routes } = await rudyChatAPI(request).settings(signal);
    return { version, routes: routes.map(({ provider_id, model_id, verification_work_id, data_policy }) =>
      ({ provider_id, model_id, verification_work_id, data_policy })) };
  }, [request]);
  const resource = useAdminRead(read);
  const [order, setOrder] = useState<RudyChatRoute[]>();
  const settings = resource.data;
  const routes = order ?? settings?.routes ?? [];
  function move(index: number, offset: number) {
    setOrder(moveRoute(routes, index, index + offset));
    changed();
  }
  return <>
    <ReadFeedback resource={resource} label="客服模型順序" />
    {settings && !resource.failure && (routes.length < 2 ? <p>請先在客服設定完成至少兩個模型的實測與設定。</p> : <>
      <p>全平台 · 版本 {settings.version}。第一順位為主要模型，其餘依序備援。</p>
      <ol>{routes.map((route, index) => <li key={route.verification_work_id}>
        <RouteInfo route={route} />
        <div className="ag-actions" role="group" aria-label={`第 ${index + 1} 順位`}>
          <Button disabled={!index} onClick={() => move(index, -1)}>往前移</Button>
          <Button disabled={index === routes.length - 1} onClick={() => move(index, 1)}>往後移</Button>
        </div>
      </li>)}</ol>
      <Button variant="primary" disabled={routes.every((route, i) => route === settings.routes[i])}
        onClick={() => submit({ action: 'rudy.chat.reorder', expected_version: settings.version, routes })}>預覽變更</Button>
    </>)}
  </>;
}

function Values({ value }: { value: Thresholds | { routes: RudyChatRoute[] } }) {
  if ('routes' in value) return <ol>{value.routes.map(route =>
    <li key={route.verification_work_id}><RouteInfo route={route} /></li>)}</ol>;
  return <p>UTC {value.period === 'day' ? '每日' : '每月'} · {value.mode === 'hard' ? '強制上限' : '僅警示'}<br />
    警示 {value.warning_micros} ／ 上限 {value.limit_micros}（micros）</p>;
}

export function Difference({ before, after }: Preview) {
  return <>
    <strong>變更前{before && `（版本 ${before.version}）`}</strong>
    {before ? <Values value={before} /> : <p>{after.action === 'project.create' ? '專案尚未建立' : '尚未設定'}</p>}
    <strong>變更後</strong>
    {after.action === 'project.create' ? <p>{after.name}（{after.project_id}）</p> : <Values value={after} />}
  </>;
}
