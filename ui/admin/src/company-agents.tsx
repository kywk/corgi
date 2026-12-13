import { RemoteCatalogPanel, RemoteDetail } from './remote-agent/remote-agent';
import { ListSearch } from './list-search';
import { useCallback, useEffect, useState } from 'react';
import type { ReactNode } from 'react';
import { Button, DataTable, EmptyState, Field, PageHeader } from '@agent-gateway/ui';
import { currencyFractionDigits, formatAgentPrice, priceInput, readPriceMinor } from './agent-pricing';
import { configValueJSON, emptyCatalogResources } from './agent-resources/agent-resource-config';
import { ResourceDisclosure } from './agent-resources/agent-resource-controls';
import { CatalogResourceFields, CatalogResourceValues } from './agent-resources/agent-resource-fields';
import { AgentSelectionLink, AgentWorkbench, CompanyAgentStatus, CompanyAgentSummary } from './agent-workbench';
import { AdminError } from './api';
import type { AdminClient, AdminRequest, AgentLifecycleSettings, AgentModelRoute, AgentPricing, CompanyAgent, CompanyAgentSettings, CompanyReleaseSettings } from './api';
import { AdminForm, field, idHint, identifier, IdentifierList, ids, Panel, ReadFeedback, TextAreaField, TextField, useAdminRead } from './components';
import { useAccessRecovery } from './enterprise/scoped-client';
import { adminHref, agentSelectionHref, agentTaskHistoryHref } from './routes';

export { CompanyAgentStatus };

export const modelRoutes: Record<AgentModelRoute, string> = {
  gateway: 'Gateway 代理',
  node_direct: '節點直連',
  external: '外部模型',
};
const number = new Intl.NumberFormat('zh-TW');
const listHint = '每行填一個識別碼，也可用逗號分隔。';
const positiveInteger = { inputMode: 'numeric', pattern: '[0-9]{1,19}', maxLength: 19 } as const;

type CatalogEditor = { kind: 'create' } | { kind: 'edit' | 'delete'; agent: CompanyAgent };

