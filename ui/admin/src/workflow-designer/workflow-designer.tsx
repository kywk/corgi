import { useEffect, useMemo, useRef, useState } from 'react';
import { Button, ChangeSummary, Field, Notice, StatusBadge } from '@agent-gateway/ui';
import { AdminError } from '../api';
import type { AdminRequest, AdminScope, AdminSession } from '../api';
import { sessionKey, workbenchAction } from '../workbench/workbench-auth';
import { rehearsalAPI } from '../workbench/workbench-rehearsal-api';
import { useUnsavedChanges } from '../unsaved-changes';
import { designerAPI, problem } from './workflow-designer-api';
import type { Action } from './workflow-designer-api';
import { GraphEditor } from './workflow-designer-editor';
import { differences, draftProblem, identifier, initialGraph, releaseProblem, title } from './workflow-designer-model';
import type { Catalog, Check, Definition, Graph } from './workflow-designer-model';
import './workflow-designer.css';

type Props = { request: AdminRequest; session: AdminSession; scope: AdminScope };

export function WorkflowDesigner({ request, session, scope }: Props) {
  const { workspace_id, project_id } = scope;
  if (!workspace_id || !project_id || session.actor.kind !== 'human' || !workbenchAction(session, 'agent.write', scope))
    return <Notice message="請使用具專案編輯權限的人員帳號，並選取專案。"/>;
  return <Designer key={JSON.stringify([sessionKey(session), workspace_id, project_id])}
    request={request} session={session} scope={{ workspace_id, project_id }}/>;
}

const labels = { save: '儲存草稿', trial: '隔離試跑', approve: '核准流程', publish: '發布流程' };

