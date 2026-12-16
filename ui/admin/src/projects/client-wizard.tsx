import { useCallback, useEffect, useMemo, useState } from 'react';
import { Button, Field, Notice } from '@agent-gateway/ui';
import { AdminError } from '../api';
import type { AdminClient, AdminSession, Project, ProjectGrant } from '../api';
import { AdminForm, OneTimeToken, Panel, ReadFeedback, TextField, useAdminRead } from '../components';
import { emptyManifest, execution, purposes, readClients, registration, saveClient, validGrant, validNamespace, withinCeiling } from '../keys/access-clients';
import type { AccessClient, Directory } from '../keys/access-clients';
import { KeyForm } from '../keys/grants';
import { canActOnKeyRequest, keyRequestsHref, submitKeyRequest } from '../keys/key-requests-api';
import { ExportPanel } from '../registrations/export';
import { scopedHref } from '../routes';
import { useUnsavedChanges } from '../unsaved-changes';
import { pageAllowed } from '../workbench/workbench-access';
import { workbenchAction } from '../workbench/workbench-auth';
import { subprojectAdmin } from './subproject-admin';
import { impactLabel } from './subproject-management';
import './client-wizard.css';

type Props = { client: AdminClient; project: Project; session: AdminSession };
type Mode = 'configured' | 'submit';
type Purpose = keyof typeof purposes;
const labels = { ...registration, ...execution };

