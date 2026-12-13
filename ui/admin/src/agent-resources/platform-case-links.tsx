import { AdminError } from '../api';
import type { AdminScope } from '../api';
import { refKey } from './agent-resource-config';
import type { AgentResourceRef, AssignmentAgentResources } from './agent-resource-config';
import { isPlatformCaseProblem, platformCasePosition } from './platform-case-problems';
import type { PlatformCaseMountLocation, platformCaseAt } from './platform-case-problems';
import { agentResourcesHref } from '../routes';

export function platformCaseProblem(error: unknown) {
  if (error instanceof AdminError && error.status === 409 && isPlatformCaseProblem(error.code)) {
    const location = error.details?.platform_case;
    return { code: error.code, field: error.details?.field, ...(location ? { platform_case: location } : {}) };
  }
}

export function platformEvidenceHref(scope: Required<AdminScope>, resourceId: string, {
  field, match, revision, policy, caseIds,
}: {
  field?: string; match?: ReturnType<typeof platformCaseAt>; revision?: number;
  policy?: PlatformCaseMountLocation['platform_policy']; caseIds?: string[];
} = {}) {
  return agentResourcesHref(scope, { resource_id: resourceId, sandbox: '1', platform_cases: '1',
    platform_case_field: !match && platformCasePosition(field) ? field : undefined,
    platform_policy: policy?.resource_id ?? match?.suite.platform_policy.resource_id,
    platform_policy_revision: (policy?.revision ?? match?.suite.platform_policy.revision)?.toString(),
    platform_case_id: match?.item.case_id,
    platform_case_ids: caseIds?.join(','),
    sandbox_revision: revision?.toString(),
  });
}

export function assignmentPlatformCaseRefs(resources?: AssignmentAgentResources) {
  return [...(resources?.harness_refs ?? []), ...(resources?.project_skill_refs ?? [])];
}

export function PlatformCaseMountLinks({ scope, refs, problem }: {
  scope: Required<AdminScope>; refs: AgentResourceRef[]; problem: { field?: string; platform_case?: PlatformCaseMountLocation };
}) {
  if (problem.platform_case) {
    const { resource, platform_policy, case_ids } = problem.platform_case;
    return <div className="ag-stack">
      <a href={platformEvidenceHref(scope, resource.resource_id, { revision: resource.revision, policy: platform_policy, caseIds: case_ids })}>
        查看 <code>{resource.resource_id}</code> v{resource.revision} 的試跑證據
      </a>
      <p>平台政策 <code>{platform_policy.resource_id}</code> v{platform_policy.revision} 的待處理案例 <code>{case_ids.join('、')}</code></p>
    </div>;
  }
  const references = [...new Map(refs.map(ref => [refKey(ref), ref])).values()];
  return <div className="ag-stack">
    {references.length ? <ul className="policy-issues">{references.map(ref => <li key={refKey(ref)}>
      <a href={platformEvidenceHref(scope, ref.resource_id, { field: problem.field, revision: ref.revision })}>
        前往試跑 <code>{ref.resource_id}</code> v{ref.revision}
      </a>
    </li>)}</ul> : null}
    <a href={agentResourcesHref(scope)}>前往 Project 資源庫選擇資源試跑</a>
  </div>;
}
