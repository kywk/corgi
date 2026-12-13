import { lazy, Suspense } from 'react';
import { Loading } from '@agent-gateway/ui';

const ResourceLibrary = lazy(() => import('./agent-resources').then(module => ({ default: module.AgentResourcesPage })));
type LibraryProps = Parameters<typeof import('./agent-resources').AgentResourcesPage>[0];

export function AgentResourcesPage(props: LibraryProps) {
  return <Suspense fallback={<Loading text="正在載入 Harness 與 Skill…" />}>
    <ResourceLibrary {...props} />
  </Suspense>;
}
