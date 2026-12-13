import type { AdminClient, Project } from '../api';
import type { EvaluationDetail, EvaluationRun } from '../enterprise/evaluation-api';
import { publicationAPI } from '../workbench/workbench-api';
import type { ProviderModelRef, PublicationTarget } from '../workbench/workbench-api';
import { templateVersion, templates } from './project-setup-api';
import type { Scope, Snapshot } from './project-setup-api';

export const sameModel = (a: ProviderModelRef, b: ProviderModelRef) =>
  a.provider_id === b.provider_id && a.model_id === b.model_id;

export function progress(project: Project, snapshot: Snapshot) {
  const { setup, models, assignments, release, resources } = snapshot;
  const template = templates[setup.template_key ?? 'blank'];
  const confirmed = !setup.partial && (!setup.revision || setup.template_version === templateVersion);
  const authorized = confirmed && setup.models.length > 0 && setup.models.every(m => models?.some(item => sameModel(m, item)));
  const selected = setup.agents.map(ref => assignments?.find(a => a.agent_id === ref.agent_id &&
    a.workspace_id === project.workspace_id && a.project_id === project.id && (a.revision ?? 0) === ref.revision));
  const assigned = authorized && selected.length > 0 && selected.every(a => a?.agent.enabled &&
    setup.models.some(m => sameModel(a, m)));
  const remaining = project.policy.model_request_budget - project.model_requests_used - project.model_requests_reserved;
  const policy = project.policy;
  const allowed = assigned && project.status === 'active' && policy.max_concurrency > 0 && remaining > 0 &&
    selected.every(a => a && policy.model_ids?.includes(a.model_id) && policy.capabilities?.includes(a.agent.capability) &&
      (a.agent.tools ?? []).every(tool => policy.tools?.includes(tool)) && Number(a.agent.model_requests) <= remaining);
  const skill = !template.skill || setup.resources.some(ref => resources.some(r => r.kind === 'skill' &&
    r.resource_id === ref.resource_id && r.revision === ref.revision));
  const settings = release?.deleted ? undefined : release?.settings;
  const paths = selected.flatMap(a => {
    if (!a || !settings) return [];
    const pin = settings.agents?.[a.agent_id];
    if (!pin || !pin.company_revision || !pin.assignment_revision || pin.assignment_revision !== a.revision || pin.company_revision !== a.agent.revision) return [];
    const targets: PublicationTarget[] = [];
    if (settings.direct_agent_ids?.includes(a.agent_id)) targets.push({ type: 'agent', id: a.agent_id });
    for (const [id, group] of Object.entries(settings.groups ?? {})) {
      if (!group.disabled && group.agent_ids.includes(a.agent_id)) targets.push({ type: 'group', id });
    }
    return targets.map(target => ({ target, assignment: a }));
  });
  const published = assigned && selected.every(a => paths.some(path => path.assignment === a));
  const tests = allowed && skill && published && confirmed
    ? paths.filter(({ assignment: { agent } }) => agent.model_route === 'gateway' &&
      Number(agent.model_requests) >= 1 && Number(agent.model_requests) <= 8) : [];
  return { confirmed, authorized, assigned, remaining, allowed, skill, published, tests };
}

type Test = ReturnType<typeof progress>['tests'][number];

export function validReceipt(run: EvaluationDetail, project: Project, test: Test, revision: number, suite: number) {
  return run.execution_kind === 'evaluation' && run.status === 'completed' && !run.content_expired &&
    run.target.workspace_id === project.workspace_id && run.target.project_id === project.id &&
    run.target.agent_id === test.assignment.agent_id && run.workbench_target.type === test.target.type &&
    run.workbench_target.id === test.target.id && run.policy_version === project.policy_version &&
    run.suite_revision === suite && 'revision' in run.candidate && run.candidate.revision === revision &&
    sameModel(run.candidate, test.assignment) && run.case_count > 0 && run.cases?.length === run.case_count &&
    run.cases.every(c => c.candidate.outcome === 'passed' && c.candidate.accounting.calls > 0 &&
      c.candidate.accounting.unknown_calls === 0);
}

export async function evidence(client: AdminClient, scope: Scope, project: Project, snapshot: Snapshot, test: Test,
  signal: AbortSignal) {
  const api = publicationAPI(client.request);
  const agent = test.assignment.agent_id;
  const revision = snapshot.release!.revision;
  const source = { ...scope, agent_id: agent };
  if (snapshot.setup.resources.length) {
    const effective = await api.resources(source, test.target, agent);
    if (effective.agent_id !== agent || effective.target.type !== test.target.type || effective.target.id !== test.target.id ||
      effective.publication_revision !== revision || effective.assignment_revision !== test.assignment.revision ||
      effective.company_revision !== test.assignment.agent.revision || !snapshot.setup.resources.every(ref =>
        effective.agent_resources?.entries.some(entry => entry.ref?.resource_id === ref.resource_id && entry.ref.revision === ref.revision))) {
      return { state: '資源版本未在此目標生效，請核對掛載與授權。', ready: false };
    }
  }
  const evaluation = api.evaluation(source, agent, test.target);
  const suite = await evaluation.suite(signal);
  let page = await evaluation.runs(signal);
  const matches = (run: EvaluationRun) => run.workbench_target.type === test.target.type && run.workbench_target.id === test.target.id;
  let latest = page.runs.find(matches);
  while (!latest && page.next_before_run_id && !signal.aborted) {
    page = await evaluation.runs(signal, page.next_before_run_id);
    latest = page.runs.find(matches);
  }
  if (!latest) return { ready: true, state: '尚未試跑' };
  const run = await evaluation.run(latest.run_id, signal);
  const passed = run.run_id === latest.run_id && run.suite_id === suite.suite_id &&
    validReceipt(run, project, test, revision, suite.suite_revision);
  return { ready: true, run: run.run_id, passed, state: passed ? '驗證通過' :
    run.status === 'running' || run.status === 'queued' ? '等待試跑完成' : '未通過或證據已失效，請核對版本並重驗。' };
}