function Designer({ request, session, scope }: Props & { scope: Required<AdminScope> }) {
  const { workspace_id, project_id } = scope;
  const scopeLabel = workspace_id + ' / ' + project_id;
  const api = useMemo(() => designerAPI(request, { workspace_id, project_id }), [request, workspace_id, project_id]);
  const can = (action: string) => workbenchAction(session, action, scope);
  const evaluate = can('evaluation.run');
  const [ids, setIds] = useState<string[]>([]);
  const [catalog, setCatalog] = useState<Catalog>();
  const [reload, setReload] = useState(0);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [message, setMessage] = useState('');
  const [base, setBase] = useState<Definition>();
  const [newId, setNewId] = useState(() => 'wf-' + crypto.randomUUID());
  const [id, setId] = useState(newId);
  const [graph, setGraph] = useState(initialGraph);
  const [check, setCheck] = useState<Check>();
  const [validationFailed, setValidationFailed] = useState(false);
  const [confirm, setConfirm] = useState<Action>();
  const [uncertain, setUncertain] = useState(false);
  const [latest, setLatest] = useState<Definition>();
  const [snapshot, setSnapshot] = useState<Definition>();
  const [version, setVersion] = useState(0);
  const form = useRef<HTMLFormElement>(null);
  const actions = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (confirm && actions.current) actions.current.scrollTop = 0;
  }, [confirm]);
  const revision = base?.revision ?? 0;
  const published = base?.published_version ?? 0;
  const changes = differences(base?.graph ?? initialGraph, graph);
  if (id !== (base?.definition_id ?? newId)) changes.unshift({ id: '流程 ID', label: '流程 ID', before: '無', after: id });
  const dirty = changes.length > 0;
  useUnsavedChanges(dirty);

  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    setLoading(true);
    setError('');
    setConfirm(undefined);
    const targets = evaluate ? rehearsalAPI(request, workspace_id, project_id).targets(signal) : undefined;
    Promise.allSettled([api.list(signal), targets]).then(([list, result]) => {
      if (signal.aborted) return;
      if (list.status === 'fulfilled') setIds(list.value);
      setCatalog(result.status === 'fulfilled' ? result.value : undefined);
      if (list.status === 'rejected') setError(problem(list.reason));
      else if (result.status === 'rejected') setError(problem(result.reason));
      setLoading(false);
    });
    return () => controller.abort();
  }, [api, evaluate, request, workspace_id, project_id, reload]);

  function load(def?: Definition) {
    setBase(def);
    setGraph(def?.graph ?? initialGraph);
    const nextId = def?.definition_id ?? 'wf-' + crypto.randomUUID();
    if (!def) setNewId(nextId);
    setId(nextId);
    setVersion(def?.published_version ?? 0);
    setSnapshot(undefined);
    setLatest(undefined);
    setUncertain(false);
    setCheck(undefined);
    setValidationFailed(false);
    setConfirm(undefined);
    setError('');
    setMessage('');
    if (def) setIds(old => old.includes(def.definition_id) ? old : [...old, def.definition_id]);
  }

  function edit(next: Graph) {
    setConfirm(undefined);
    setGraph(next);
    setMessage('');
    setError('');
  }

  async function run(task: () => Promise<void>) {
    if (busy || loading) return;
    setBusy(true);
    setConfirm(undefined);
    setMessage('');
    setError('');
    try { await task(); }
    catch (failure) { setError(problem(failure)); }
    finally { setBusy(false); }
  }

  async function compare() {
    const current = await api.read(id).catch(failure => {
      if (!base && failure instanceof AdminError && failure.status === 404) {
        setUncertain(false);
        setMessage('未查到此流程或無權存取。請確認 ID 及權限。');
        return;
      }
      throw failure;
    });
    if (!current) return;
    if (base && current.revision === revision && current.published_version === published &&
        current.approved_by === base.approved_by && !!current.trial === !!base.trial) {
      setLatest(undefined);
      setMessage('伺服器版本與編輯基準相同，已保留本機草稿。');
    } else setLatest(current);
    setUncertain(false);
  }

  async function submit(action: Action) {
    try {
      const current = await api.write(action, id, revision, graph);
      load(current);
      setMessage(labels[action] + '完成，已查回第 ' + current.revision + ' 版。');
    } catch (failure) {
      if (failure instanceof AdminError && failure.status < 500 && ![408, 409].includes(failure.status)) throw failure;
      setUncertain(true);
      try { await compare(); }
      catch (readFailure) {
        setError(problem(failure) + ' 寫入結果待確認。查詢失敗，' + problem(readFailure));
        return;
      }
      setError(problem(failure) + ' 已查詢伺服器，請確認結果。');
      return;
    }
    if (action === 'publish') {
      setSnapshot(await api.read(id, revision));
      setMessage('已發布並查回固定版本 v' + revision + '。');
    }
  }

  const invalid = draftProblem(id, graph);
  const evidence = check ?? base?.trial;
  const blocked = invalid || releaseProblem(graph, catalog, evidence) ||
    (validationFailed && '請先重新驗證此版本。');
  const pending = busy || loading;
  const saved = !!base && !dirty && !latest && !uncertain;
  const ready = saved && !blocked && published !== revision && (!evaluate || !!catalog);
  const own = base?.updated_by === session.actor.id;
  const approved = !!base?.approved_by;
  const trial = !!base?.trial?.valid;
  const allowed: Record<Action, boolean> = {
    save: dirty && !invalid && !latest && !uncertain,
    trial: ready && evaluate && !!catalog && catalog.can_run !== false && !trial,
    approve: ready && trial && !approved && !own && can('workflow.approve'),
    publish: ready && trial && approved && can('release.publish'),
  };

  function prepare(action: Action) {
    if (action === 'save' && !form.current?.reportValidity()) return;
    if (!allowed[action]) {
      setError(invalid ?? '請先查回最新版本。');
      return;
    }
    setError('');
    setMessage('');
    setConfirm(action);
  }

  return <form className="wd" ref={form} onSubmit={e => e.preventDefault()}>
    <h2>單線流程設計器</h2>
    <p>{scopeLabel}　<StatusBadge tone={published ? 'success' : 'neutral'}>{published ? '已發布 v' + published : '尚未發布'}</StatusBadge>
      {base && <>　草稿 v{revision} · 編輯者 {base.updated_by} · {base.approved_by ? '核准者 ' + base.approved_by : '尚未核准'}</>}</p>
    <fieldset disabled={pending}>
      <div className="wd-fields">
        <Field label="流程定義">{props => <select {...props} value={base?.definition_id ?? ''} onChange={e => {
          const selected = e.target.value;
          if ((dirty || uncertain) && !window.confirm('放棄本機變更並切換流程？')) return;
          void run(async () => load(selected ? await api.read(selected) : undefined));
        }}>
          <option value="">新增流程</option>
          {ids.map(value => <option key={value}>{value}</option>)}
        </select>}</Field>
        <Field label="流程 ID" required>{props => <input {...props} pattern={identifier.source} placeholder="handoff"
          readOnly={!!base || uncertain || !!latest} value={id} onChange={e => { setId(e.target.value); edit(graph); }}/>}</Field>
        <Field label="模型請求上限（次）" required>{props => <input {...props} type="number" min={0}
          value={Number.isNaN(graph.model_request_limit) ? '' : graph.model_request_limit}
          onChange={e => edit({ ...graph, model_request_limit: e.target.valueAsNumber })}/>}</Field>
        <Button onClick={() => setReload(n => n + 1)}>更新清冊與清單</Button>
      </div>
      {!!published && <details>
        <summary>查閱固定發布版本{snapshot && ' · 已查回 v' + snapshot.revision}</summary>
        <div className="wd-fields">
          <Field label="發布版號">{props => <input {...props} type="number" min={1} max={published}
            value={version || ''} onChange={e => { setVersion(e.target.valueAsNumber); setSnapshot(undefined); setConfirm(undefined); }}/>}</Field>
          <Button disabled={!Number.isInteger(version) || version < 1 || version > published}
            onClick={() => run(async () => setSnapshot(await api.read(id, version)))}>查詢發布版本</Button>
        </div>
        {snapshot && <section>
          <h3>{snapshot.definition_id} v{snapshot.revision} · 模型請求上限 {snapshot.graph.model_request_limit} 次</h3>
          <ol>{snapshot.graph.nodes.map(n => <li key={n.id}>{n.id} · {title(n)} {n.publication_revision && 'v' + n.publication_revision} {n.timeout_seconds && n.timeout_seconds + ' 秒'}</li>)}</ol>
        </section>}
      </details>}
      <GraphEditor key={base?.definition_id ?? ''} graph={graph} catalog={catalog} change={edit}/>
      {base && <section>
        <h3>第 {revision} 版紀錄{dirty && '（不含未儲存變更）'}</h3>
        {trial && check && <p>已通過隔離試跑。</p>}
        {evidence && <p>{check ? '驗證' : '試跑'}{evidence.valid ? '通過' : '未通過'} · 模型請求 {evidence.model_requests} 次 · {evidence.order.join(' → ')}</p>}
        <p>隔離試跑不呼叫模型或工具，不產生正式費用。{own && !approved && '請由另一位具權限的人員核准。'}</p>
      </section>}
    </fieldset>
    {latest && <section>
      <ChangeSummary target={id} scope={scopeLabel} changes={differences(graph, latest.graph)}
        impact="載入將取代本機草稿" review={latest.approved_by}/>
      <p>伺服器 v{latest.revision} · {latest.updated_by} · {latest.trial?.valid ? '試跑通過' : '未試跑'} · 發布 v{latest.published_version}</p>
      {!base && <Button disabled={pending} onClick={() => setLatest(undefined)}>保留草稿並改用其他 ID</Button>}
      <Button disabled={pending} onClick={() => load(latest)}>載入伺服器版本並放棄本機變更</Button>
    </section>}
    <div ref={actions} className="wd-actions">
      {error && <Notice message={error}/>}
      <div role="status">{pending ? '處理中…' : message}</div>
      {latest && <p>已查回 v{latest.revision}，請在上方比對並載入。</p>}
      {uncertain && <p>寫入結果待確認，請先查回流程。</p>}
      {confirm && allowed[confirm] ? <>
        <ChangeSummary target={id} scope={scopeLabel} changes={confirm === 'save' ? changes : [
          { id: 'revision', label: '流程狀態', before: 'v' + revision + (approved ? ' 已核准' : trial ? ' 試跑通過' : ' 草稿'), after: labels[confirm] + ' v' + revision },
        ]} impact={confirm === 'save' ? '另存新版本，清除試跑與核准紀錄，既有發布版不變。'
          : confirm === 'publish' ? '固定此版本供宿主啟動，既有執行不變。' : '只操作目前的草稿版本。'}
          review={confirm === 'save' || confirm === 'trial' ? '試跑通過後須由另一人核准。' : base?.approved_by}/>
        <div className="wd-row">
          <Button disabled={pending} onClick={() => setConfirm(undefined)}>取消</Button>
          <Button variant="primary" disabled={pending} onClick={() => run(() => submit(confirm))}>確認{labels[confirm]}</Button>
        </div>
      </> : <>
        <p>{changes.length} 項未儲存變更　{dirty ? invalid || releaseProblem(graph, catalog) || '儲存後可驗證。' : base && blocked}</p>
        <div className="wd-row">
          <Button disabled={pending || !dirty || uncertain || !!latest} onClick={() => load(base)}>還原</Button>
          <Button disabled={pending || !identifier.test(id)} onClick={() => run(compare)}>查回並比對</Button>
          <Button variant="primary" disabled={pending || !dirty || uncertain || !!latest} onClick={() => prepare('save')}>檢查並儲存</Button>
          <Button disabled={pending || !saved || !!invalid} onClick={() => run(async () => {
            setCheck(undefined);
            setValidationFailed(true);
            setCheck(await api.validate(id, revision));
            setValidationFailed(false);
            setMessage('已取得第 ' + revision + ' 版驗證結果。');
          })}>驗證</Button>
          {(['trial', 'approve', 'publish'] as const).map(action =>
            <Button key={action} disabled={pending || !allowed[action]} onClick={() => prepare(action)}>{labels[action]}</Button>)}
        </div>
      </>}
    </div>
  </form>;
}