export function CompanyAgentsPage({ client, checkRelease, selectedId, summary, showTaskHistory, onAccessLost, evaluation }: {
  client: AdminClient; checkRelease?: (id: string, signal: AbortSignal) => Promise<boolean>;
  selectedId?: string; summary?: ReactNode; showTaskHistory?: boolean; onAccessLost?: () => void;
  evaluation?: (agent: string) => ReactNode;
}) {
  const resource = useAdminRead(client.companyAgents);
  const [query, setQuery] = useState('');
  const term = query.trim().toLowerCase();
  const visible = resource.data?.filter(agent => [agent.name, agent.id].some(value => value.toLowerCase().includes(term))) ?? [];
  const selectedAgent = resource.data?.find(agent => agent.id === selectedId);
  const [selection, setEditor] = useState<CatalogEditor>();
  const [message, setMessage] = useState('');
  const versioned = selection && selection.kind !== 'create' ? selection.agent : undefined;
  const agentId = versioned?.id;
  const inspect = useCallback((signal: AbortSignal) => checkRelease!(agentId!, signal), [checkRelease, agentId]);
  const needsCheck = Boolean(checkRelease && versioned?.revision != null);
  const mode = useAdminRead(inspect, undefined, needsCheck);
  const denied = useAccessRecovery(resource.failure ?? mode.failure, onAccessLost);
  const editor = !needsCheck || mode.data === false ? selection : undefined;
  const locked = Boolean(selection || resource.loading || resource.error);
  useEffect(() => {
    if (mode.data === true && agentId) window.location.hash = adminHref('company-agents', { id: agentId });
  }, [mode.data, agentId]);
  if (denied && onAccessLost) return null;

  function open(next: CatalogEditor) {
    setMessage('');
    setEditor(next);
    if (selectedId) window.location.hash = agentSelectionHref();
  }

  function finish(message: string) {
    setEditor(undefined);
    setMessage(message);
    resource.reload();
  }

  return <>
    {!selectedId ? <PageHeader title="公司 Agent" description="維護公司 Agent 的執行設定與計價，再到 Project 的「Agent 分配」指定 Workspace。"
      actions={<Button variant="primary" disabled={locked} onClick={() => open({ kind: 'create' })}>新增公司 Agent</Button>} /> : null}
    {!selectedId ? summary : null}
    {!selectedId ? <RemoteCatalogPanel client={client} onChanged={resource.reload} /> : null}
    {needsCheck && !editor ? <ReadFeedback resource={mode} label="Agent 發布治理設定" /> : null}
    {needsCheck && mode.error ? <Button onClick={() => setEditor(undefined)}>取消操作</Button> : null}
    {editor?.kind === 'create' || editor?.kind === 'edit' ? <Panel title="Agent 設定">
      <CompanyAgentForm request={client.request} agent={editor.kind === 'edit' ? editor.agent : undefined} onCancel={() => setEditor(undefined)}
        onSave={async (id, settings) => {
          if (editor.kind === 'create') {
            const saved = await client.createCompanyAgent({ id, ...settings });
            finish(`已新增公司 Agent「${saved.name}」。`);
          } else {
            const changes = changedSettings(editor.agent, settings);
            if (!Object.keys(changes).length) {
              finish('設定未變更。');
              return;
            }
            const saved = await client.updateCompanyAgent(id, changes);
            const status = saved.enabled ? '啟用' : '停用';
            finish(changes.enabled === undefined ? `已儲存公司 Agent「${saved.name}」。` : `已${status}公司 Agent「${saved.name}」。`);
          }
        }} />
    </Panel> : null}
    {editor?.kind === 'delete' ? <Panel title="移除目錄項目">
      <div className="admin-confirm">
        <AdminForm title="刪除公司 Agent" submit="確認刪除公司 Agent" danger focusOnMount onCancel={() => setEditor(undefined)}
          onSave={async () => {
            await client.deleteCompanyAgent(editor.agent.id);
            finish(`已刪除公司 Agent「${editor.agent.name}」。`);
          }}>
          <p><strong>{editor.agent.name}</strong> <code>{editor.agent.id}</code></p>
          <p>刪除會移除所有 Workspace 分配，並永久保留此 ID。</p>
        </AdminForm>
      </div>
    </Panel> : null}
    {message ? <p className="admin-success" role="status">{message}</p> : null}
    <AgentWorkbench selectedId={selectedId} backHref={agentSelectionHref()} detailTitle={selectedAgent?.name}
      detail={selectedAgent?.kind === 'remote' ? <RemoteDetail key={selectedAgent.id} id={selectedAgent.id}
        client={client} onChanged={resource.reload} /> : selectedAgent ? <>
        <CompanyAgentSummary agent={selectedAgent} action={<>
          <Button disabled={locked} onClick={() => open({ kind: 'edit', agent: selectedAgent })}>編輯設定</Button>
          {showTaskHistory ? <a href={agentTaskHistoryHref(selectedAgent.id)}>查看任務快照</a> : null}
        </>} />
        <section className="company-agent-settings ag-stack">
          <h3>生效設定</h3>
          <CompanyAgentRuntimeSettings agent={selectedAgent} />
        </section>
        {evaluation ? <Panel title="測試案例與版本試跑">{evaluation(selectedAgent.id)}</Panel> : null}
      </>
        : resource.data ? <p>目前找不到這個 Agent。</p> : <ReadFeedback resource={resource} label="公司 Agent" />}
      list={<>
        <ReadFeedback resource={resource} label="公司 Agent" />
        {resource.data ? <Panel title="公司 Agent 目錄" flush actions={<Button compact disabled={Boolean(editor || resource.loading)}
          onClick={() => { setMessage(''); resource.reload(); }}>重新整理</Button>}>
          {resource.data.length ? <ListSearch entity="Agent" query={query} onChange={setQuery}
            matches={visible.length} total={resource.data.length} /> : null}
          {visible.length ? <DataTable caption="公司 Agent 目錄">
            <thead><tr><th scope="col">Agent</th><th scope="col">執行設定</th><th scope="col">計價</th><th scope="col">狀態</th><th scope="col">操作</th></tr></thead>
            <tbody>{visible.map(agent => <tr key={agent.id} className={agent.id === selectedId ? 'admin-row-selected' : undefined}>
              <th scope="row"><AgentSelectionLink remote={agent.kind === 'remote'} id={agent.id} selectedId={selectedId}>{agent.name}</AgentSelectionLink></th>
              <td><code>{agent.capability}</code><span className="admin-subline">{agent.kind === 'remote' ? '遠端 A2A'
                : <>{modelRoutes[agent.model_route]} · <code>{agent.provider_id}／{agent.model_id}</code></>}</span></td>
              <td>{agent.pricing ? formatAgentPrice(agent.pricing) : '未提供'}{agent.pricing?.kind === 'fixed' ? <span className="admin-subline">
                {agent.pricing.currency} {number.format(BigInt(agent.pricing.amount_minor))} 最小單位／成功任務
              </span> : null}</td>
              <td><CompanyAgentStatus enabled={agent.enabled} /></td>
              <td><div className="ag-actions">
                {agent.kind === 'remote' ? <a href={adminHref('company-agents', { query: { agent_id: agent.id } })}>同步與覆核</a> : <>
                {checkRelease && agent.revision != null ? <a href={adminHref('company-agents', { id: agent.id })}>查看版本</a> : null}
                <Button compact disabled={locked} aria-label={`編輯公司 Agent ${agent.id}`} onClick={() => open({ kind: 'edit', agent })}>編輯</Button>
                <Button compact variant="danger-outline" disabled={locked} aria-label={`刪除公司 Agent ${agent.id}`}
                  onClick={() => open({ kind: 'delete', agent })}>刪除</Button>
                </>}
              </div></td>
            </tr>)}</tbody>
          </DataTable> : resource.data.length ? <EmptyState heading="h3" title="找不到符合的 Agent"
            action={<Button compact onClick={() => setQuery('')}>清除搜尋</Button>} /> : <EmptyState title="尚無公司 Agent" text="新增 Agent 後，即可將它分配給 Workspace。" heading="h3" />}
        </Panel> : null}
      </>} />
  </>;
}

