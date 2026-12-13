import { useContext, useState } from 'react';
import { Button } from '@agent-gateway/ui';
import { NavIcon } from '../brand';
import { AdminForm, field, identifier, idHint, TextField } from '../components';
import type { AdminRequest, AdminScope, AdminSession } from '../api';
import { Rudy, rudyScopeAllowed } from './rudy-context';
import { scopedHref } from '../routes';
import { RudyActionPreview } from './rudy-action-preview';
import { RudyWorkspace } from './rudy-workspace';
import './rudy-actions.css';

// Keywords rank the caller's authorized destinations only. Chat text never supplies a URL or a write payload.
const topics: Record<string, RegExp> = {
  tasks: /任務|排錯|失敗|重試|task/i,
  providers: /供應商|模型|provider|model/i,
  costs: /成本|預算|費用|用量|花費|帳單|cost|budget/i,
  projects: /專案|工作區|工作空間|project|workspace/i,
  overview: /總覽|概況|儀表板|dashboard/i,
  access: /角色|權限|身分|存取|授權/i,
  rudy: /接入|客服|gateway|rudy.*設定/i,
  workflows: /流程|workflow/i,
  nodes: /節點|worker|manager/i,
  'company-agents': /公司.*agent|代理人|智能體/i,
  'agent-resources': /技能|skill|harness/i,
  'release-inbox': /待審|收件匣|發布/i,
  'key-requests': /申請|金鑰|key/i,
  'key-reviews': /複核/i,
  'key-leak-report': /外洩|通報/i,
  'event-subscriptions': /事件|訂閱|投遞/i,
  'governance-settings': /治理/i,
  audit: /稽核|操作紀錄/i,
};

export interface RudyActionPreviewProps {
  request: AdminRequest;
  session: AdminSession;
  scope: AdminScope;
  question?: string;
}

export function RudyActions(props: Omit<RudyActionPreviewProps, 'session'>) {
  const { scope, question } = props;
  const access = useContext(Rudy);
  const [query, setQuery] = useState('');
  const [creating, setCreating] = useState(false);
  if (!access) return null;
  const { createWorkspace, session } = access;
  const links = access.links.filter(link => link.href !== window.location.hash);
  const term = query.trim().toLowerCase();
  const matches = links.filter(({ id, label }) =>
    label.toLowerCase().includes(term) || id.includes(term) || topics[id]?.test(term));
  const suggestions = question
    ? links.filter(({ id, label }) => topics[id]?.test(question) || question.includes(label)).slice(0, 2)
    : [...links].sort((a, b) => priority(b.id) - priority(a.id)).slice(0, 3);
  const offerCreate = createWorkspace && (access.preview || session?.actor.kind === 'human' && !scope.workspace_id) && (!question || /工作區|工作空間|workspace/i.test(question));
  const destination = ({ id, label, href }: typeof links[number]) =>
    <a key={id} href={href}>前往 {label}<NavIcon name="back" /></a>;

  if (creating && offerCreate && session) return <>
    <RudyWorkspace request={props.request} visible={session.workspaces} inline />
    <Button onClick={() => setCreating(false)}>返回對話</Button>
  </>;
  if (creating && access.preview && createWorkspace) return <AdminForm title="新增 Workspace" focusOnMount
    submit="確認建立 Workspace" onCancel={() => setCreating(false)}
    onSave={async (data, form) => {
      const workspace = await createWorkspace({ id: field(data, 'id'), name: field(data, 'name').trim() });
      if (!form.isConnected) return;
      setCreating(false);
      window.location.hash = scopedHref('projects', { workspace_id: workspace.id });
    }}>
    <TextField label="Workspace ID" name="id" required hint={idHint} {...identifier} />
    <TextField label="名稱" name="name" required pattern=".*\S.*" />
    <p className="ag-hint">確認後會在平台新增工作區，並開啟它的專案清單。</p>
  </AdminForm>;

  return <>
    {session && rudyScopeAllowed(session, scope) && <RudyActionPreview {...props} session={session} />}
    <nav className="rudy-actions" aria-label="Rudy 操作建議">
    {suggestions.map(destination)}
    {offerCreate && <Button compact variant="secondary" onClick={() => setCreating(true)}>在這裡新增 Workspace
      <svg aria-hidden="true" width="16" height="16" viewBox="0 0 16 16" stroke="currentColor" strokeWidth="1.5"><path d="M8 2v12M2 8h12" /></svg>
    </Button>}
    {links.length > suggestions.length && <details>
      <summary>搜尋工作台頁面</summary>
      <input className="ag-input" type="search" aria-label="搜尋工作台頁面" placeholder="輸入頁名或關鍵字"
        value={query} onChange={event => setQuery(event.target.value)} />
      {matches.length ? matches.map(destination) : <p className="ag-hint" role="status">找不到符合的頁面，請換個關鍵字。</p>}
    </details>}
  </nav></>;
}

function priority(id: string) {
  return ['costs', 'providers', 'tasks'].indexOf(id);
}
