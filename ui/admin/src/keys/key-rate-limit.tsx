import type { KeyEntry } from '../api';
import { AdminForm, field, TextField } from '../components';

type KeyLimits = Required<Pick<KeyEntry, 'rateLimitRps' | 'maxConcurrency'>>;

export function KeyRateLimitForm({ entry, onSave, onCancel }: {
  entry: KeyEntry;
  onSave: (limits: KeyLimits) => Promise<void>;
  onCancel: () => void;
}) {
  return <AdminForm title="設定 Key 流量限制" submit="儲存流量限制" focusOnMount onCancel={onCancel}
    onSave={data => onSave({
      rateLimitRps: Number(field(data, 'rateLimitRps')),
      maxConcurrency: Number(field(data, 'maxConcurrency')),
    })}>
    <p><strong>{entry.name}</strong></p>
    <div className="admin-numeric">
      <TextField label="每秒請求數上限" name="rateLimitRps" type="number" required min={0} step={1}
        max={Number.MAX_SAFE_INTEGER} defaultValue={entry.rateLimitRps ?? 0} hint="0 表示不限。" />
      <TextField label="並行上限" name="maxConcurrency" type="number" required min={0} step={1}
        max={Number.MAX_SAFE_INTEGER} defaultValue={entry.maxConcurrency ?? 0} hint="0 表示不限。" />
    </div>
  </AdminForm>;
}
