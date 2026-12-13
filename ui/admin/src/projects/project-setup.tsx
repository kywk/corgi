import { useCallback, useMemo, useState } from 'react';
import { Button, ChangeSummary, Field, Notice, Status, Stepper } from '@agent-gateway/ui';
import type { Step } from '@agent-gateway/ui';
import { describeAdminError } from '../api';
import type { AdminClient, AdminSession, Project } from '../api';
import { Panel, ReadFeedback, useAdminAction, useAdminRead } from '../components';
import { projectHref, scopedHref } from '../routes';
import { canReadRehearsals } from '../workbench/workbench-access';
import { isSuperadmin, workbenchAction } from '../workbench/workbench-auth';
import { useUnsavedChanges } from '../unsaved-changes';
import { planOf, readSetup, setupAPI, templates, templateVersion } from './project-setup-api';
import type { Plan, Scope, Snapshot, Template } from './project-setup-api';
import { TemplateField } from './project-setup-create';
import { evidence, progress, sameModel } from './project-setup-progress';

function describe(plan: Plan) {
  return {
    範本: `${templates[plan.template_key].name} v${plan.template_version}`,
    模型: plan.models.map(m => m.provider_id + ' / ' + m.model_id).join('、') || '未選',
    Agent: plan.agents.map(a => a.agent_id + ' v' + a.revision).join('、') || '未選',
    資源: plan.resources.map(r => r.resource_id + ' v' + r.revision).join('、') || '未選',
  };
}

function Choices<T>({ title, options, selected, label, keyOf, onChange }: {
  title: string; options: T[]; selected: T[]; label: (item: T) => string;
  keyOf: (item: T) => string; onChange: (items: T[]) => void;
}) {
  const missing = selected.filter(item => !options.some(option => label(option) === label(item)));
  return <fieldset className="admin-fields ag-stack">
    <legend>{title}</legend>
    {!options.length && <p className="ag-hint">沒有可選項目，請由管理員確認授權或分配。</p>}
    {[...options, ...missing].map(item => {
      const checked = selected.some(s => label(s) === label(item));
      const rest = selected.filter(s => keyOf(s) !== keyOf(item));
      return <label key={label(item)} className="ag-actions">
        <input type="checkbox" checked={checked} disabled={!checked && rest.length >= 64}
          onChange={() => onChange(checked ? rest : [...rest, item])} />
        {label(item)}{missing.includes(item) && '（目前清單無此版本，請核對或改選）'}
      </label>;
    })}
  </fieldset>;
}

