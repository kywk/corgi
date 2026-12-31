import { Suspense, useMemo, useState } from 'react';
import type { Client, Fields } from '../api';
import { renderCell } from '../cells';
import { DataTable, type Column } from '../components/DataTable';
import { Confirm, Empty, SkeletonRows, toast } from '../components/feedback';
import { searchText } from '../format';
import { label } from '../labels';
import { ListError, ListTools, PageHeading, useRowSearch } from '../list-tools';
import { context, reviewAction, type Page } from '../pages';
import { Editor, type PageProps } from '../resource-page';
import { useResource, useResources } from '../resources';
import { clearFilters, navigate, useFilters, useRoute } from '../router';
import type { AgentPath } from './auth-fields';
import { CardBadge } from './CardCheck';
import { CreateUpstreamModal } from './CreateUpstreamModal';
import type { UpstreamAgentSummary } from './helpers';
import { UpstreamAgentDetail, type DetailTab } from './UpstreamAgentDetail';
import './upstream.css';
import { scope } from '../i18n';

const t = scope('upstream');

const pollMs = 15_000;
const fields = (agent: UpstreamAgentSummary) => agent as unknown as Fields;
function sortValue(value: unknown) {
  return typeof value === 'number' ? value : searchText(value);
}
function agentColumns(names: string[]): Column<UpstreamAgentSummary>[] {
  return names.map((key) => ({
    key,
    label: label(key),
    numeric: key === 'availableSlots',
    sort: (agent) => sortValue(fields(agent)[key]),
    render: (agent) =>
      key === 'name' ? (
        <>
          {agent.name}
          <small>{agent.alias}</small>
        </>
      ) : key === 'published' ? (
        <>
          {renderCell(key, fields(agent))} <CardBadge agent={agent} />
        </>
      ) : (
        renderCell(key, fields(agent))
      ),
  }));
}

function useVisibleAgents(agents: UpstreamAgentSummary[] | undefined) {
  const { query } = useRoute();
  const { values: filter } = useFilters();
  const matches = useRowSearch(agents, query);
  return useMemo(() => {
    const conditions = Object.entries(filter);
    return (agents ?? []).filter((agent, i) =>
      matches(i) && conditions.every(([key, value]) => String(fields(agent)[key]) === value),
    );
  }, [agents, filter, matches]);
}

interface AgentActions {
  open: (id: string, tab?: DetailTab) => void;
  review: (agent: UpstreamAgentSummary) => void;
  remove: (agent: UpstreamAgentSummary) => void;
}

function AgentTable({ page, agents, actions }: { page: Page; agents: UpstreamAgentSummary[]; actions: AgentActions }) {
  const route = useRoute();
  const columns = useMemo(() => agentColumns(page.columns), [page]);
  if (!agents.length)
    return <Empty title={t('list.noMatch')} action={<button type="button" onClick={clearFilters}>{t('clearFilters')}</button>} />;
  return (
    <DataTable
      key={`${route.query}:${route.filter}`}
      caption={t('list')}
      columns={columns}
      rows={agents}
      rowKey={(agent) => agent.id}
      rowName={(agent) => agent.name}
      onOpen={(agent) => actions.open(agent.id)}
      menu={(agent) => [
        { label: t('settings'), onSelect: () => actions.open(agent.id, 'settings') },
        { label: t('skillsAndHarness'), onSelect: () => actions.open(agent.id, 'mounts') },
        ...(agent.connectionMode === 'outbound' ? [{ label: t('tab.credentials'), onSelect: () => actions.open(agent.id, 'credentials') }] : []),
        { label: reviewAction(agent)[1], onSelect: () => actions.review(agent) },
        { label: t('delete'), danger: true, onSelect: () => actions.remove(agent) },
      ]}
    />
  );
}

interface DialogProps {
  agent: UpstreamAgentSummary;
  client: Client;
  path: AgentPath;
  onClose: () => void;
}

function RemoveAgent({ agent, client, path, onClose }: DialogProps) {
  const resources = useResources();
  async function remove() {
    await client.call('deleteUpstreamAgent', { path: { ...path, agentId: agent.id } });
    resources.invalidate();
    toast(t('deleted'));
  }
  return (
    <Confirm title={t('deleteTitle')} action={t('delete')} onConfirm={remove} onClose={onClose}>
      <p>
        {t('delete.help', { name: agent.name, alias: agent.alias })}
      </p>
    </Confirm>
  );
}

function ReviewAgent({ page, agent, client, path, onClose }: DialogProps & { page: Page }) {
  return (
    <Suspense fallback={null}>
      <Editor
        action={reviewAction(agent)}
        subject={t('reviewSubject', { name: agent.name, version: agent.publishableRevision ?? agent.publicationRevision })}
        initial={context(page, path, fields(agent))}
        scope={path}
        client={client}
        onClose={onClose}
      />
    </Suspense>
  );
}

function CreateButton({ primary, onClick }: { primary?: boolean; onClick: () => void }) {
  return (
    <button type="button" className={primary ? 'primary' : undefined} onClick={onClick}>
      {t('create')}
    </button>
  );
}

export default function UpstreamAgentsPage({ page, client, scope }: PageProps) {
  const route = useRoute();
  const resources = useResources();
  const path = { workspaceId: scope.workspaceId, projectId: scope.projectId };
  const { data, error, loading, refreshing, reload } = useResource<{ items: UpstreamAgentSummary[] }>(page.list, path, pollMs);
  const visible = useVisibleAgents(data?.items);
  const [creating, setCreating] = useState(false);
  const [tab, setTab] = useState<DetailTab>('runtime');
  const [removing, setRemoving] = useState<UpstreamAgentSummary>();
  const [reviewing, setReviewing] = useState<UpstreamAgentSummary>();

  function open(id: string, next: DetailTab = 'runtime') {
    setTab(next);
    navigate({ item: id });
  }
  function created(agent: UpstreamAgentSummary) {
    setCreating(false);
    resources.invalidate();
    toast(t('created.toast'));
    open(agent.id, agent.connectionMode === 'outbound' ? 'credentials' : 'runtime');
  }
  const create = () => setCreating(true);
  const dialog = { client, path };

  return (
    <>
      <PageHeading page={page}><CreateButton primary onClick={create} /></PageHeading>
      <ListTools
        page={page}
        searchLabel={t('list.search')}
        placeholder={t('list.placeholder')}
        count={data && t('count', { count: visible.length })}
        refreshing={refreshing}
        onReload={reload}
      />
      <section className="panel" aria-busy={loading}>
        <ListError error={error} onRetry={reload} />
        {loading && <SkeletonRows />}
        {data?.items.length === 0 && <Empty title={t('list.empty')} action={<CreateButton onClick={create} />}>{page.empty}</Empty>}
        {!!data?.items.length && <AgentTable page={page} agents={visible} actions={{ open, review: setReviewing, remove: setRemoving }} />}
      </section>
      {route.item && (
        <UpstreamAgentDetail
          key={`${route.item}:${tab}`}
          {...dialog}
          agentId={route.item}
          initialTab={tab}
          onClose={() => navigate({ item: '' })}
          onRequestReview={setReviewing}
        />
      )}
      {creating && <CreateUpstreamModal {...dialog} onClose={() => setCreating(false)} onCreated={created} />}
      {removing && <RemoveAgent {...dialog} agent={removing} onClose={() => setRemoving(undefined)} />}
      {reviewing && <ReviewAgent {...dialog} page={page} agent={reviewing} onClose={() => setReviewing(undefined)} />}
    </>
  );
}
