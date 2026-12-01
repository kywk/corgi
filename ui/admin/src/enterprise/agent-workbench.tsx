import { useLayoutEffect, useRef, useState } from 'react';
import type { ReactNode } from 'react';
import { Button, DataTable, EmptyState, Field } from '@agent-gateway/ui';
import type { CompanyAgent } from '../api';
import { CompanyAgentStatus } from '../company-agents';
import { Panel, TextField } from '../components';
import './agent-workbench.css';

type SortColumn = 'name' | 'revision';
type SortDirection = 'ascending' | 'descending';
type StatusFilter = 'all' | 'enabled' | 'disabled';
type ListControls = { query: string; status: StatusFilter; column: SortColumn; direction: SortDirection };
type ListState = { controls: ListControls; rowId: string; scroll: number; outerScroll: number };
type StoredViews = { owner: string; lists: Record<string, ListState> };

const defaults: ListControls = { query: '', status: 'all', column: 'name', direction: 'ascending' };
const collator = new Intl.Collator('zh-TW', { numeric: true, sensitivity: 'base' });
const storageKey = () => `corgi.agent-workbench.v1:${window.location.pathname}`;

function storedViews(): StoredViews | undefined {
  try { return JSON.parse(sessionStorage.getItem(storageKey()) ?? 'null') ?? undefined; }
  catch { return undefined; }
}

function listState(owner: string, scope: string): ListState {
  const stored = storedViews();
  return (stored?.owner === owner ? stored.lists?.[scope] : undefined) ?? {
    controls: defaults, rowId: '', scroll: 0, outerScroll: 0,
  };
}

function rememberList(owner: string, scope: string, state: ListState) {
  try {
    const stored = storedViews();
    const lists = stored?.owner === owner ? stored.lists : {};
    sessionStorage.setItem(storageKey(), JSON.stringify({ owner, lists: { ...lists, [scope]: state } }));
  } catch { /* The mounted list still keeps its state when storage is unavailable. */ }
}

export function clearAgentWorkbench() {
  try { sessionStorage.removeItem(storageKey()); } catch { /* Storage may be unavailable. */ }
}

function pageScroller(element: HTMLElement) {
  const main = element.closest('main');
  return main && ['auto', 'scroll'].includes(getComputedStyle(main).overflowY) ? main : document.scrollingElement;
}

interface AgentListRow { agent: CompanyAgent; revision?: number; secondary: ReactNode }

interface WorkbenchProps {
  owner: string;
  scope: string;
  rows?: AgentListRow[];
  listTitle: string;
  searchLabel: string;
  revisionLabel?: string;
  secondaryLabel: string;
  emptyTitle: string;
  emptyAction?: ReactNode;
  selectedId: string;
  hrefFor: (id: string) => string;
  inspector?: ReactNode;
  release?: ReactNode;
  releaseKey?: string;
  listActions?: ReactNode;
  listIntro?: ReactNode;
  listFooter?: ReactNode;
}

