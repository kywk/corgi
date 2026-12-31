import { Time } from '../cells';
import { DataTable, type Column } from '../components/DataTable';
import { RawJson } from '../details';
import { CardCheckResult } from './CardCheck';
import { join } from '../i18n/locale';
import type { UpstreamAgentDetail, UpstreamCrewMember } from './helpers';
import { t } from '../i18n/upstream';

const crewColumns: Column<UpstreamCrewMember>[] = [
  { key: 'name', get label() { return t('crew.member'); }, render: (member) => member.name },
  { key: 'skills', get label() { return t('declaredSkills'); }, render: (member) => join(member.skills) || '—' },
  { key: 'model', get label() { return t('model'); }, render: (member) => member.modelProfile ?? '—' },
  { key: 'slots', get label() { return t('freeSlots'); }, numeric: true, render: (member) => `${member.availableSlots} / ${member.maxSlots}` },
];

export function AgentRuntimeTab({ detail }: { detail: UpstreamAgentDetail }) {
  const { runtimeMeta: runtime } = detail;
  return (
    <div className="runtime">
      <dl className="fields">
        <div>
          <dt>{t('freeSlots')}</dt>
          <dd>
            {runtime.availableSlots ?? detail.availableSlots} / {runtime.maxSlots ?? detail.capacity}
          </dd>
        </div>
        <div>
          <dt>{t('model')}</dt>
          <dd>{runtime.modelProfile ?? detail.modelProfile ?? t('notReported')}</dd>
        </div>
        <div>
          <dt>{t('lastConnected')}</dt>
          <dd>{detail.connectionMode === 'direct' ? t('directConnects') : <Time value={detail.lastSeenAt} ago />}</dd>
        </div>
        {detail.cardUrl && (
          <div>
            <dt>Agent Card</dt>
            <dd>
              <CardCheckResult check={detail.cardCheck} />
            </dd>
          </div>
        )}
        <div>
          <dt>{t('declaredSkills')}</dt>
          <dd>
            {runtime.skills?.length ? (
              <ul className="tags">
                {runtime.skills.map((skill) => (
                  <li key={skill}>{skill}</li>
                ))}
              </ul>
            ) : (
              t('notReported')
            )}
          </dd>
        </div>
      </dl>
      {!!runtime.crew?.length && (
        <section>
          <h3>{t('crew')}</h3>
          <DataTable caption={t('crew')} columns={crewColumns} rows={runtime.crew} rowKey={(member) => member.name} rowName={(member) => member.name} />
        </section>
      )}
      <RawJson value={runtime} title={t('runtimeJson')} />
      <RawJson value={detail.agentCard} title="Agent Card JSON" />
    </div>
  );
}
