import type { KeyEntry, Project } from '../api';
import { AdminForm, field, TextField } from '../components';

type KeyLimits = Required<Pick<KeyEntry, 'rate_limit_rps' | 'max_concurrency'>>;

export function KeyRateLimitForm({ entry, ceiling, onSave, onCancel }: {
  entry: KeyEntry;
  ceiling?: Project['limits'];
  onSave: (limits: KeyLimits) => Promise<void>;
  onCancel: () => void;
}) {
  return <AdminForm title="設定 Key 流量限制" submit="儲存流量限制" focusOnMount onCancel={onCancel}
    onSave={data => onSave({
      rate_limit_rps: Number(field(data, 'rate_limit_rps')),
      max_concurrency: Number(field(data, 'max_concurrency')),
    })}>
    <p><strong>{entry.name}</strong></p>
    <div className="admin-numeric">
      <TextField label="每秒請求數上限" name="rate_limit_rps" type="number" required min={0} step={1}
        max={ceiling?.rate_limit_rps || Number.MAX_SAFE_INTEGER} defaultValue={entry.rate_limit_rps ?? 0}
        hint={ceiling?.rate_limit_rps ? `0 表示不限。Project 上限為每秒 ${ceiling.rate_limit_rps} 次。` : '0 表示不限。'} />
      <TextField label="並行上限" name="max_concurrency" type="number" required min={0} step={1}
        max={ceiling?.max_concurrency ?? Number.MAX_SAFE_INTEGER} defaultValue={entry.max_concurrency ?? 0}
        hint={ceiling ? `0 表示不限。Project 上限為 ${ceiling.max_concurrency} 件。` : '0 表示不限。'} />
    </div>
  </AdminForm>;
}