export function CompanyAgentRuntimeSettings({ agent, showSkills = true }: { agent: CompanyAgent; showSkills?: boolean }) {
  if (agent.kind === 'remote') return <p>遠端 A2A · 能力 <code>{agent.capability}</code>
    {agent.pricing ? ' · ' + formatAgentPrice(agent.pricing) : null}</p>;
  return <div className="agent-inspector-settings">
    <dl className="enterprise-values">
      <div><dt>能力</dt><dd><code>{agent.capability}</code></dd></div>
      <div><dt>模型路由</dt><dd>{modelRoutes[agent.model_route]}</dd></div>
      <div><dt>Provider／Model</dt><dd><code>{agent.provider_id}／{agent.model_id}</code></dd></div>
      {agent.model_route !== 'external' ? <div><dt>每件任務模型請求上限</dt><dd>{agent.model_requests} 次</dd></div> : null}
      <div className="agent-inspector-pricing"><dt>每筆成功任務費率</dt><dd>{formatAgentPrice(agent.pricing)}</dd></div>
      <div><dt>工具白名單</dt><dd>{agent.tools?.length ? <IdentifierList values={agent.tools} /> : '無'}</dd></div>
      {showSkills ? <div><dt>核准 Skill</dt><dd><AgentSkillList skills={agent.skills} /></dd></div> : null}
    </dl>
    {agent.harness ? <details key={agent.id} className="admin-details">
      <summary>檢視平台 Harness</summary>
      <p className="agent-inspector-instructions">{agent.harness}</p>
    </details> : <p className="ag-hint">平台 Harness 未設定。</p>}
    {showSkills && agent.agent_resources ? <ResourceDisclosure label="Harness 與 Skill 引用">
      <CatalogResourceValues value={agent.agent_resources} />
    </ResourceDisclosure> : null}
  </div>;
}

export function AgentSkillList({ skills }: { skills: string[] }) {
  return skills?.length ? <IdentifierList values={skills} /> : '零個 Skill';
}

function changedSettings(agent: CompanyAgent, settings: CompanyAgentSettings): Partial<CompanyAgentSettings> {
  const fields = Object.keys(settings) as (keyof CompanyAgentSettings)[];
  return Object.fromEntries(fields
    .filter(key => configValueJSON(agent[key]) !== configValueJSON(settings[key]))
    .map(key => [key, settings[key]]));
}

