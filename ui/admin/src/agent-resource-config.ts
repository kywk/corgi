export interface AgentResourceRef {
  resource_id: string;
  revision: number;
}

export interface ManualAgentSkill {
  manual_id: string;
  name: string;
  text_body: string;
  required_tools: string[];
}

export interface CatalogAgentResources {
  harness_refs: AgentResourceRef[];
  allowed_harness_refs: AgentResourceRef[];
  required_skill_refs: AgentResourceRef[];
  allowed_skill_refs: AgentResourceRef[];
  default_skill_refs: AgentResourceRef[];
  manual_skills: ManualAgentSkill[];
}

export interface AssignmentAgentResources {
  harness_refs: AgentResourceRef[];
  manual_harness: string;
  platform_skill_refs: AgentResourceRef[] | null;
  project_skill_refs: AgentResourceRef[];
  manual_skills: ManualAgentSkill[];
}

export const delegationLabels = {
  harness_supplement: '補充 Harness',
  select_approved_skills: '選用核准的平台 Skill 版本',
  use_project_skills: '使用 Project Skill 版本',
  write_domain_instructions: '撰寫領域指示',
  write_manual_skills: '撰寫手寫 Skill',
};
export type AgentResourceDelegation = Record<keyof typeof delegationLabels, boolean>;
export const delegationKeys = Object.keys(delegationLabels) as (keyof AgentResourceDelegation)[];

export const noResourceDelegation: AgentResourceDelegation = {
  harness_supplement: false,
  select_approved_skills: false,
  use_project_skills: false,
  write_domain_instructions: false,
  write_manual_skills: false,
};

export const emptyCatalogResources: CatalogAgentResources = {
  harness_refs: [], allowed_harness_refs: [], required_skill_refs: [], allowed_skill_refs: [], default_skill_refs: [], manual_skills: [],
};

export const emptyAssignmentResources: AssignmentAgentResources = {
  harness_refs: [], manual_harness: '', platform_skill_refs: null, project_skill_refs: [], manual_skills: [],
};

export function delegatedResources(resources: AssignmentAgentResources, delegation: AgentResourceDelegation): AssignmentAgentResources {
  return {
    harness_refs: delegation.harness_supplement ? resources.harness_refs : [],
    manual_harness: delegation.harness_supplement ? resources.manual_harness : '',
    platform_skill_refs: delegation.select_approved_skills ? resources.platform_skill_refs : null,
    project_skill_refs: delegation.use_project_skills ? resources.project_skill_refs : [],
    manual_skills: delegation.write_manual_skills ? resources.manual_skills : [],
  };
}

export const refKey = (ref: AgentResourceRef) => `${ref.resource_id}@${ref.revision}`;

// Keep versioned resource lists in their saved order, regardless of JSON object key order.
export function configValueJSON(value: unknown) {
  return JSON.stringify(value, (_, item: unknown) => item && typeof item === 'object' && !Array.isArray(item)
    ? Object.fromEntries(Object.entries(item).sort(([left], [right]) => left.localeCompare(right))) : item);
}
