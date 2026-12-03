import { useId, useRef, useState } from 'react';
import type { ReactNode } from 'react';

export function AppFrame({ children, className }: { children: ReactNode; className?: string }) {
  return <div className={className ? `ag-frame ${className}` : 'ag-frame'}>{children}</div>;
}

export function ConsoleShell({ brand, navigation, identity, children, className, topbar, navigationToggleLabel, navigationLabel = '主要導覽' }: {
  brand: ReactNode; navigation: ReactNode; identity?: ReactNode; children: ReactNode;
  className?: string; topbar?: ReactNode; navigationToggleLabel?: string; navigationLabel?: string;
}) {
  const mainId = useId();
  const navigationId = useId();
  const main = useRef<HTMLElement>(null);
  const toggle = useRef<HTMLButtonElement>(null);
  const [expanded, setExpanded] = useState(false);
  return <AppFrame className={`ag-ui ag-console${className ? ` ${className}` : ''}`}>
    <a className="ag-skip-link" href={`#${mainId}`} onClick={(event) => {
      // Hash-based hosts retain their route when the skip link moves focus.
      event.preventDefault();
      main.current?.focus();
    }}>跳到主要內容</a>
    <div className="ag-console-rail" data-collapsible={navigationToggleLabel ? true : undefined} onKeyDown={event => {
      if (event.key === 'Escape' && expanded) {
        setExpanded(false);
        toggle.current?.focus();
      }
    }}>
      <div className="ag-console-brand" onClick={event => {
        if (expanded && event.target instanceof Element && event.target.closest('a')) setExpanded(false);
      }}>
        {brand}
        {navigationToggleLabel ? <button type="button" className="ag-console-nav-toggle" ref={toggle}
          aria-controls={navigationId} aria-expanded={expanded} onClick={() => setExpanded(open => !open)}>
          {navigationToggleLabel}
        </button> : null}
      </div>
      <nav id={navigationId} aria-label={navigationLabel} className="ag-console-nav" data-open={navigationToggleLabel ? expanded : undefined}
        onClick={event => {
          if (expanded && event.target instanceof Element && event.target.closest('a') &&
            !event.metaKey && !event.ctrlKey && !event.shiftKey && !event.altKey) {
            setExpanded(false);
            main.current?.focus();
          }
        }}>{navigation}</nav>
      {identity ? <div className="ag-console-identity">{identity}</div> : null}
    </div>
    <main id={mainId} ref={main} className="ag-console-main" tabIndex={-1}>
      {topbar}<div className="ag-console-content">{children}</div>
    </main>
  </AppFrame>;
}

export function Breadcrumbs({ parents = [], current }: { parents?: readonly string[]; current: string }) {
  return <nav className="ag-breadcrumbs" aria-label="目前位置">
    <ol>
      {parents.map((part, index) => <li key={index} title={part}>
        <span>{part}</span><svg viewBox="0 0 8 12" width="8" height="12" aria-hidden="true">
          <path d="m2 2 4 4-4 4" fill="none" stroke="currentColor" strokeWidth="1.25" />
        </svg>
      </li>)}
      <li aria-current="page" title={current}><span>{current}</span></li>
    </ol>
  </nav>;
}

export function PageHeader({ title, description, actions }: {
  title: string; description?: string; actions?: ReactNode;
}) {
  return <header className="ag-page-header">
    <div><h1>{title}</h1>{description ? <p>{description}</p> : null}</div>
    {actions ? <div className="ag-actions">{actions}</div> : null}
  </header>;
}
