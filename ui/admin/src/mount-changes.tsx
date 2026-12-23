import { Badge } from './components/feedback';
import { term, type Tone } from './format';
import type { components } from './generated/api-types';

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
      if (!old) return { mount, text: `新增第 ${mount.revision} 版`, tone: 'good' };
      if (old.revision !== mount.revision) return { mount, text: `第 ${old.revision} 版改為第 ${mount.revision} 版`, tone: 'warn' };
      return { mount, text: `第 ${mount.revision} 版，不變`, tone: 'muted' };
    }),
    ...current.filter((mount) => !kept.has(mount.resourceId)).map((mount): Difference => ({ mount, text: `移除第 ${mount.revision} 版`, tone: 'bad' })),
  ];
}

/** 覆核人核准前需要看到 Agent 會收到哪些技能與 Harness。 */
export function MountChanges({ changes }: { changes: MountChange[] }) {
  if (!changes.length) return null;
  return (
    <section>
      <h3>核准後的技能與 Harness</h3>
      <dl className="fields">
        {changes.map((change) => (
          <div key={change.agentId}>
            <dt>{change.agentName}</dt>
            <dd>
              <ul className="mount-changes">
                {differences(change).map(({ mount, text, tone }) => (
                  <li key={mount.resourceId}>
                    {mount.name}（{term(mount.kind)}） <Badge tone={tone}>{text}</Badge>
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
