import { Time } from '../cells';
import { DataTable, type Column } from '../components/DataTable';
import { RawJson } from '../details';
import { CardCheckResult } from './CardCheck';
import type { UpstreamAgentDetail, UpstreamCrewMember } from './helpers';

const crewColumns: Column<UpstreamCrewMember>[] = [
  { key: 'name', label: '成員', render: (member) => member.name },
  { key: 'skills', label: '宣告技能', render: (member) => member.skills.join('、') || '—' },
  { key: 'model', label: '模型', render: (member) => member.modelProfile ?? '—' },
  { key: 'slots', label: '可用槽位', numeric: true, render: (member) => `${member.availableSlots} / ${member.maxSlots}` },
];

export function AgentRuntimeTab({ detail }: { detail: UpstreamAgentDetail }) {
  const { runtimeMeta: runtime } = detail;
  return (
    <div className="runtime">
      <dl className="fields">
        <div>
          <dt>可用槽位</dt>
          <dd>
            {runtime.availableSlots ?? detail.availableSlots} / {runtime.maxSlots ?? detail.capacity}
          </dd>
        </div>
        <div>
          <dt>模型</dt>
          <dd>{runtime.modelProfile ?? detail.modelProfile ?? '尚未回報'}</dd>
        </div>
        <div>
          <dt>最近連線</dt>
          <dd>{detail.connectionMode === 'direct' ? '直連模式，呼叫時才連線' : <Time value={detail.lastSeenAt} ago />}</dd>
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
          <dt>宣告技能</dt>
          <dd>
            {runtime.skills?.length ? (
              <ul className="tags">
                {runtime.skills.map((skill) => (
                  <li key={skill}>{skill}</li>
                ))}
              </ul>
            ) : (
              '尚未回報'
            )}
          </dd>
        </div>
      </dl>
      {!!runtime.crew?.length && (
        <section>
          <h3>本機工班</h3>
          <DataTable caption="本機工班" columns={crewColumns} rows={runtime.crew} rowKey={(member) => member.name} rowName={(member) => member.name} />
        </section>
      )}
      <RawJson value={runtime} title="執行狀態 JSON" />
      <RawJson value={detail.agentCard} title="Agent Card JSON" />
    </div>
  );
}
