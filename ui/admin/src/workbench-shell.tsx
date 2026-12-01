import { createContext, useCallback, useContext, useEffect, useId, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import type { ReactNode, RefObject } from 'react';
import { AppFrame, Button, Notice } from '@agent-gateway/ui';
import { CorgiMark, NavIcon } from './brand';
import { ProjectListFocus } from './project-list-link';
import { useAdminAction } from './components';
import type { AdminPage } from './routes';

const TopbarSlot = createContext<HTMLDivElement | null>(null);

export function TopbarTitle({ children }: { children: ReactNode }) {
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
  { label: '治理', pages: [['company-agents', '公司 Agent'], ['agent-resources', 'Harness 與 Skill'], ['projects', 'Projects'], ['release-inbox', '待審收件匣']] },
  { label: '維運', pages: [['tasks', 'Agent 任務'], ['nodes', '執行節點'], ['workflows', '工作流程']] },
  { label: '查證', pages: [['audit', '稽核紀錄'], ['costs', '成本與預算']] },
];

export function WorkbenchShell({ page, home, canNavigate, href, scope, roles, actor, deployment, controls, onLogout, children }: {
  page: AdminPage; home: string; canNavigate: (page: NavigationPage) => boolean; href: (page: NavigationPage) => string;
  scope: ReactNode; roles: string; actor?: string; deployment?: string; controls?: ReactNode;
  onLogout: () => Promise<void>; children: ReactNode;
}) {
  const [titleSlot, setTitleSlot] = useState<HTMLDivElement | null>(null);
  const [menuOpen, setMenuOpen] = useState(false);
  const menuButton = useRef<HTMLButtonElement>(null);
  const main = useRef<HTMLElement>(null);
  const menuId = useId();
  const mainId = useId();
  const projectListFocus = useRef<string | null>(null);
  const { busy, error, run } = useAdminAction();
  const groups = adminNavigation.map(group => ({ ...group, pages: group.pages.filter(([id]) => canNavigate(id)) }));
  const title = adminNavigation.flatMap(group => group.pages).find(([id]) => id === page)?.[1] ?? '授權範圍';
  useEffect(() => {
    if (page !== 'projects') projectListFocus.current = null;
    document.title = `${title} · Corgi 管理台`;
    return () => { document.title = 'Corgi 管理台'; };
  }, [page, title]);

  return <AppFrame className="ag-ui ag-console admin-shell">
    <a className="ag-skip-link" href={`#${mainId}`} onClick={event => {
      event.preventDefault();
      main.current?.focus();
    }}>跳到主要內容</a>
    <div className="ag-console-rail" onKeyDown={event => {
      if (event.key === 'Escape' && menuOpen) {
        setMenuOpen(false);
        menuButton.current?.focus();
      }
    }}>
      <div className="ag-console-brand">
        <a href={home} className="corgi-brand" onClick={() => setMenuOpen(false)}><CorgiMark /><span>Corgi<small>Agent Gateway</small></span></a>
        <button type="button" ref={menuButton} className="admin-menu-toggle" aria-expanded={menuOpen} aria-controls={menuId}
          onClick={() => setMenuOpen(open => !open)}>導覽</button>
      </div>
      <nav id={menuId} className="ag-console-nav" aria-label="主要導覽" data-open={menuOpen} onClick={event => {
        if (menuOpen && (event.target as Element).closest('a')) {
          setMenuOpen(false);
          main.current?.focus();
        }
      }}>
        {groups.filter(group => group.pages.length).map(group => <div key={group.label ?? 'overview'} className="admin-nav-group">
          {group.label ? <span>{group.label}</span> : null}
          {group.pages.map(([id, label]) => <a href={href(id)} key={id} aria-current={page === id ? 'page' : undefined}>
            <NavIcon name={id} />{label}
          </a>)}
        </div>)}
      </nav>
    </div>
    <main id={mainId} className="ag-console-main" tabIndex={-1} ref={main}>
      <header className="admin-topbar">
        <div className="admin-topbar-title" ref={setTitleSlot} />
        {scope}
        <details className="admin-account" onKeyDown={event => {
          if (event.key === 'Escape' && event.currentTarget.open) {
            event.currentTarget.open = false;
            event.currentTarget.querySelector('summary')?.focus();
          }
        }} onBlur={event => {
          if (event.relatedTarget && !event.currentTarget.contains(event.relatedTarget)) event.currentTarget.open = false;
        }}>
          <summary>帳戶</summary>
          <div className="admin-account-panel">
            <strong>{roles}</strong>
            {actor ? <code>{actor}</code> : null}
            <dl><dt>目前部署</dt><dd>{deployment ?? `${window.location.host}${new URL('.', window.location.href).pathname}`}</dd></dl>
            <Button compact disabled={busy} onClick={() => { void run(onLogout); }}>{busy ? '登出中…' : '登出'}</Button>
          </div>
        </details>
        {controls}
      </header>
      <div className="ag-console-content">
        {error ? <Notice message={error} /> : null}
        <TopbarSlot.Provider value={titleSlot}><ProjectListFocus.Provider value={projectListFocus}>
          {children}
        </ProjectListFocus.Provider></TopbarSlot.Provider>
      </div>
    </main>
  </AppFrame>;
}
