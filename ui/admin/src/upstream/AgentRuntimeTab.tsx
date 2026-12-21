import { formatFreshness, statusLabels, type UpstreamAgentDetail } from './helpers';

export function AgentRuntimeTab({ detail }: { detail: UpstreamAgentDetail }) {
  return (
    <div className="runtime-panel">
      <div className="runtime-stats">
        <div>
          <strong>連線狀態</strong>
          <span className={`badge badge-${detail.status}`}>{statusLabels[detail.status]}</span>
        </div>
        <div>
          <strong>模型設定檔</strong>
          <span>{detail.runtimeMeta.modelProfile ?? detail.modelProfile ?? '—'}</span>
        </div>
        <div>
          <strong>可用槽位</strong>
          <span>
            {detail.runtimeMeta.availableSlots ?? detail.availableSlots} /{' '}
            {detail.runtimeMeta.maxSlots ?? detail.capacity}
          </span>
        </div>
        <div>
          <strong>最近心跳</strong>
          <span title={detail.lastSeenAt ?? ''}>{formatFreshness(detail.lastSeenAt)}</span>
        </div>
      </div>

      <div>
        <h3>上報技能（Skills）</h3>
        {detail.runtimeMeta.skills?.length ? (
          <div className="badge-row">
            {detail.runtimeMeta.skills.map((sk) => (
              <span key={sk} className="badge">
                {sk}
              </span>
            ))}
          </div>
        ) : (
          <p>尚未上報技能標籤</p>
        )}
      </div>

      <div>
        <h3>本機工班名單（Crew）</h3>
        {detail.runtimeMeta.crew?.length ? (
          <div className="table">
            <table>
              <thead>
                <tr>
                  <th>成員名稱</th>
                  <th>技能</th>
                  <th>模型設定檔</th>
                  <th>可用 / 最大槽位</th>
                </tr>
              </thead>
              <tbody>
                {detail.runtimeMeta.crew.map((member) => (
                  <tr key={member.name}>
                    <td>{member.name}</td>
                    <td>{member.skills.join('、') || '—'}</td>
                    <td>{member.modelProfile ?? '—'}</td>
                    <td>
                      {member.availableSlots} / {member.maxSlots}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        ) : (
          <p>目前無上報本機工班（Worker 單體模式或尚未連線註冊）。</p>
        )}
      </div>

      <details>
        <summary>完整 runtimeMeta JSON</summary>
        <pre>{JSON.stringify(detail.runtimeMeta, null, 2)}</pre>
      </details>
    </div>
  );
}
