import { useLayoutEffect, useRef } from 'react';
import type { ReactNode } from 'react';
import { DetailHeader } from './workbench/workbench-shell';
import { StatusBadge } from '@agent-gateway/ui';
import type { AdminScope, CompanyAgent } from './api';
import { adminHref, agentSelectionHref } from './routes';

export function AgentSelectionLink({ id, selectedId, workspace, remote, children }: {
  id: string; selectedId?: string; remote?: boolean; workspace?: Required<AdminScope>; children: ReactNode;
}) {
  return <a className="admin-row-link" href={!remote ? agentSelectionHref(id, workspace) : adminHref('company-agents', { query: { agent_id: id } })} data-agent-id={id}
    aria-current={id === selectedId ? 'true' : undefined}>{children}</a>;
}

export function AgentWorkbench({ selectedId, backHref, list, detail, detailTitle = 'Agent 詳情' }: {
  selectedId?: string; backHref: string; list: ReactNode; detail: ReactNode; detailTitle?: string;
}) {
  const listRegion = useRef<HTMLDivElement>(null);
  const previousId = useRef<string | undefined>(undefined);
  const scrollPosition = useRef<{ target: Element; top: number } | undefined>(undefined);
  useLayoutEffect(() => {
    if (!selectedId && previousId.current) {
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
      {selectedId ? <section aria-label={detailTitle} className="ag-panel agent-workbench-detail">
        <DetailHeader title={detailTitle} id={selectedId} idLabel="Agent ID" backHref={backHref} backLabel="返回 Agent 清單" focusHeading />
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
