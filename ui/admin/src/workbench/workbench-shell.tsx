import { createContext, useCallback, useContext, useEffect, useId, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import type { ReactNode, RefObject } from 'react';
import { Breadcrumbs, Button, ConsoleShell, Notice } from '@agent-gateway/ui';
import { CorgiMark, NavIcon } from '../brand';
import { ProjectListFocus } from '../projects/project-list-link';
import { useAdminAction } from '../components';
import { confirmLeave } from '../unsaved-changes';
import { platformPage } from './workbench-access';
import type { AdminPage } from '../routes';

const TopbarSlot = createContext<HTMLDivElement | null>(null);

function TopbarTitle({ children }: { children: ReactNode }) {
  const slot = useContext(TopbarSlot);
  return slot ? createPortal(children, slot) : null;
}

export function DetailHeader({ title, id, backHref, backLabel, idLabel = 'ID', focusHeading = false, headingRef, metadata }: {
  title: string; id?: string; backHref: string; backLabel: string; idLabel?: string; focusHeading?: boolean;
  headingRef?: RefObject<HTMLHeadingElement | null>; metadata?: ReactNode;
}) {
  const attachHeading = useCallback((node: HTMLHeadingElement | null) => {
    if (headingRef) headingRef.current = node;
    if (focusHeading) node?.focus();
  }, [focusHeading, headingRef, id]);
  return <TopbarTitle><div className="project-page-header">
    <a className="project-back" href={backHref} aria-label={backLabel} title={backLabel}><NavIcon name="back" /></a>
    <div className="project-page-title">
      <h1 tabIndex={focusHeading || headingRef ? -1 : undefined} ref={attachHeading}>{title}</h1>
      {id && id !== title ? <span className="project-page-id"><span className="ag-sr-only">{idLabel} </span><code>{id}</code></span> : null}
      {metadata}
    </div>
  </div></TopbarTitle>;
}

export type NavigationPage = Exclude<AdminPage, 'scope'>;
export const adminNavigation: readonly {
  label: string; pages: readonly (readonly [NavigationPage, string])[];
}[] = [
  { label: '總覽', pages: [['overview', '公司概況']] },
  { label: '專案管理', pages: [['projects', '專案與工作區'], ['transfers', '子專案移轉'], ['registrations', '註冊審核中心'], ['api-keys', 'API Key'], ['access', '成員及權限']] },
  { label: 'AI 管理', pages: [['providers', 'AI Manager 與模型'], ['company-agents', '公司 Agent'],
    ['agent-resources', '技能與執行設定'], ['rudy', 'Rudy 接入設定']] },
  { label: '工作流程', pages: [['workflows', '執行紀錄'], ['release-inbox', '待審收件匣']] },
  { label: '監控與分析', pages: [['tasks', 'Agent 任務'], ['costs', '成本與預算'], ['nodes', '執行節點']] },
  { label: '系統管理', pages: [['key-requests', 'Key 申請單'], ['key-reviews', 'Key 複核'], ['key-leak-report', '外洩通報'],
    ['governance-settings', '治理設定'], ['event-subscriptions', '事件訂閱'], ['audit', '稽核紀錄']] },
];

const aliases: Partial<Record<NavigationPage, string>> = {
  providers: '供應商 供應服務 provider model', projects: 'workspace project', access: '身分 存取權 角色 授權',
  'agent-resources': 'harness skill', overview: '待處理 待辦', workflows: '工作流程',
};

export function searchNavigation(term: string, allowed: (page: NavigationPage) => boolean) {
  const keyword = term.trim().toLowerCase();
  return adminNavigation.map(group => ({ ...group, pages: group.pages.filter(([id, label]) =>
    allowed(id) && [group.label, label, id, aliases[id]].some(value => value?.toLowerCase().includes(keyword))),
  })).filter(group => group.pages.length);
}

function readFavorites(key?: string): NavigationPage[] {
  if (!key) return [];
  try {
    const saved: unknown = JSON.parse(window.localStorage.getItem(key) ?? '[]');
    if (Array.isArray(saved)) return adminNavigation.flatMap(group => group.pages)
      .map(([id]) => id).filter(id => saved.includes(id));
  } catch { /* Storage is optional. */ }
  return [];
}

function QuickSearch({ canNavigate, href, hint }: {
  canNavigate: (page: NavigationPage) => boolean;
  href: (page: NavigationPage) => string;
  hint: (page: NavigationPage) => ReactNode;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const input = useRef<HTMLInputElement>(null);
  const listId = useId();
  const [term, setTerm] = useState('');
  const [active, setActive] = useState(0);
  const results = searchNavigation(term, canNavigate).flatMap(group =>
    group.pages.map(([id, label]) => ({ id, label, group: group.label })));
  const open = useCallback(() => {
    if (!dialog.current?.open) dialog.current?.showModal();
    input.current?.focus();
    input.current?.select();
  }, []);
  useEffect(() => {
    function shortcut(event: KeyboardEvent) {
      if (!event.isComposing && (event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 'k') {
        event.preventDefault();
        open();
      }
    }
    window.addEventListener('keydown', shortcut);
    return () => window.removeEventListener('keydown', shortcut);
  }, [open]);
  useEffect(() => {
    if (dialog.current?.open) dialog.current.querySelector('[aria-selected="true"]')?.scrollIntoView({ block: 'nearest' });
  }, [active, term]);
  function navigate(id: NavigationPage) {
    dialog.current?.close();
    window.location.hash = href(id);
  }
  return <>
    <button type="button" className="admin-search-open" aria-haspopup="dialog" aria-keyshortcuts="Control+k Meta+k"
      onClick={open}>搜尋<span> ⌘K / Ctrl K</span></button>
    <dialog ref={dialog} className="admin-search" aria-label="搜尋功能" onClose={() => { setTerm(''); setActive(0); }}>
      <div>
        <input ref={input} role="combobox" autoComplete="off" aria-autocomplete="list" aria-label="搜尋功能"
          aria-expanded="true" aria-controls={listId} aria-activedescendant={results[active] ? listId + active : undefined}
          placeholder="搜尋功能或群組" value={term} onChange={event => { setTerm(event.target.value); setActive(0); }}
          onKeyDown={event => {
            if (event.nativeEvent.isComposing || !results.length) return;
            if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
              event.preventDefault();
              setActive((active + (event.key === 'ArrowDown' ? 1 : -1) + results.length) % results.length);
            } else if (event.key === 'Enter' && results[active]) {
              event.preventDefault();
              navigate(results[active].id);
            }
          }} />
        <button type="button" onClick={() => dialog.current?.close()}>關閉</button>
      </div>
      <ul id={listId} role="listbox" aria-label="搜尋結果">
        {results.map(({ id, label, group }, index) =>
          <li role="option" key={id} id={listId + index} aria-selected={index === active}
            onClick={() => navigate(id)}><small>{group}</small>{label}{hint(id)}</li>)}
      </ul>
      {!results.length ? <p role="status">找不到功能。<button type="button" onClick={() => {
        setTerm(''); input.current?.focus();
      }}>清除搜尋</button></p> : null}
    </dialog>
  </>;
}

export function WorkbenchShell({ page, home, canNavigate, href, workspace, project, location, scopePicker, roles, actor, deployment, preferenceKey, controls, topbarAction, onLogout, children }: {
  page: AdminPage; home: string; canNavigate: (page: NavigationPage) => boolean; href: (page: NavigationPage) => string;
  workspace?: string; project?: string; location?: string; scopePicker: ReactNode;
  roles: string; preferenceKey?: string; actor?: string; deployment?: string; controls?: ReactNode; topbarAction?: ReactNode;
  onLogout: () => Promise<void>; children: ReactNode;
}) {
  const [titleSlot, setTitleSlot] = useState<HTMLDivElement | null>(null);
  const projectListFocus = useRef<string | null>(null);
  const { busy, error, run } = useAdminAction();
  const [favorites, setFavorites] = useState(() => readFavorites(preferenceKey));
  const groups = searchNavigation('', canNavigate);
  const saved = groups.flatMap(group => group.pages).filter(([id]) => favorites.includes(id));
  function toggle(id: NavigationPage) {
    const next = favorites.includes(id) ? favorites.filter(item => item !== id) : [...favorites, id];
    setFavorites(next);
    if (preferenceKey) {
      try { window.localStorage.setItem(preferenceKey, JSON.stringify(next)); }
      catch { /* Keep this session's choices in memory. */ }
    }
  }
  const hint = (id: NavigationPage) => workspace && platformPage(id, { project_id: project })
    ? <small>將切換至全平台</small> : null;
  const scopeLabel = workspace ?? (platformPage(page, {}) ? '全平台' : '授權範圍');
  const title = location ?? adminNavigation.flatMap(group => group.pages).find(([id]) => id === page)?.[1] ?? '授權範圍';
  useEffect(() => {
    if (page !== 'projects') projectListFocus.current = null;
    document.title = `${title} · Corgi 管理台`;
    return () => { document.title = 'Corgi 管理台'; };
  }, [page, title]);

  const navigation = [...(saved.length ? [{ label: '收藏', pages: saved }] : []), ...groups].map(group =>
    <div key={group.label} className="admin-nav-group">
      <span>{group.label}</span>
      <ul>{group.pages.map(([id, label]) => <li key={id}>
        <a href={href(id)} aria-label={label} aria-description={hint(id) ? '將切換至全平台' : undefined}
          aria-current={page === id ? 'page' : undefined}>
          <NavIcon name={id} /><span>{label}{hint(id)}</span>
        </a>
        <button type="button" aria-label={`收藏${label}`} aria-pressed={favorites.includes(id)}
          title={favorites.includes(id) ? '取消收藏' : '加入收藏'} onClick={() => toggle(id)}>
          {favorites.includes(id) ? '★' : '☆'}
        </button>
      </li>)}</ul>
    </div>);
  return <ConsoleShell className="admin-shell" navigation={navigation} navigationToggleLabel={groups.length ? '導覽' : undefined}
    brand={<a href={home} className="corgi-brand" aria-label="Corgi 首頁"><CorgiMark />Corgi</a>}
    topbar={<div className="admin-topbar">
      <header className="admin-mast">
        <Breadcrumbs parents={[scopeLabel, ...(project && project !== title ? [project] : [])]} current={title} />
        <QuickSearch key={JSON.stringify([page, workspace, project])} canNavigate={canNavigate} href={href} hint={hint} />
        {topbarAction}
        <WorkspaceMenu workspace={workspace}>
          {scopePicker}
          <dl className="admin-account-info">
            <div><dt>目前身分</dt><dd>{roles}{actor ? <code>{actor}</code> : null}</dd></div>
            <div><dt>目前部署</dt><dd>{deployment ?? `${window.location.host}${new URL('.', window.location.href).pathname}`}</dd></div>
          </dl>
          {error ? <Notice message={error} /> : null}
          <Button disabled={busy} onClick={() => { if (confirmLeave()) void run(onLogout); }}>{busy ? '登出中…' : '登出'}</Button>
        </WorkspaceMenu>
      </header>
      <div className="admin-topbar-title" ref={setTitleSlot} />
    </div>}>
    {controls}
    <TopbarSlot.Provider value={titleSlot}><ProjectListFocus.Provider value={projectListFocus}>
      {children}
    </ProjectListFocus.Provider></TopbarSlot.Provider>
  </ConsoleShell>;
}

function WorkspaceMenu({ workspace, children }: { workspace?: string; children: ReactNode }) {
  const menu = useRef<HTMLDetailsElement>(null);
  const summary = useRef<HTMLElement>(null);
  const title = useId();
  useEffect(() => {
    function dismiss(event: PointerEvent) {
      if (menu.current?.open && event.target instanceof Node && !menu.current.contains(event.target)) menu.current.open = false;
    }
    document.addEventListener('pointerdown', dismiss);
    return () => document.removeEventListener('pointerdown', dismiss);
  }, []);
  return <details className="admin-account" ref={menu} onKeyDown={event => {
    if (event.key !== 'Escape' || !event.currentTarget.open || event.defaultPrevented) return;
    if (CSS.supports('selector(select:open)') && event.currentTarget.querySelector('select:open')) return;
    event.currentTarget.open = false;
    summary.current?.focus();
  }} onBlur={event => {
    if (event.relatedTarget && !event.currentTarget.contains(event.relatedTarget)) event.currentTarget.open = false;
  }}>
    <summary ref={summary} aria-label={workspace ? `工作環境與帳戶 · ${workspace}` : 'Workspace 與帳戶'} title={workspace}>
      <span>{workspace ?? <>Workspace／<span>帳戶</span></>}</span>
    </summary>
    <div className="admin-account-panel" role="group" aria-labelledby={title}>
      <strong id={title}>工作環境</strong>{children}
    </div>
  </details>;
}