export function ClientWizard({ client, project, session }: Props) {
  const scope = useMemo(() => ({ workspace_id: project.workspace_id, project_id: project.id }), [project.workspace_id, project.id]);
  const review = pageAllowed('registrations', session, scope);
  const manage = canActOnKeyRequest(session, 'key.issue', scope);
  const [mode, setMode] = useState<Mode>();
  const [selected, select] = useState('');
  const [step, setStep] = useState<'view' | 'edit' | 'issue'>('view');
  const [message, report] = useState('');
  const [namespace, changeNamespace] = useState('');
  const [token, setToken] = useState('');
  const read = useAdminRead(useCallback(signal => readClients(client.request, scope.workspace_id, signal),
    [client, scope]), undefined, manage && !!mode);
  useEffect(() => {
    const clear = () => setToken('');
    window.addEventListener('pagehide', clear);
    return () => window.removeEventListener('pagehide', clear);
  }, []);
  const lost = read.failure instanceof AdminError && [401, 403, 404].includes(read.failure.status);
  useEffect(() => { if (lost || !manage) setToken(''); }, [lost, manage]);
  const data = !read.loading && !read.error ? read.data : undefined;
  const current = data?.items.find(c => c.accessClient === selected);
  const ceiling = current?.grants.find(g => g.projectId === scope.project_id);
  const locked = step !== 'view' || !!token;
  function refresh(note: string) {
    setStep('view');
    report(note);
    read.reload();
  }
  function failed(error: unknown): never {
    if (error instanceof AdminError && [401, 403, 404, 409].includes(error.status)) {
      select('');
      refresh(error.status === 409 ? '設定已更新，請重新選取並核對授權。' : '無法存取，請確認工作區與專案權限。');
    } else if (!(error instanceof AdminError) || error.status >= 500) {
      refresh('無法確認寫入結果。請先核對身分、Key 清單或正式申請佇列，再決定是否重送。');
    }
    throw error;
  }
  if (!manage) return review ? <a href={scopedHref('registrations', scope)}>前往註冊審核中心</a> : null;
  return <Panel title="消費端接入精靈">
    <div className="client-wizard ag-stack">
      <div className="ag-actions">
        {([['configured', '使用已配置的 Agent'], ['submit', '允許提交需求']] as const).map(([id, label]) =>
          <Button key={id} disabled={locked} aria-pressed={mode === id} variant={mode === id ? 'primary' : undefined}
            onClick={() => { setMode(id); report(''); }}>{label}</Button>)}
      </div>
      {mode && <>
        <p>{mode === 'submit' ? '空專案可先開放申請，不必發布 Agent。提交後仍須審核與啟用。' :
          '先選擇服務身分，再匯出這個專案已啟用的配給版本。設定發布別名不會自動建立配給。'}</p>
        {message && <p role="status">{message}</p>}
        <ReadFeedback resource={read} label="Access Client" />
        {data && <>
          <Field label="Access Client">{control => <select {...control} value={current?.accessClient ?? ''} disabled={locked}
            onChange={e => { select(e.target.value); changeNamespace(''); report(''); }}>
            <option value="">選取工作區內的服務身分</option>
            {data.items.map(c => <option key={c.accessClient} value={c.accessClient}>{c.name} · {c.accessClient}{!c.enabled && '（停用）'}</option>)}
          </select>}</Field>
          {!data.items.length && <p>尚無可管理的身分，請新增 Access Client。</p>}
          {!locked && <div className="ag-actions">
            <Button onClick={() => { select(''); changeNamespace(''); report(''); setStep('edit'); }}>新增 Access Client</Button>
            {current && <Button onClick={() => { report(''); setStep('edit'); }}>編輯授權上限</Button>}
            <Button onClick={() => refresh('')}>重新讀取</Button>
          </div>}
          {step === 'edit' && <CeilingForm client={client} project={project} mode={mode} data={data} current={current}
            initialNamespace={namespace} cancel={() => setStep('view')} save={async (identity, grant, ns) => {
              try {
                const saved = await saveClient(client.request, scope.workspace_id, data.revision, identity, grant);
                select(saved.accessClient);
                changeNamespace(ns);
                refresh('已儲存 Access Client。請核對授權後分別核發各用途的 Key。');
              } catch (error) { failed(error); }
            }} />}
          {current && step !== 'edit' && <>
            <p><strong>{current.name}</strong> · <code>{current.accessClient}</code> · {current.enabled ? '身分啟用' : '整個工作區已停用此身分'}<br />
              本專案上限 · {ceiling?.enabled ? ceiling.actions.join('、') + ' ／ 發布目標 ' + (ceiling.targets.join('、') || '無') : '未開放'}</p>
            {current.enabled && ceiling?.enabled && <>
              {step === 'issue' ? <Issue project={project} identity={current} ceiling={ceiling} revision={data.revision}
                cancel={() => setStep('view')} client={client} failed={failed} issued={value => {
                  setToken(value);
                  refresh('已核發。請將憑證存入機密管理服務。');
                }} /> : <>
                {!token && <Button disabled={project.status !== 'active'} onClick={() => { report(''); setStep('issue'); }}>依用途核發 Key</Button>}
                {project.status !== 'active' && <p>請先啟用專案再核發 Key。</p>}
                <p>將 Gateway 位址以 <code>CORGI_ENDPOINT</code>、對應用途的 Key 以 <code>CORGI_API_KEY</code> 注入後端。
                  註冊程序與正式服務分開設定，請勿寫入前端、Manifest、命令列或日誌。</p>
                {mode === 'submit' ? <Template project={project} identity={current} grant={ceiling} namespace={namespace} change={changeNamespace} /> :
                  review && workbenchAction(session, 'binding.export', scope) ?
                    <div className="registration-center"><ExportPanel key={selected} request={client.request} scope={scope}
                      client={selected} development={workbenchAction(session, 'resource.export', scope)} /></div> :
                    <p>請向工作區管理者申請註冊檢視與配給匯出權。</p>}
              </>}
            </>}
          </>}
        </>}
        {!lost && token && <OneTimeToken title={'已核發 API Key · ' + selected} token={token} onDismiss={() => setToken('')} />}
      </>}
      <div className="ag-actions">
        {review && <a href={scopedHref('registrations', scope)}>前往註冊審核中心</a>}
        <a href={scopedHref('api-keys', scope)}>查看專案 Key</a>
        <a href={keyRequestsHref(scope)}>正式申請佇列</a>
      </div>
    </div>
  </Panel>;
}

function toggle(values: string[], value: string) {
  return values.includes(value) ? values.filter(v => v !== value) : [...values, value];
}

function Checks({ title, options, values, change }: {
  title: string; options: Record<string, string>; values: string[]; change: (next: string[]) => void;
}) {
  return <fieldset className="grant-row">
    <legend>{title}</legend>
    <div className="ag-actions">{Object.entries(options).map(([id, label]) =>
      <label className="admin-check" key={id}><input type="checkbox" checked={values.includes(id)}
        onChange={() => change(toggle(values, id))} />{label} · {id}</label>)}</div>
  </fieldset>;
}

