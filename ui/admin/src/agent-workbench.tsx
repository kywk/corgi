import { useId, useLayoutEffect, useRef } from 'react';
import type { ReactNode } from 'react';
import { NavIcon } from './brand';
import { StatusBadge } from '@agent-gateway/ui';
import type { AdminScope, CompanyAgent } from './api';
import { agentSelectionHref } from './routes';

export function AgentSelectionLink({ id, selectedId, workspace, children }: {
  id: string; selectedId?: string; workspace?: Required<AdminScope>; children: ReactNode;
}) {
  return <a className="admin-row-link" href={agentSelectionHref(id, workspace)} data-agent-id={id}
    aria-current={id === selectedId ? 'true' : undefined}>{children}</a>;
}

export function AgentWorkbench({ selectedId, backHref, list, detail, detailTitle = 'Agent 詳情' }: {
  selectedId?: string; backHref: string; list: ReactNode; detail: ReactNode; detailTitle?: string;
}) {
  const headingId = useId();
  const heading = useRef<HTMLHeadingElement>(null);
  const listRegion = useRef<HTMLDivElement>(null);
  const previousId = useRef<string | undefined>(undefined);
  const scrollPosition = useRef<{ target: Element; top: number } | undefined>(undefined);
  useLayoutEffect(() => {
    if (selectedId) {
      heading.current?.focus({ preventScroll: Boolean(listRegion.current?.getClientRects().length) });
    } else if (previousId.current) {
      const link = listRegion.current?.querySelector<HTMLElement>(`a[data-agent-id="${CSS.escape(previousId.current)}"]`);
      const saved = scrollPosition.current;
      if (saved) saved.target.scrollTop = saved.top;
      (link ?? listRegion.current)?.focus({ preventScroll: Boolean(link && saved) });
      scrollPosition.current = undefined;
    }
    previousId.current = selectedId;
  }, [selectedId]);

  return <div className="agent-workbench-boundary">
    <div className="agent-workbench" data-selected={Boolean(selectedId)}>
      <div ref={listRegion} className="agent-workbench-list" tabIndex={-1} onClickCapture={event => {
        if (event.button !== 0 || event.ctrlKey || event.metaKey || event.shiftKey || event.altKey ||
          !(event.target instanceof Element) || !event.target.closest('a[data-agent-id]')) return;
        const main = event.currentTarget.closest('main');
        const target = main && getComputedStyle(main).overflowY === 'auto' ? main : document.scrollingElement;
        if (target) scrollPosition.current = { target, top: target.scrollTop };
      }}>{list}</div>
      {selectedId ? <section aria-labelledby={headingId} className="ag-panel agent-workbench-detail">
        <header className="ag-panel-header agent-detail-header">
          <a className="project-back" href={backHref} aria-label="返回 Agent 清單" title="返回 Agent 清單"><NavIcon name="back" /></a>
          <h1 id={headingId} ref={heading} tabIndex={-1}>{detailTitle}</h1>
        </header>
        <div className="ag-panel-body ag-stack">
          {detail}
        </div>
      </section> : null}
    </div>
  </div>;
}

export function CompanyAgentStatus({ enabled }: { enabled: boolean }) {
  return <StatusBadge tone={enabled ? 'success' : 'neutral'}>{enabled ? '已啟用' : '已停用'}</StatusBadge>;
}

export function CompanyAgentSummary({ agent, action }: { agent: CompanyAgent; action?: ReactNode }) {
  return <>
    <dl className="agent-summary-values">
      <div><dt>範圍</dt><dd>公司目錄</dd></div>
      <div><dt>Agent ID</dt><dd><code>{agent.id}</code></dd></div>
      <div><dt>生效版本</dt><dd>{agent.revision == null ? '未提供' : `v${agent.revision}`}</dd></div>
      <div><dt>狀態</dt><dd><CompanyAgentStatus enabled={agent.enabled} /></dd></div>
    </dl>
    {action ? <div className="ag-actions">{action}</div> : null}
  </>;
}
