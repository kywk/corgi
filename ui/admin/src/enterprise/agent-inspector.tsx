import { useId } from 'react';
import type { ReactNode } from 'react';
import { delegationKeys, delegationLabels } from '../agent-resources/agent-resource-config';
import { ReferenceValues, ResourceDisclosure } from '../agent-resources/agent-resource-controls';
import { WorkspaceResourcePreview } from '../agent-resources/agent-resource-preview';
import type { AdminRequest, CompanyAgent, WorkspaceAgentAssignment } from '../api';
import { AgentSkillList, CompanyAgentRuntimeSettings, CompanyAgentStatus } from '../company-agents';
import { Panel } from '../components';
import { NavIcon } from '../brand';
import { DetailHeader } from '../workbench/workbench-shell';
import { SectionNav } from '../section-nav';

interface InspectorProps {
  id: string;
  agent?: CompanyAgent;
  assignment?: WorkspaceAgentAssignment;
  backHref: string;
  backLabel: string;
  releaseHref?: string;
  releaseOpen: boolean;
  readDrafts?: boolean;
  scope?: { project: string; workspace: string };
  sourceHref?: string;
  taskHistoryHref?: string;
  request?: AdminRequest;
  children?: ReactNode;
}

export function AgentInspector({ id, agent, assignment, backHref, backLabel, releaseHref, releaseOpen, readDrafts = true,
  scope, sourceHref, taskHistoryHref, request, children }: InspectorProps) {
  const headingId = useId();
  const heading = <h2 id={headingId} tabIndex={-1} data-agent-inspector-heading>{agent?.name ?? id}</h2>;
  const releaseLabel = readDrafts ? '查看版本與草稿' : '查看發布歷程';
  return <section className="agent-inspector ag-stack" aria-label={scope ? undefined : agent?.name ?? id} aria-labelledby={scope ? headingId : undefined}
    data-agent-release-href={!releaseOpen ? releaseHref : undefined}>
    {scope ? <header className="agent-inspector-header">
      <div className="agent-inspector-title">
        <a className="project-back" href={backHref} aria-label={backLabel} title={backLabel}><NavIcon name="back" /></a>
        {heading}
      </div>
      {agent ? <p className="agent-inspector-id"><code>{id}</code> <CompanyAgentStatus enabled={agent.enabled} /></p> : null}
    </header> : <DetailHeader title={agent?.name ?? id} id={id} idLabel="Agent ID" backHref={backHref} backLabel={backLabel}
      focusHeading metadata={agent ? <CompanyAgentStatus enabled={agent.enabled} /> : undefined} />}
    {releaseHref ? <SectionNav label="Agent 詳情分頁" items={[
      { label: releaseOpen ? '返回 Agent 設定' : 'Agent 設定', icon: 'company-agents',
        href: releaseOpen ? releaseHref : window.location.hash, current: !releaseOpen },
      { label: releaseLabel, icon: 'audit', href: releaseOpen ? window.location.hash : releaseHref, current: releaseOpen },
    ]} /> : null}
    {!releaseOpen ? <>
      <div className="agent-inspector-meta">
        <dl className="enterprise-values">
          {scope ? <>
            <div><dt>Project</dt><dd><code>{scope.project}</code></dd></div>
            <div><dt>Workspace</dt><dd><code>{scope.workspace}</code></dd></div>
          </> : <div><dt>設定範圍</dt><dd>公司目錄</dd></div>}
          {agent ? <div><dt>公司 Agent 版本</dt><dd>{agent.revision ?? '未回報'}</dd></div> : null}
          {assignment ? <div><dt>分配版本</dt><dd>{assignment.revision || '未回報'}</dd></div> : null}
        </dl>
        {sourceHref || taskHistoryHref ? <div className="ag-actions agent-inspector-actions">
          {sourceHref ? <a href={sourceHref}>查看公司版本</a> : null}
          {taskHistoryHref ? <a href={taskHistoryHref}>查看任務快照</a> : null}
        </div> : null}
      </div>
      {agent ? <Panel title={assignment ? '生效分配' : '生效 Agent'}>
        <div className="ag-stack">
          <CompanyAgentRuntimeSettings agent={agent} showSkills={!assignment} />
          {assignment ? <AssignmentSources assignment={assignment} request={request} /> : null}
        </div>
      </Panel> : null}
      {children}
    </> : null}
  </section>;
}

function SettingSources({ label, company, override, effective }: {
  label: string; company: ReactNode; override: ReactNode; effective: ReactNode;
}) {
  return <section className="agent-setting-sources" aria-label={label}>
    <h3>{label}</h3>
    <dl>
      <div><dt>公司設定</dt><dd>{company}</dd></div>
      <div><dt>Workspace 覆寫</dt><dd>{override}</dd></div>
      <div><dt>目前生效</dt><dd>{effective}</dd></div>
    </dl>
  </section>;
}

export function AssignmentSources({ assignment, request }: { assignment: WorkspaceAgentAssignment; request?: AdminRequest }) {
  const { agent, allow_project_customization: delegated, customization } = assignment;
  const override = delegated ? customization.skills : null;
  const delegation = assignment.agent_resource_delegation;
  const domainDelegated = delegated && delegation?.write_domain_instructions;
  const domain = domainDelegated ? customization.domain_instructions : '';
  const enabled = delegationKeys.filter(key => delegated && delegation?.[key]);
  const platformSkills = delegated && delegation?.select_approved_skills ? customization.agent_resources?.platform_skill_refs : null;
  return <div className="agent-assignment-sources">
    <p className="ag-hint">{delegated ? 'Project 可選用核准的 Skill，並編輯獲分項委派的資源。' : '委派已關閉，目前沿用公司設定。'}</p>
    <SettingSources label="Skill" company={<AgentSkillList skills={agent.skills} />}
      override={!delegated ? '委派已關閉' : override === null ? '沿用平台 Skill' : override.length ? <AgentSkillList skills={override} /> : '明確選用零個 Skill'}
      effective={<AgentSkillList skills={override ?? agent.skills} />} />
    <SettingSources label="領域指示" company="Workspace 專屬欄位"
      override={domain ? <p className="agent-inspector-instructions">{domain}</p> : domainDelegated ? '未設定' : '委派已關閉'}
      effective={domain ? <p className="agent-inspector-instructions">{domain}</p> : '無領域指示'} />
    {delegation || customization.agent_resources ? <ResourceDisclosure label="資源委派與選擇">
      <dl className="enterprise-values">
        <div><dt>已委派項目</dt><dd>{enabled.length ? enabled.map(key => delegationLabels[key]).join('、') : '無'}</dd></div>
        <div><dt>選用的平台 Skill</dt><dd>{platformSkills == null ? '繼承平台預設'
          : platformSkills.length ? <ReferenceValues value={platformSkills} /> : '明確選用零個選用版本'}</dd></div>
      </dl>
    </ResourceDisclosure> : null}
    {request ? <WorkspaceResourcePreview request={request} explicitZero={platformSkills?.length === 0}
      scope={{ project: assignment.project_id, workspace: assignment.workspace_id, agent: assignment.agent_id,
        agentRevision: agent.revision, assignmentRevision: assignment.revision }} /> : null}
  </div>;
}