function readPositiveInteger(data: FormData, name: string) {
  const value = BigInt(field(data, name));
  if (value < 1n || value > 9223372036854775807n) throw new AdminError(400, 'invalid_request');
  return value.toString();
}

export function CompanyAgentForm({ request, agent, onSave, onCancel, release }: {
  request?: AdminRequest;
  agent?: CompanyAgent; onSave: (id: string, settings: CompanyReleaseSettings, reason: string) => Promise<void>; onCancel: () => void;
  release?: { reason?: string; editLifecycle?: boolean };
}) {
  const [route, setRoute] = useState<AgentModelRoute>(agent?.model_route ?? 'gateway');
  const [priceKind, setPriceKind] = useState<AgentPricing['kind']>(agent?.pricing?.kind ?? 'free');
  const [currency, setCurrency] = useState(agent?.pricing?.currency ?? '');
  const [resources, setResources] = useState(agent?.agent_resources ?? emptyCatalogResources);
  const includeResources = Boolean(agent?.agent_resources || Object.values(resources).some(items => items.length));
  const managed = route === 'gateway' || route === 'node_direct';
  const fixed = priceKind === 'fixed';
  const initialPrice = agent?.pricing?.kind === 'fixed' ? agent.pricing : undefined;
  const digits = /^[A-Z]{3}$/.test(currency) ? currencyFractionDigits(currency) : undefined;
  const amountPattern = digits === undefined ? '[0-9]+(\\.[0-9]+)?'
    : digits ? `[0-9]+(\\.[0-9]{1,${digits}})?` : '[0-9]+';

  if (agent?.kind === 'remote') return <p>遠端 Agent 請由遠端目錄同步與覆核。</p>;
  return <AdminForm title={agent ? `編輯 ${agent.id}` : '新增公司 Agent 設定'} submit={release ? '儲存草稿' : '儲存公司 Agent'}
    className="admin-form-wide" focusOnMount onCancel={onCancel} onSave={data => onSave(agent?.id ?? field(data, 'id'), {
      name: field(data, 'name').trim(), enabled: data.has('enabled'), capability: field(data, 'capability'),
      model_route: route, provider_id: field(data, 'provider_id'), model_id: field(data, 'model_id'),
      model_requests: managed ? readPositiveInteger(data, 'model_requests') : '0',
      tools: ids(data, 'tools'), harness: field(data, 'harness'), skills: ids(data, 'skills'),
      ...(includeResources ? { agent_resources: resources } : {}),
      pricing: {
        kind: priceKind, amount_minor: !fixed ? '0' : release ? readPriceMinor(field(data, 'amount'), currency) : readPositiveInteger(data, 'amount_minor'),
        currency: fixed ? currency : '',
      },
      ...lifecycleEdits(data, agent?.lifecycle),
    }, field(data, 'change_reason_code'))}>
    {release ? <TextField label="變更原因代碼" name="change_reason_code" required {...identifier}
      defaultValue={release.reason} hint="填入可供稽核的代碼，例如 initial_release。" /> : null}
    <div className="admin-policy-grid">
      <fieldset className="admin-policy-side ag-stack">
        <legend>基本與執行設定</legend>
        <TextField label="Agent ID" name="id" required={!agent} readOnly={Boolean(agent)} defaultValue={agent?.id}
          hint={agent ? 'ID 建立後固定。' : idHint} {...identifier} />
        <TextField label="名稱" name="name" required maxLength={256} defaultValue={agent?.name} />
        <TextField label="能力" name="capability" required defaultValue={agent?.capability} hint={idHint} {...identifier} />
        <label className="admin-check"><input type="checkbox" name="enabled" defaultChecked={agent?.enabled ?? true} />啟用 Agent</label>
        <Field label="模型路由">{control => <select {...control} name="model_route" value={route}
          onChange={event => setRoute(event.currentTarget.value as AgentModelRoute)}>
          {Object.entries(modelRoutes).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
        </select>}</Field>
        <div className="admin-fields">
          <TextField label="Provider ID" name="provider_id" required defaultValue={agent?.provider_id} {...identifier} />
          <TextField label="模型 ID" name="model_id" required defaultValue={agent?.model_id} maxLength={256} pattern="[^\s\p{Cc}]+"
            autoCapitalize="none" spellCheck={false}
            hint={managed ? '填入此 Provider 中啟用對應路由的模型。' : '填入 AI Manager Provider 宣告的模型或能力。'} />
        </div>
        <fieldset className="admin-fields" hidden={!managed} disabled={!managed} aria-label="模型請求限制">
          <TextField label="每件任務模型請求上限" name="model_requests" {...positiveInteger}
            required={managed} defaultValue={agent?.model_requests && agent.model_requests !== '0' ? agent.model_requests : '1'} />
        </fieldset>
      </fieldset>
      <fieldset className="admin-policy-side ag-stack">
        <legend>工具、Harness 與 Skill</legend>
        <TextAreaField label="工具白名單" name="tools" rows={3} hint={listHint} spellCheck={false} defaultValue={agent?.tools?.join('\n')} />
        <TextAreaField label="平台 Harness" name="harness" rows={4} maxLength={32768} defaultValue={agent?.harness} />
        <TextAreaField label="核准 Skill" name="skills" rows={3} hint={listHint} spellCheck={false} defaultValue={agent?.skills?.join('\n')} />
      </fieldset>
    </div>
    {request ? <ResourceDisclosure label="Harness 引用與文字 Skill">
      <CatalogResourceFields request={request} value={resources} onChange={setResources} />
    </ResourceDisclosure> : null}
    {release?.editLifecycle ? <fieldset className="admin-policy-side ag-stack">
      <legend>責任人與用途</legend>
      <TextField label="責任人識別碼" name="owner_actor_id" {...identifier} autoCorrect="off" autoComplete="off"
        defaultValue={agent?.lifecycle?.owner_actor_id ?? ''} hint="使用已登入過 Gateway 的企業帳戶識別碼。留空可清除。" />
      <TextAreaField label="用途" name="purpose" rows={3} maxLength={1000} defaultValue={agent?.lifecycle?.purpose ?? ''}
        hint="說明此 Agent 的用途，最多 1,000 字元。留空可清除。" />
    </fieldset> : null}
    <fieldset className="admin-policy-side ag-stack admin-form">
      <legend>任務計價</legend>
      <Field label="計價方式">{control => <select {...control} name="pricing_kind" value={priceKind}
        onChange={event => setPriceKind(event.currentTarget.value === 'fixed' ? 'fixed' : 'free')}>
        <option value="free">免費</option>
        <option value="fixed">每個成功任務固定費率</option>
      </select>}</Field>
      <fieldset className="admin-fields admin-numeric" hidden={!fixed} disabled={!fixed} aria-label="固定費率">
        <TextField label="幣別" name="currency" hint="三個英文字母，例如 TWD。" required={fixed} pattern="[A-Z]{3}"
          maxLength={3} autoCapitalize="characters" spellCheck={false} value={currency}
          onChange={event => setCurrency(event.currentTarget.value.toUpperCase())} />
        {release ? <TextField label="金額（主要貨幣單位）" name="amount" inputMode="decimal" required={fixed}
          pattern={amountPattern} maxLength={20} defaultValue={initialPrice ? priceInput(initialPrice) : undefined}
          hint={digits === undefined ? '按所選幣別輸入每筆成功任務的費率。' : digits ? `最多 ${digits} 位小數。` : '此幣別使用整數金額。'} />
          : <TextField label="金額（最小貨幣單位）" name="amount_minor" {...positiveInteger}
            required={fixed} defaultValue={initialPrice?.amount_minor} />}
      </fieldset>
    </fieldset>
  </AdminForm>;
}


function lifecycleEdits(data: FormData, initial?: Partial<AgentLifecycleSettings>) {
  const lifecycle: Partial<AgentLifecycleSettings> = {};
  for (const key of ['owner_actor_id', 'purpose'] as const) {
    if (!data.has(key)) continue;
    const value = field(data, key);
    if (value !== (initial?.[key] ?? '')) lifecycle[key] = value.trim() ? value : null;
  }
  return Object.keys(lifecycle).length ? { lifecycle } : {};
}
