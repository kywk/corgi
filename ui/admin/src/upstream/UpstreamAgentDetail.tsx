import { ResourceMonitor } from '../monitoring/Monitoring';
import { useCallback, useState } from 'react';
import type { Client, Fields } from '../api';
import { Badge, ErrorNotice, SkeletonRows } from '../components/feedback';
import { renderCell } from '../cells';
import { Modal } from '../components/Modal';
import { Tabs, type Tab } from '../components/Tabs';
import { DataEndpoints } from '../endpoints';
import { term } from '../format';
import { reviewAction } from '../pages';
import { useResource, useResources } from '../resources';
import { leaveAfter, useUnsavedChanges } from '../unsaved-changes';
import { AgentCredentialsTab } from './AgentCredentialsTab';
import { AgentMountsTab } from './AgentMountsTab';
import { AgentRuntimeTab } from './AgentRuntimeTab';
import { AgentSettingsTab } from './AgentSettingsTab';
import type { AgentPath } from './auth-fields';
import { CardBadge } from './CardCheck';
import type { UpstreamAgentDetail as Detail } from './helpers';
import { scope } from '../i18n';

const t = scope('upstream');

export type DetailTab = 'runtime' | 'performance' | 'history' | 'mounts' | 'settings' | 'credentials';

function Summary({ detail }: { detail: Detail }) {
  return (
    <>
      <Badge value={detail.status} />
      {renderCell('published', detail as unknown as Fields)}
      <CardBadge agent={detail} />
      {detail.resources.some((mount) => mount.status === 'revoked') && <Badge tone="bad">{t('revokedMount')}</Badge>}
      {!detail.enabled && <Badge tone="warn">{t('paused')}</Badge>}
      <span>
        {t('summary', { connection: term(detail.connectionMode), role: term(detail.role), version: detail.revision })}
      </span>
    </>
  );
}

function LeaveNotice({ fresh, onDiscard, onStay }: { fresh: boolean; onDiscard: () => void; onStay: () => void }) {
  return (
    <div className="leave" role="alert">
      <span>{fresh ? t('leave.credential') : t('leave.settings')}</span>
      <button type="button" className="danger" onClick={onDiscard}>
        {fresh ? t('leave.saved') : t('discard')}
      </button>
      <button type="button" className="primary" autoFocus onClick={onStay}>
        {t('back')}
      </button>
    </div>
  );
}

/** 編輯中或尚未保存憑證時，關閉與切換分頁都會遺失內容。 */
function usePending(onClose: () => void) {
  const [dirty, setDirty] = useState(false);
  const [fresh, setFresh] = useState(false);
  const [leaving, setLeaving] = useState(false);
  const ask = useCallback(() => setLeaving(true), []);
  const pending = dirty || fresh;
  useUnsavedChanges(pending, ask);
  function discard() {
    leaveAfter(() => {
      setDirty(false);
      setFresh(false);
    }, onClose);
  }
  return { pending, fresh, leaving, setDirty, setFresh, setLeaving, discard, guard: (go: () => void) => (pending ? ask() : go()) };
}

const tabsFor = (detail: Detail): Tab<DetailTab>[] => [
  { id: 'runtime', title: t('tab.runtime'), icon: 'tasks' },
  { id: 'performance', title: t('tab.performance'), icon: 'usage' },
  { id: 'history', title: t('taskHistory'), icon: 'history' },
  { id: 'mounts', title: t('skillsAndHarness'), icon: 'agent-resources' },
  { id: 'settings', title: t('settings'), icon: 'settings' },
  ...(detail.connectionMode === 'outbound' ? [{ id: 'credentials' as const, title: t('tab.credentials'), icon: 'key' as const }] : []),
];

export function UpstreamAgentDetail({
  client,
  path,
  agentId,
  initialTab = 'runtime',
  onClose,
  onRequestReview,
}: {
  client: Client;
  path: AgentPath;
  agentId: string;
  initialTab?: DetailTab;
  onClose: () => void;
  onRequestReview: (agent: Detail) => void;
}) {
  const resources = useResources();
  const { data: detail, error, loading, reload } = useResource<Detail>('getUpstreamAgent', { ...path, agentId }, 15_000);
  const [tab, setTab] = useState(initialTab);
  const { pending, fresh, leaving, setDirty, setFresh, setLeaving, discard, guard } = usePending(onClose);

  return (
    <Modal variant="drawer" wide title={detail?.name ?? t('upstreamAgent')} subtitle={detail && <Summary detail={detail} />} onDismiss={() => guard(onClose)}>
      {leaving && <LeaveNotice fresh={fresh} onDiscard={discard} onStay={() => setLeaving(false)} />}
      <div className="modal-body">
        {error !== undefined && <ErrorNotice error={error} retry={reload} />}
        {loading && <SkeletonRows rows={5} />}
        {detail && (
          <>
            <DataEndpoints projectId={path.projectId} alias={detail.alias} />
            <div>
              <Tabs label={t('details')} tabs={tabsFor(detail)} value={tab} onChange={(next) => guard(() => setTab(next))}>
                {tab === 'runtime' && <AgentRuntimeTab detail={detail} />}
                {(tab === 'performance' || tab === 'history') && (
                  <ResourceMonitor scope={path} filter={{ agentId }} level="agent" history={tab === 'history'} />
                )}
                {tab === 'mounts' && (
                  <AgentMountsTab key={detail.revision} {...{ client, path, detail }} onDirty={setDirty} onSaved={() => resources.invalidate()} />
                )}
                {tab === 'settings' && (
                  <AgentSettingsTab key={detail.revision} {...{ client, path, detail }} onDirty={setDirty} onSaved={() => resources.invalidate()} />
                )}
                {tab === 'credentials' && <AgentCredentialsTab {...{ client, path }} agent={detail} onFresh={setFresh} />}
              </Tabs>
            </div>
            {!pending && (
              <button type="button" className="review" onClick={() => onRequestReview(detail)}>
                {reviewAction(detail)[1]}
              </button>
            )}
          </>
        )}
      </div>
    </Modal>
  );
}