export function ProjectSetup({ client, session, project, resume, reloadProject, reloading }: {
  client: AdminClient; session: AdminSession; project: Project; resume: string | null;
  reloadProject: () => void; reloading: boolean;
}) {
  const scope = useMemo(() => ({ workspace_id: project.workspace_id, project_id: project.id }), [project.workspace_id, project.id]);
  const configure = workbenchAction(session, 'agent.write', scope) || isSuperadmin(session);
  const publish = workbenchAction(session, 'release.publish', scope) || isSuperadmin(session);
  const write = workbenchAction(session, 'project.write', scope);
  const read = useAdminRead(useCallback(signal => readSetup(client, scope, signal, configure, publish),
    [client, scope, configure, publish]));
  const [edit, setEdit] = useState<{ base: number; draft: Plan }>();
  const draft = edit?.draft;
  const [checked, setChecked] = useState(false);
  const [message, setMessage] = useState('');
  const save = useAdminAction();

  const busy = read.loading || reloading || save.busy;
  function refresh() {
    setChecked(false);
    reloadProject();
    read.reload();
  }
  const snapshot = read.data;
  const dirty = draft && (!snapshot || JSON.stringify(describe(draft)) !== JSON.stringify(describe(planOf(snapshot.setup))));
  useUnsavedChanges(Boolean(write && dirty));
  if (!snapshot || read.error) return <ReadFeedback resource={read} label="啟用計畫" />;
  const { setup, assignments, models, resources } = snapshot;
  const fallback = resume && Object.hasOwn(templates, resume) ? resume as Template : 'blank';
  const plan = draft ?? { ...planOf(setup, fallback), template_version: templateVersion };
  const before = describe(planOf(setup));
  const after = describe(plan);
  const changes = (Object.keys(before) as (keyof typeof before)[]).filter(key => before[key] !== after[key])
    .map(key => ({ id: key, label: key, before: before[key], after: after[key] }));
  const changedRevision = Boolean(edit && edit.base !== setup.revision);
  const review = changedRevision || setup.partial || (setup.revision > 0 && setup.template_version !== templateVersion) || Boolean(save.failure);
  function update(value: Partial<Plan>) {
    setEdit({ base: edit?.base ?? setup.revision, draft: { ...plan, ...value } });
    setChecked(false);
    setMessage('');
  }
  const modelLabel = (m: Plan['models'][number]) => m.provider_id + ' / ' + m.model_id;
  return <div className="ag-stack">
    <Panel title="專案啟用進度" actions={<Button compact disabled={busy} onClick={refresh}>重新核對</Button>}>
      {busy ? <p role="status">正在核對專案與授權…</p> :
        <Progress client={client} scope={scope} session={session} project={project} snapshot={snapshot} write={write} />}
    </Panel>
    <Panel title="啟用計畫">
      <p>修訂 {setup.revision}{setup.updated_by && ' · 最後修改者 ' + setup.updated_by}。進度依已儲存的計畫和實際設定計算。</p>
      {resume && !setup.revision && <Notice message="專案已建立，尚未確認計畫儲存成功。請在此補選並儲存，無須重建專案。" />}
      {changedRevision && <Notice message="計畫修訂已變更，請比較最新版本與未儲存內容。" />}
      {setup.partial && <Notice message="計畫僅部分可見，授權或版本可能已失效。請重新核對，完整替換會移除未顯示的參照。" />}
      {(!models || !assignments || snapshot.limited) && <Notice message="部分清單無法讀取，請重新核對或洽有來源權限的管理員。未知項目不計入完成。" />}
      {save.failure != null && <Notice message={describeAdminError(save.failure) + ' 已重新查詢原專案，請比較伺服器版本與選擇後再送出。'} />}
      {message && <Status label={message} tone="success" />}
      {!write ? <>
        <p>請由具備專案寫入權限的團隊管理員更新計畫。</p>
        <dl className="workbench-facts">{Object.entries(before).map(([key, value]) =>
          <div key={key}><dt>{key}</dt><dd>{value}</dd></div>)}</dl>
      </> : <fieldset disabled={busy} className="admin-fields ag-stack">
        <legend id="setup-plan" tabIndex={-1}>選擇要核對的項目</legend>
        <TemplateField value={plan.template_key} onChange={template_key => update({ template_key })} />
        <Choices title="團隊授權模型" options={models ?? []} selected={plan.models} label={modelLabel} keyOf={modelLabel}
          onChange={models => update({ models })} />
        <Choices title="Agent 分配版本" options={(assignments ?? []).filter(a => a.agent.enabled && plan.models.some(m => sameModel(a, m)))
          .map(a => ({ agent_id: a.agent_id, revision: a.revision ?? 0 }))} selected={plan.agents}
          label={a => {
            const current = assignments?.find(item => item.agent_id === a.agent_id && item.revision === a.revision);
            return a.agent_id + (a.revision ? ' v' + a.revision : '（尚未發布）') + (current ? ' · ' + modelLabel(current) : '');
          }} keyOf={a => a.agent_id}
          onChange={agents => update({ agents })} />
        <Choices title={templates[plan.template_key].skill ? '必要 Skill 與選用資源' : '選用 Harness 與 Skill'}
          options={resources.map(({ resource_id, revision }) => ({ resource_id, revision }))} selected={plan.resources}
          label={r => {
            const item = resources.find(x => x.resource_id === r.resource_id && x.revision === r.revision);
            return (item ? item.source + ' ' + item.kind + ' · ' + item.name + ' · ' : '') + r.resource_id + ' v' + r.revision;
          }} keyOf={r => r.resource_id} onChange={resources => update({ resources })} />
        <ChangeSummary target="啟用計畫" scope={scope.workspace_id + ' / ' + scope.project_id} changes={changes}
          impact="完整替換計畫，不變更授權、配置、測試或發布。" review="發布與試跑需另外操作" />
        {review && <label className="ag-actions"><input type="checkbox" checked={checked}
          onChange={event => setChecked(event.target.checked)} />已核對目前修訂、範本與可見項目，同意完整替換</label>}
        <div className="ag-actions">
          <Button variant="primary" disabled={(!changes.length && !setup.partial && setup.revision > 0) || (review && !checked)}
            onClick={() => void save.run(async () => {
              setMessage('');
              try {
                const result = await setupAPI(client, scope).save(setup.revision, plan);
                setEdit(undefined);
                setMessage('已儲存計畫修訂 ' + result.revision);
              } finally {
                refresh();
              }
            })}>儲存啟用計畫</Button>
          {draft && <Button onClick={() => { setEdit(undefined); setChecked(false); save.reset(); }}>放棄修改</Button>}
        </div>
      </fieldset>}
    </Panel>
  </div>;
}

