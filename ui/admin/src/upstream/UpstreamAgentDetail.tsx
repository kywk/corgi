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

export type DetailTab = 'runtime' | 'performance' | 'history' | 'mounts' | 'settings' | 'credentials';

function Summary({ detail }: { detail: Detail }) {
  return (
    <>
      <Badge value={detail.status} />
      {renderCell('published', detail as unknown as Fields)}
      <CardBadge agent={detail} />
      {detail.resources.some((mount) => mount.status === 'revoked') && <Badge tone="bad">掛載了已撤銷的版本</Badge>}
      {!detail.enabled && <Badge tone="warn">暫停派工</Badge>}
      <span>
        {term(detail.connectionMode)}，{term(detail.role)}，第 {detail.revision} 版
      </span>
    </>
  );
}

function LeaveNotice({ fresh, onDiscard, onStay }: { fresh: boolean; onDiscard: () => void; onStay: () => void }) {
  return (
    <div className="leave" role="alert">
      <span>{fresh ? '憑證只會顯示這一次，確定已經保存了嗎？' : '設定尚未儲存，要放棄嗎？'}</span>
      <button type="button" className="danger" onClick={onDiscard}>
        {fresh ? '已保存，關閉' : '放棄變更'}
      </button>
      <button type="button" className="primary" autoFocus onClick={onStay}>
        返回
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
  { id: 'runtime', title: '執行狀態', icon: 'tasks' },
  { id: 'performance', title: '執行效能', icon: 'usage' },
  { id: 'history', title: '任務歷程', icon: 'history' },
  { id: 'mounts', title: '技能與 Harness', icon: 'agent-resources' },
  { id: 'settings', title: '設定', icon: 'settings' },
  ...(detail.connectionMode === 'outbound' ? [{ id: 'credentials' as const, title: '憑證與接入', icon: 'key' as const }] : []),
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
    <Modal variant="drawer" wide title={detail?.name ?? '上游 Agent'} subtitle={detail && <Summary detail={detail} />} onDismiss={() => guard(onClose)}>
      {leaving && <LeaveNotice fresh={fresh} onDiscard={discard} onStay={() => setLeaving(false)} />}
      <div className="modal-body">
        {error !== undefined && <ErrorNotice error={error} retry={reload} />}
        {loading && <SkeletonRows rows={5} />}
        {detail && (
          <>
            <DataEndpoints projectId={path.projectId} alias={detail.alias} />
            <div>
              <Tabs label="Agent 詳情" tabs={tabsFor(detail)} value={tab} onChange={(next) => guard(() => setTab(next))}>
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
