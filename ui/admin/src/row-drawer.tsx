import { useState } from 'react';
import { ResourceMonitor } from './monitoring/Monitoring';
import type { Fields } from './api';
import { renderCell } from './cells';
import { DataTable } from './components/DataTable';
import { ErrorNotice, SkeletonRows } from './components/feedback';
import { Modal } from './components/Modal';
import { FieldList, RawJson } from './details';
import { DataEndpoints } from './endpoints';
import { label } from './labels';
import { MountChanges, type MountChange } from './mount-changes';
import { context, isDanger, relatedActions, rowTitle, type Action, type Page, type Related } from './pages';
import { useResource } from './resources';
import { scope } from './i18n';

const t = scope('list');

function RelatedList({
  related,
  values,
  onAction,
}: {
  related: Related;
  values: Fields;
  onAction: (action: Action, row: Fields) => void;
}) {
  const { data, error, loading, reload } = useResource<Fields>(related.list, values);
  const rows = (data?.[related.collection] ?? []) as Fields[];
  return (
    <section>
      <h3>{related.title}</h3>
      {error !== undefined && <ErrorNotice error={error} retry={reload} />}
      {loading && <SkeletonRows rows={2} />}
      {data && !rows.length && <p className="faint">{related.empty}</p>}
      {rows.length > 0 && (
        <DataTable
          caption={related.title}
          columns={related.columns.map((key) => ({ key, label: label(key), render: (row: Fields) => renderCell(key, row) }))}
          rows={rows}
          rowKey={(row) => [row.grantId ?? row.id ?? row.eventId ?? row.agentId, row.revision].join(':')}
          rowName={rowTitle}
          inline={
            related.row.length
              ? (row) =>
                  relatedActions(related, row).map((action) => (
                    <button key={action[0]} type="button" className={isDanger(action) ? 'danger' : undefined} onClick={() => onAction(action, { ...values, ...row })}>
                      {action[1]}
                    </button>
                  ))
              : undefined
          }
        />
      )}
    </section>
  );
}

export function RowDrawer({
  page,
  row,
  workspaceId,
  projectId,
  actions,
  onAction,
  onClose,
}: {
  page: Page;
  row: Fields;
  workspaceId: string;
  projectId: string;
  actions: Action[];
  onAction: (action: Action, row?: Fields) => void;
  onClose: () => void;
}) {
  const [monitoring, setMonitoring] = useState(false);
  const alias = page.target && typeof row.alias === 'string' ? row.alias : undefined;
  return (
    <Modal variant="drawer" title={rowTitle(row)} subtitle={page.title} onDismiss={onClose}>
      {actions.length > 0 && (
        <div className="drawer-actions">
          {actions.map((action) => (
            <button key={action[0]} type="button" className={isDanger(action) ? 'danger' : undefined} onClick={() => onAction(action)}>
              {action[1]}
            </button>
          ))}
        </div>
      )}
      <div className="modal-body">
        {(alias || page.slug === 'projects') && (
          <section>
            <h3>{t('clientUrls')}</h3>
            <DataEndpoints projectId={alias ? projectId : String(row.id)} alias={alias} />
          </section>
        )}
        {Array.isArray(row.mounts) && <MountChanges changes={row.mounts as MountChange[]} />}
        <section>
          <h3>{t('details')}</h3>
          <FieldList value={row} skip={['name', 'draft', 'mounts']} />
        </section>
        {['projects', 'subprojects', 'groups'].includes(page.slug) && (
          <details onToggle={(event) => setMonitoring(event.currentTarget.open)}>
            <summary>{t('performanceAndHistory')}</summary>
            {monitoring && <ResourceMonitor scope={{ workspaceId, projectId: page.target ? projectId : String(row.id) }}
              filter={page.target ? { groupId: String(row.id) } : {}} level={page.target ? 'target' : 'service'} />}
          </details>
        )}
        {page.related?.map((related) => (
          <RelatedList
            key={related.list}
            related={related}
            values={{ ...context(page, { workspaceId, projectId }, row) }}
            onAction={(action, item) => onAction(action, item)}
          />
        ))}
        <RawJson value={row} />
      </div>
    </Modal>
  );
}