export function AgentWorkbench({ owner, scope, rows, listTitle, searchLabel, revisionLabel = '生效版本', secondaryLabel,
  emptyTitle, emptyAction, selectedId, hrefFor, inspector, release, releaseKey, listActions, listIntro, listFooter }: WorkbenchProps) {
  const [initial] = useState(() => listState(owner, scope));
  const [controls, setControls] = useState(initial.controls);
  const [lastRow, setLastRow] = useState(initial.rowId);
  const memory = useRef(initial);
  const master = useRef<HTMLDivElement>(null);
  const detail = useRef<HTMLDivElement>(null);
  const previous = useRef<{ id: string; release?: string }>(undefined);
  const restore = useRef<{ returning: boolean }>(undefined);
  const currentId = selectedId || lastRow;
  const { query, status, column, direction } = controls;
  const term = query.trim().toLowerCase();
  const matches = rows?.filter(({ agent }) => (status === 'all' || agent.enabled === (status === 'enabled')) &&
    [agent.name, agent.id, agent.capability].some(value => value.toLowerCase().includes(term)));
  matches?.sort((a, b) => {
    const byRevision = column === 'revision' ? (a.revision ?? 0) - (b.revision ?? 0) : 0;
    const order = byRevision || collator.compare(a.agent.name, b.agent.name) || collator.compare(a.agent.id, b.agent.id);
    return direction === 'ascending' ? order : -order;
  });

  useLayoutEffect(() => {
    const list = master.current!;
    const listVisible = list.getClientRects().length > 0;
    const last = previous.current;
    if (last?.id !== selectedId || last.release !== releaseKey) {
      const returning = !selectedId || Boolean(last?.release && !releaseKey && last.id === selectedId);
      previous.current = { id: selectedId, release: releaseKey };
      restore.current = { returning };
      if (selectedId && (!returning || !listVisible)) {
        const releaseHref = returning ? detail.current?.querySelector<HTMLElement>('[data-agent-release-href]')?.dataset.agentReleaseHref : undefined;
        const source = releaseHref ? detail.current?.querySelector<HTMLAnchorElement>(`a[href="${CSS.escape(releaseHref)}"]`) : undefined;
        const heading = detail.current?.querySelector<HTMLElement>('[data-agent-inspector-heading]');
        (source ?? heading)?.focus({ preventScroll: listVisible });
      }
      if (selectedId && selectedId !== memory.current.rowId) {
        memory.current = { ...memory.current, rowId: selectedId };
        setLastRow(selectedId);
      }
      rememberList(owner, scope, memory.current);
    }
    if (!restore.current || !rows || !listVisible) return;
    const { returning } = restore.current;
    restore.current = undefined;
    const { rowId, scroll, outerScroll } = memory.current;
    const scrollport = list.querySelector<HTMLElement>('.agent-workbench-scroll');
    if (scrollport) scrollport.scrollTop = scroll;
    if (returning && rowId) {
      const row = [...list.querySelectorAll<HTMLAnchorElement>('[data-agent-row]')].find(link => link.dataset.agentRow === rowId);
      if (!row) {
        list.querySelector<HTMLElement>('input[type="search"]')?.focus();
        return;
      }
      const scroller = pageScroller(list);
      if (scroller) scroller.scrollTop = outerScroll;
      row.focus({ preventScroll: true });
    }
  }, [owner, scope, selectedId, releaseKey, rows]);

  function save(update: Partial<ListState>) {
    memory.current = { ...memory.current, ...update };
    rememberList(owner, scope, memory.current);
  }

  function changeControls(next: ListControls) {
    const scrollport = master.current?.querySelector<HTMLElement>('.agent-workbench-scroll');
    if (scrollport) scrollport.scrollTop = 0;
    save({ controls: next, scroll: 0 });
    setControls(next);
  }

  function sortBy(next: SortColumn) {
    changeControls({ ...controls, column: next, direction: column === next && direction === 'ascending' ? 'descending' : 'ascending' });
  }

  const sortLabel = column === 'name' ? 'Agent 名稱' : revisionLabel;
  return <div className="governed-agent-workbench">
    <div className="agent-workbench-layout" data-view={releaseKey ? 'release' : selectedId ? 'inspector' : 'list'}>
      <div className="agent-workbench-master" ref={master}>
        <Panel title={listTitle} actions={listActions} flush>
          {listIntro}
          <div className="agent-workbench-filters ag-panel-body">
            <TextField label={searchLabel} name="agent_search" type="search" value={query} maxLength={256}
              onChange={event => changeControls({ ...controls, query: event.currentTarget.value })} />
            <Field label="狀態">{control => <select {...control} value={status} name="agent_status"
              onChange={event => changeControls({ ...controls, status: event.currentTarget.value as StatusFilter })}>
              <option value="all">全部狀態</option><option value="enabled">已啟用</option><option value="disabled">已停用</option>
            </select>}</Field>
          </div>
          {matches ? <p className="ag-sr-only" role="status">依{sortLabel}{direction === 'ascending' ? '遞增' : '遞減'}排列，共 {matches.length} 筆</p> : null}
          <div onScrollCapture={event => {
            const scrollport = event.target as HTMLElement;
            if (scrollport.classList.contains('agent-workbench-scroll') && scrollport.getClientRects().length) {
              save({ scroll: scrollport.scrollTop });
            }
          }}>
            {matches?.length ? <DataTable caption={listTitle} className="agent-workbench-scroll">
              <thead><tr>
                <th scope="col" aria-sort={column === 'name' ? direction : undefined}>
                  <button type="button" onClick={() => sortBy('name')}>Agent 名稱<span aria-hidden="true" /></button>
                </th>
                <th scope="col">狀態</th>
                <th scope="col" aria-sort={column === 'revision' ? direction : undefined}>
                  <button type="button" onClick={() => sortBy('revision')}>{revisionLabel}<span aria-hidden="true" /></button>
                </th>
                <th scope="col" data-agent-secondary>{secondaryLabel}</th>
              </tr></thead>
              <tbody>{matches.map(({ agent, revision, secondary }) => <tr key={agent.id} data-selected={currentId === agent.id || undefined}>
                <th scope="row">
                  <a href={hrefFor(agent.id)} aria-current={currentId === agent.id ? 'true' : undefined}
                    data-agent-row={agent.id} onClick={event => {
                      if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
                      const list = master.current!;
                      save({ rowId: agent.id, outerScroll: pageScroller(list)?.scrollTop ?? 0,
                        scroll: event.currentTarget.closest('.agent-workbench-scroll')?.scrollTop ?? 0 });
                      setLastRow(agent.id);
                    }}>
                    {agent.name}
                  </a>
                </th>
                <td><CompanyAgentStatus enabled={agent.enabled} /></td>
                <td className="agent-workbench-revision">{revision || '—'}</td>
                <td data-agent-secondary>{secondary}</td>
              </tr>)}</tbody>
            </DataTable> : matches ? rows?.length
              ? <EmptyState title="找不到符合條件的 Agent" heading="h3"
                action={<Button onClick={() => {
                  changeControls({ ...controls, query: '', status: 'all' });
                  master.current?.querySelector<HTMLElement>('input[type="search"]')?.focus();
                }}>清除條件</Button>} />
              : <EmptyState title={emptyTitle} action={emptyAction} heading="h3" /> : null}
          </div>
          {listFooter}
        </Panel>
      </div>
      {inspector ? <div className="agent-workbench-detail" ref={detail}>{inspector}</div> : null}
      {release ? <div className="agent-workbench-release ag-stack">{release}</div> : null}
    </div>
  </div>;
}