function CeilingForm({ client, project, current, data, mode, initialNamespace, save, cancel }: Pick<Props, 'client' | 'project'> & {
  current?: AccessClient; initialNamespace: string; data: Directory; mode: Mode; cancel: () => void;
  save: (identity: AccessClient, grant: ProjectGrant, namespace: string) => Promise<void>;
}) {
  const [identity, set] = useState<AccessClient>(current ?? { accessClient: '', name: '', enabled: true, grants: [] });
  const [grant, update] = useState<ProjectGrant>(current?.grants.find(g => g.projectId === project.id) ??
    { projectId: project.id, actions: [], targets: [], enabled: true, createSubproject: false });
  const removing = !!current?.grants.some(row => row.projectId === project.id && row.enabled) && !grant.enabled;
  const impact = useAdminRead(useCallback(signal => subprojectAdmin(client.request, {
    workspace_id: project.workspace_id, project_id: project.id,
  }).impact(identity.accessClient, signal), [client, project.workspace_id, project.id, identity.accessClient, removing]), undefined, removing);
  const [namespace, change] = useState(initialNamespace);
  const resources = grant.enabled && grant.actions.some(a => a === 'registerSkill' || a === 'registerHarness');
  const [dirty, mark] = useState(false);
  useUnsavedChanges(dirty);
  const published = useAdminRead(useCallback(signal => client.availability(project.workspace_id, project.id, signal),
    [client, project.workspace_id, project.id]), undefined, mode === 'configured' || grant.actions.some(a => Object.hasOwn(execution, a)));
  const duplicate = !current && data.items.some(c => c.accessClient === identity.accessClient);
  const invalid = grant.enabled && !validGrant(grant);
  const choices = Object.fromEntries(published.data?.targets.map(t => [t.alias, t.kind + (t.enabled ? '' : '（停用）')]) ?? []);
  for (const alias of grant.targets) if (!Object.hasOwn(choices, alias)) choices[alias] = alias === '*' ? '全部及未來發布' : '已設定';
  return <AdminForm title={current ? '編輯 Access Client' : '新增 Access Client'} submit="儲存授權上限" focusOnMount
    disabled={(removing && (impact.loading || !impact.data || !!impact.failure)) || duplicate || invalid || (resources && !!namespace && !validNamespace(namespace)) || !identity.name.trim() || (!current && (!grant.enabled || !identity.enabled))}
    onCancel={cancel} onSave={() => save(identity, grant, resources ? namespace : '')}>
    <div className="ag-stack" onChange={() => mark(true)}>
      <div className="key-fields">
        <TextField label="Access Client ID" required readOnly={!!current} pattern="ac_[a-zA-Z0-9_\-]{1,125}" placeholder="ac_sample"
          value={identity.accessClient} onChange={e => set({ ...identity, accessClient: e.target.value })} />
        <TextField label="服務名稱" required maxLength={128} value={identity.name} onChange={e => set({ ...identity, name: e.target.value })} />
      </div>
      {duplicate && <p role="alert">身分已存在，請取消後從清單選取。</p>}
      {current && <>
        <label className="admin-check"><input type="checkbox" checked={identity.enabled}
          onChange={e => set({ ...identity, enabled: e.target.checked })} />啟用身分（影響整個工作區的所有 Key）</label>
        <label className="admin-check"><input type="checkbox" checked={grant.enabled}
          onChange={e => update({ ...grant, enabled: e.target.checked })} />允許存取 {project.name}</label>
        {removing && <section className="ag-stack">
          <h3>撤回母案存取的影響</h3>
          <ReadFeedback resource={impact} label="子專案授權" />
          {impact.data?.length === 0 && <p>沒有受影響的子專案。</p>}
          {impact.data?.map(row => <p key={row.projectId}>{row.projectId} · {impactLabel(row)}</p>)}
          {impact.data && <label className="admin-check"><input type="checkbox" required />已核對子專案存取影響</label>}
        </section>}
        <p>保留其他專案的授權 · {identity.grants.filter(g => g.projectId !== project.id).map(g => g.projectId).join('、') || '無'}</p>
      </>}
      {grant.enabled && <>
        <Checks title="申請權限" options={registration} values={grant.actions} change={actions => update({ ...grant, actions })} />
        <p>Namespace 依專案及身分另行審核。首次提交 Skill 或 Harness 時可一併申請，儲存上限不會取得所有權。</p>
        {resources && <Namespace value={namespace} change={change} />}
        <Checks title="探索與執行權限" options={execution} values={grant.actions} change={actions => update({ ...grant, actions })} />
        <ReadFeedback resource={published} label="發布目標" />
        {published.data && !published.data.targets.length && <p>專案尚無發布目標，可先開放申請。</p>}
        {!!Object.keys(choices).length && <Checks title="發布目標" options={choices} values={grant.targets}
          change={targets => update({ ...grant, targets: targets.length > 1 ? targets.filter(t => t !== '*') : targets })} />}
        {invalid && <p>請逐一選取權限。探索及執行須另選發布目標，純申請可留空。</p>}
      </>}
      {current && <label className="admin-check"><input type="checkbox" required />
        已確認工作區身分與本專案上限，變更會影響既有憑證的有效權限。</label>}
    </div>
  </AdminForm>;
}

