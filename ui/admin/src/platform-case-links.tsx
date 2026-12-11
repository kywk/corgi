import { AdminError } from './api';
import type { AdminScope } from './api';
import { refKey } from './agent-resource-config';
import type { AgentResourceRef, AssignmentAgentResources } from './agent-resource-config';
import { isPlatformCaseProblem, platformCasePosition } from './platform-case-problems';
import type { platformCaseAt } from './platform-case-problems';
import { agentResourcesHref } from './routes';

export function platformCaseProblem(error: unknown) {
  if (error instanceof AdminError && error.status === 409 && isPlatformCaseProblem(error.code)) {
    return { code: error.code, field: error.details?.field };
  }
}

export function platformEvidenceHref(scope: Required<AdminScope>, resourceId: string, {
  field, match, revision,
}: { field?: string; match?: ReturnType<typeof platformCaseAt>; revision?: number } = {}) {
  return agentResourcesHref(scope, { resource_id: resourceId, sandbox: '1', platform_cases: '1',
    platform_case_field: !match && platformCasePosition(field) ? field : undefined,
    platform_policy: match?.suite.platform_policy.resource_id,
    platform_case_id: match?.item.case_id,
    sandbox_revision: revision?.toString(),
  });
}

export function assignmentPlatformCaseRefs(resources?: AssignmentAgentResources) {
  return [...(resources?.harness_refs ?? []), ...(resources?.project_skill_refs ?? [])];
}

export function PlatformCaseMountLinks({ scope, refs, field }: { scope: Required<AdminScope>; refs: AgentResourceRef[]; field?: string }) {
  const references = [...new Map(refs.map(ref => [refKey(ref), ref])).values()];
  return <div className="ag-stack">
    {references.length ? <ul className="policy-issues">{references.map(ref => <li key={refKey(ref)}>
      <a href={platformEvidenceHref(scope, ref.resource_id, { field, revision: ref.revision })}>
        前往試跑 <code>{ref.resource_id}</code> v{ref.revision}
      </a>
    </li>)}</ul> : null}
    <a href={agentResourcesHref(scope)}>前往 Project 資源庫選擇資源試跑</a>
  </div>;
}
