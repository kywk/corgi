import { createContext, useCallback, useContext, useEffect, useId, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import type { ReactNode, RefObject } from 'react';
import { Breadcrumbs, Button, ConsoleShell, Notice } from '@agent-gateway/ui';
import { CorgiMark, NavIcon } from './brand';
import { ProjectListFocus } from './project-list-link';
import { useAdminAction } from './components';
import type { AdminPage } from './routes';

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
  label?: string; pages: readonly (readonly [NavigationPage, string])[];
}[] = [
  { pages: [['overview', '公司概況']] },
  { label: '專案營運', pages: [['projects', 'Projects'], ['tasks', 'Agent 任務'], ['workflows', '工作流程'], ['costs', '成本與預算']] },
  { label: '配置與發布', pages: [['company-agents', '公司 Agent'], ['agent-resources', 'Harness 與 Skill'], ['release-inbox', '待審收件匣']] },
  { label: '基礎設施', pages: [['providers', 'Provider 與模型'], ['rudy', 'Rudy 接入設定'], ['key-requests', 'Key 申請單'], ['key-reviews', 'Key 複核'], ['nodes', '執行節點']] },
  { label: '權限與追查', pages: [['access', '身分與存取權'], ['governance-settings', '治理設定'], ['audit', '稽核紀錄'], ['event-subscriptions', '事件訂閱'], ['key-leak-report', '外洩通報']] },
];

export function WorkbenchShell({ page, home, canNavigate, href, workspace, project, location, scopePicker, roles, actor, deployment, controls, topbarAction, onLogout, children }: {
  page: AdminPage; home: string; canNavigate: (page: NavigationPage) => boolean; href: (page: NavigationPage) => string;
  workspace?: string; project?: string; location?: string; scopePicker: ReactNode;
  roles: string; actor?: string; deployment?: string; controls?: ReactNode; topbarAction?: ReactNode;
  onLogout: () => Promise<void>; children: ReactNode;
}) {
  const [titleSlot, setTitleSlot] = useState<HTMLDivElement | null>(null);
  const projectListFocus = useRef<string | null>(null);
  const { busy, error, run } = useAdminAction();
  const [filter, setFilter] = useState('');
  const term = filter.trim().toLowerCase();
  const groups = adminNavigation.map(group => ({ ...group,
    pages: group.pages.filter(([id]) => canNavigate(id)),
  }));
  const title = location ?? adminNavigation.flatMap(group => group.pages).find(([id]) => id === page)?.[1] ?? '授權範圍';
  useEffect(() => {
    if (page !== 'projects') projectListFocus.current = null;
    setFilter('');
    document.title = `${title} · Corgi 管理台`;
    return () => { document.title = 'Corgi 管理台'; };
  }, [page, title]);

  const pageCount = groups.reduce((count, group) => count + group.pages.length, 0);
  const matches = groups.map(group => ({ ...group, pages: group.pages.filter(([id, label]) =>
    [group.label, label, id, id === 'projects' ? '專案 workspace' : ''].some(value => value?.toLowerCase().includes(term))),
  })).filter(group => group.pages.length);
  const navigation = <>
    {(pageCount > 5 || filter) ? <label className="admin-nav-search">
      <svg aria-hidden="true" width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2">
        <circle cx="10" cy="10" r="7" /><path d="m15 15 6 6" />
      </svg>
      <input type="search" aria-label="搜尋功能" placeholder="搜尋功能" value={filter}
        onChange={event => setFilter(event.currentTarget.value)}
        onKeyDown={event => {
          if (event.nativeEvent.isComposing) return;
          if (event.key === 'Escape' && filter) {
            event.stopPropagation();
            setFilter('');
          } else if (event.key === 'Enter') {
            event.currentTarget.closest('nav')?.querySelector<HTMLAnchorElement>('a')?.focus();
          }
        }} />
    </label> : null}
    {term && !matches.length ? <p role="status" className="admin-nav-empty">找不到功能，請換個關鍵字。</p> : null}
    {matches.map(group => <div key={group.label ?? 'overview'} className="admin-nav-group">
      {group.label ? <span>{group.label}</span> : null}
      <ul>{group.pages.map(([id, label]) => <li key={id}>
        <a href={href(id)} onClick={() => setFilter('')} aria-current={page === id ? 'page' : undefined}><NavIcon name={id} />{label}</a>
      </li>)}</ul>
    </div>)}
  </>;
  return <ConsoleShell className="admin-shell" navigation={navigation} navigationToggleLabel={pageCount ? '導覽' : undefined}
    brand={<a href={home} className="corgi-brand" aria-label="Corgi 首頁"><CorgiMark />Corgi</a>}
    topbar={<div className="admin-topbar">
      <header className="admin-mast">
        <Breadcrumbs parents={[workspace ?? '工作台', ...(project && project !== title ? [project] : [])]} current={title} />
        {topbarAction}
        <WorkspaceMenu workspace={workspace}>
          {scopePicker}
          <dl className="admin-account-info">
            <div><dt>目前身分</dt><dd>{roles}{actor ? <code>{actor}</code> : null}</dd></div>
            <div><dt>目前部署</dt><dd>{deployment ?? `${window.location.host}${new URL('.', window.location.href).pathname}`}</dd></div>
          </dl>
          {error ? <Notice message={error} /> : null}
          <Button disabled={busy} onClick={() => { void run(onLogout); }}>{busy ? '登出中…' : '登出'}</Button>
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