function Issue({ project, client, identity, ceiling, revision, issued, failed, cancel }: Pick<Props, 'project' | 'client'> & {
  identity: AccessClient; ceiling: ProjectGrant; revision: number; issued: (token: string) => void;
  failed: (error: unknown) => never; cancel: () => void;
}) {
  const [purpose, choose] = useState<Purpose>();
  const [grant, update] = useState<ProjectGrant>({ ...ceiling, actions: [], targets: [] });
  const [confirmed, confirm] = useState(false);
  const [aliases, edit] = useState('');
  const allowed = (kind: Purpose) => purposes[kind].filter(a => ceiling.actions.includes(a));
  const { accessClient } = identity;
  const workspace = project.workspace_id;
  const scope = { workspace_id: workspace };
  useUnsavedChanges(!!purpose && !confirmed);
  if (confirmed) return <KeyForm projects={[project]} revision={revision} bound={{ accessClient, grant }}
    onCancel={cancel} onSave={async body => {
      try {
        if (!withinCeiling(grant, ceiling)) throw new AdminError(409);
        if (body.environment === 'prod') {
          const item = await submitKeyRequest(client.request, scope, body);
          if (item.workspaceId !== workspace || item.accessClient !== accessClient) throw new AdminError(409);
          return keyRequestsHref(scope, item.id);
        }
        const result = await client.issueKey(workspace, body);
        if (result.key.workspaceId !== workspace || result.key.accessClient !== accessClient || !result.token) throw new AdminError(409);
        issued(result.token);
      } catch (error) { failed(error); }
    }} />;
  return <div className="ag-stack">
    <p>每把 Key 只授予所選用途。未開放的用途請先編輯上限。配給共用，任務、成本與流量依譜系分開管理。</p>
    <div className="ag-actions">{(Object.keys(purposes) as Purpose[]).map(kind =>
      <Button key={kind} aria-pressed={purpose === kind} disabled={!allowed(kind).length} onClick={() => {
        choose(kind);
        edit('');
        update({ ...ceiling, actions: allowed(kind), targets: [] });
      }}>{kind} Key</Button>)}</div>
    {purpose && <>
      <Checks title={purpose + '權限'} options={Object.fromEntries(allowed(purpose).map(a => [a, labels[a as keyof typeof labels]]))}
        values={grant.actions} change={actions => update({ ...grant, actions })} />
      {purpose !== '註冊' && (ceiling.targets.includes('*') ?
        <TextField label="發布別名" hint="以逗號分隔。單一 * 包含所有未來發布。" value={aliases} onChange={e => {
          edit(e.target.value);
          update({ ...grant, targets: [...new Set(e.target.value.split(/[\s,，]+/).filter(Boolean))] });
        }} /> :
        <Checks title="選取發布別名" options={Object.fromEntries(ceiling.targets.map(t => [t, '目標']))}
          values={grant.targets} change={targets => update({ ...grant, targets })} />)}
    </>}
    <div className="ag-actions">
      <Button variant="primary" disabled={!withinCeiling(grant, ceiling)} onClick={() => confirm(true)}>填寫 Key 資料</Button>
      <Button onClick={cancel}>取消</Button>
    </div>
  </div>;
}

type NamespaceInput = { change: (next: string) => void };
function Namespace({ value, change }: NamespaceInput & { value: string }) {
  return <>
    <TextField label="Namespace 範圍（範本）" value={value} placeholder="sample.service"
      hint="定義本地 Skill 或 Harness 時必填。每份範本限一個範圍，提交權以審核中心核准結果為準。"
      onChange={e => change(e.target.value)} />
    {value && !validNamespace(value) && <Notice message="各段使用小寫英數和單一連字號，以句點分層。不可使用 corgi、platform、system 與其子範圍。" />}
  </>;
}

function Template({ project, identity, grant, namespace, change }: NamespaceInput & {
  project: Project; identity: AccessClient; grant: ProjectGrant; namespace: string;
}) {
  const resources = grant.actions.includes('registerSkill') || grant.actions.includes('registerHarness');
  if (!grant.actions.some(a => Object.hasOwn(registration, a))) return <p>請先編輯上限，開放所需的申請權限。</p>;
  const valid = !resources || !namespace || validNamespace(namespace);
  return <div className="ag-stack">
    {resources && <Namespace value={namespace} change={change} />}
    <p>填入需求後，先用註冊 Key 比對再提交。核准並啟用後，改用同一身分的執行 Key 和正式匯出檔，設定 verify-only。</p>
    {valid && <a className="button" download="manifest.json" href={'data:application/json;charset=utf-8,' +
      encodeURIComponent(emptyManifest(project, identity.accessClient, resources ? namespace : ''))}>下載空白 Manifest（不含 Key）</a>}
  </div>;
}
