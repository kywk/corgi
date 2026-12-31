import { Badge } from './components/feedback';
import { term, type Tone } from './format';
import type { components } from './generated/api-types';
import { scope } from './i18n';

const t = scope('list');

export type MountChange = components['schemas']['MountChange'];
type Mounted = components['schemas']['MountedResource'];

interface Difference {
  mount: Mounted;
  text: string;
  tone: Tone;
}

/** 核准前後的掛載差異，依核准後的順序列出，移除的項目排在最後。 */
export function differences({ proposed, current }: Pick<MountChange, 'proposed' | 'current'>): Difference[] {
  const before = new Map(current.map((mount) => [mount.resourceId, mount]));
  const kept = new Set(proposed.map((mount) => mount.resourceId));
  return [
    ...proposed.map((mount): Difference => {
      const old = before.get(mount.resourceId);
      if (!old) return { mount, text: t('mount.added', { version: mount.revision }), tone: 'good' };
      if (old.revision !== mount.revision) return { mount, text: t('mount.changed', { from: old.revision, to: mount.revision }), tone: 'warn' };
      return { mount, text: t('mount.same', { version: mount.revision }), tone: 'muted' };
    }),
    ...current.filter((mount) => !kept.has(mount.resourceId)).map((mount): Difference => ({ mount, text: t('mount.removed', { version: mount.revision }), tone: 'bad' })),
  ];
}

/** 覆核人核准前需要看到 Agent 會收到哪些技能與 Harness。 */
export function MountChanges({ changes }: { changes: MountChange[] }) {
  if (!changes.length) return null;
  return (
    <section>
      <h3>{t('mount.title')}</h3>
      <dl className="fields">
        {changes.map((change) => (
          <div key={change.agentId}>
            <dt>{change.agentName}</dt>
            <dd>
              <ul className="mount-changes">
                {differences(change).map(({ mount, text, tone }) => (
                  <li key={mount.resourceId}>
                    {t.rich('mount.item', { name: mount.name, kind: term(mount.kind), change: <Badge tone={tone}>{text}</Badge> })}
                  </li>
                ))}
              </ul>
            </dd>
          </div>
        ))}
      </dl>
    </section>
  );
}