function Progress({ client, scope, project, session, snapshot, write }: {
  client: AdminClient; scope: Scope; project: Project; session: AdminSession; snapshot: Snapshot; write: boolean;
}) {
  const { setup, models, assignments, release, known, waiting } = snapshot;
  const p = useMemo(() => progress(project, snapshot), [project, snapshot]);
  const [choice, setChoice] = useState(0);
  const test = p.tests[choice];
  const evaluate = session.actor.kind === 'human' && (workbenchAction(session, 'evaluation.run', scope) || isSuperadmin(session));
  const verification = useAdminRead(useCallback(signal => evidence(client, scope, project, snapshot, test!, signal),
    [client, scope, project, snapshot, test]), undefined, evaluate && Boolean(test));
  const receipt = verification.error ? undefined : verification.data;
  const evaluation = (run?: string) => projectHref(scope, 'evaluation', {
    target_type: test?.target.type, target_id: test?.target.id, agent_id: test?.assignment.agent_id, run_id: run,
  });
  const go = (href: string) => () => { window.location.hash = href; };
  const edit = write ? () => document.getElementById('setup-plan')?.focus() : undefined;
  const template = templates[setup.template_key ?? 'blank'];
  const steps: Step[] = [
    { id: 'created', label: '已建立專案', complete: true },
    { id: 'model', label: '選擇授權模型', complete: p.authorized, onSelect: edit,
      blockedReason: !p.confirmed ? '計畫失效或部分可見，請重新核對' : !models ? '授權未知，請洽模型管理員' :
        !models.length ? '請模型管理員授權團隊' : setup.models.length && !p.authorized ? '模型失效，請改選' : undefined },
    { id: 'agent', label: '核對 Agent 分配', complete: p.assigned,
      onSelect: assignments?.length && edit ? edit : go(projectHref(scope, 'agents')),
      blockedReason: !assignments ? '分配未知' : !p.authorized ? '請先確認模型' :
        !p.assigned && setup.agents.length ? '分配、版本或模型不符，請改選' : undefined },
    ...(template.skill ? [{ id: 'skill', label: '選擇' + template.name + ' Skill', complete: p.skill && p.confirmed,
      onSelect: edit, blockedReason: !p.skill ? '請資源管理員提供對應技能並核對掛載' : undefined }] : []),
    ...(setup.template_key === 'automation' ? [{ id: 'workflow', label: '確認流程契約', complete: false,
      blockedReason: '需宿主提供流程版本與執行證據，請交接流程負責人' }] : []),
    { id: 'policy', label: '核對政策與額度', complete: p.allowed, onSelect: go(projectHref(scope, 'policy')),
      blockedReason: !p.allowed && !write ? '請專案管理員調整政策' : undefined },
    { id: 'publication', label: '核對發布清冊', complete: p.published, onSelect: go(projectHref(scope)),
      blockedReason: !known ? '發布狀態未知' : !p.published && waiting ? '等待覆核' :
        !p.published && (!p.allowed || !p.skill) ? '等待配置完成' : undefined },
    { id: 'test', label: '版本試跑', complete: Boolean(receipt?.passed),
      onSelect: receipt?.ready ? go(evaluation()) : undefined,
      blockedReason: !p.published ? '等待符合計畫的發布版本' : !test ? '請確認政策、資源與 Gateway 模型路由' :
        !evaluate ? '請具試跑權限者接手' : verification.error ? '無法確認隔離環境或有效資源' :
          receipt && !receipt.ready ? receipt.state : undefined },
  ];
  return <div className="ag-stack">
    <Stepper steps={steps} current={steps.find(step => !step.complete)?.id ?? ''} />
    {!p.published && !waiting && <Status label={setup.revision ? '設定中' : '已建立，尚待配置'} />}
    <p>{setup.template_key ? template.name + ' v' + setup.template_version : '未設定範本'} · {setup.template_key === 'blank' || !setup.template_key
      ? '空白專案建立後仍需確認各項配置。' : template.hint}</p>
    <p>政策 v{project.policy_version} · 併行 {project.policy.max_concurrency || '0（暫停派工）'} · 模型請求剩餘 {Math.max(0, p.remaining)} 次
      （額度 {project.policy.model_request_budget}，已用 {project.model_requests_used}，預留 {project.model_requests_reserved}）。
      未設定預設為 0，請確認能力、工具與模型允許清單。{!project.limits.max_concurrency || !project.limits.model_request_budget
        ? '平台上限為 0，請交由平台管理員調整。' : ''}</p>
    <div className="ag-actions">
      <Status label={!known ? '發布未知' : release && !release.deleted ? '已發布 v' + release.revision : '尚未發布'} />
      {waiting && <a href={projectHref(scope, undefined, { draft_id: waiting.draft_id })}>草稿等待覆核</a>}
      <a href={projectHref(scope, 'agents')}>管理分配</a>
      <a href={projectHref(scope, 'agent-resources')}>核對資源</a>
      {setup.template_key === 'automation' && <a href={scopedHref('workflows', scope)}>查看流程執行</a>}
    </div>
    {canReadRehearsals(session, scope) && <p>調度演練僅驗證選路。{p.published && p.allowed && p.skill && <a href={projectHref(scope, 'rehearsal')}>查核隔離演練目標</a>}</p>}
    {evaluate && p.tests.length > 1 && <Field label="試跑目標與 Agent">{control =>
      <select {...control} value={choice} onChange={event => setChoice(Number(event.target.value))}>
        {p.tests.map(({ target, assignment }, index) => <option key={index} value={index}>
          {target.type === 'group' ? 'Group' : 'Agent'} {target.id} / {assignment.agent_id}
        </option>)}
      </select>}
    </Field>}
    {test && evaluate && <div className="ag-actions">
      <span>{test.target.id} / {test.assignment.agent_id} · {verification.loading ? '核對試跑收據中…' : receipt?.state ?? '驗證未知'}</span>
      {receipt?.ready && <a href={evaluation()}>{snapshot.comparable ? '可試跑，另行確認案例、比較版本與費用' : '準備案例，等待第二個可比較版本'}</a>}
      {receipt?.run && <a href={evaluation(receipt.run)}>執行收據 {receipt.run}</a>}
    </div>}
    <p>下游送件尚待確認。請另核對有效發布、消費端身分與政策。試跑不會自動發布或核發 Key。</p>
  </div>;
}
