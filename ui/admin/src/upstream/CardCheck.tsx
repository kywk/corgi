import { Time } from '../cells';
import { Badge } from '../components/feedback';
import type { UpstreamAgentSummary, UpstreamCardCheck } from './helpers';

const reasons: Record<NonNullable<UpstreamCardCheck['error']>, string> = {
  unreachable: '連不上上游',
  unauthorized: '上游拒絕讀取，Card 可能需要認證',
  http_status: '上游沒有正常回應',
  invalid_card: '上游回傳的內容不是 Agent Card',
  credential_unavailable: '無法取得上游憑證',
  blocked_by_allowlist: '網址不在允許清單內',
};

/** 只在內容不同時提醒，一時連不上不算變更。 */
export function CardBadge({ agent }: { agent: UpstreamAgentSummary }) {
  return agent.cardCheck?.status === 'drifted' ? <Badge tone="warn">Card 與核准版本不同</Badge> : null;
}

export function CardCheckResult({ check }: { check: UpstreamCardCheck | undefined }) {
  if (!check) return '尚未比對';
  return (
    <div className="card-check">
      {check.status === 'matched' && <Badge tone="good">與第 {check.revision} 版一致</Badge>}
      {check.status === 'drifted' && (
        <>
          <Badge tone="warn">與核准的第 {check.revision} 版不同</Badge>
          <p>不同的欄位：{check.changes.join('、')}</p>
          <p>用戶端仍使用核准的版本。確認變更後，到「設定」重新讀取 Card，再送交覆核。</p>
        </>
      )}
      {check.error && <p>最近一次讀取失敗：{reasons[check.error]}</p>}
      <small>
        <Time value={check.checkedAt} ago />比對
      </small>
    </div>
  );
}
