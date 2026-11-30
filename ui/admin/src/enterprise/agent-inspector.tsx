import { useId } from 'react';
import type { ReactNode } from 'react';
import { formatAgentPrice } from '../agent-pricing';
import type { CompanyAgent, WorkspaceAgentAssignment } from '../api';
import { CompanyAgentStatus, modelRoutes } from '../company-agents';
import { IdentifierList, Panel } from '../components';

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
  children?: ReactNode;
}

export function AgentInspector({ id, agent, assignment, backHref, backLabel, releaseHref, releaseOpen, readDrafts = true,
  scope, sourceHref, taskHistoryHref, children }: InspectorProps) {
  const headingId = useId();
  const heading = <h2 id={headingId} tabIndex={-1} data-agent-inspector-heading>{agent?.name ?? id}</h2>;
  if (releaseOpen) return <section className="agent-inspector" aria-labelledby={headingId}>
    <header className="agent-inspector-header">
      <a className="agent-inspector-back" href={releaseHref ?? backHref} data-agent-release-link>返回 Agent 設定</a>
      {heading}
    </header>
  </section>;

  const releaseLabel = readDrafts ? '查看版本與草稿' : '查看發布歷程';
  return <section className="agent-inspector ag-stack" aria-labelledby={headingId}>
    <header className="agent-inspector-header">
      <a className="agent-inspector-back" href={backHref}>{backLabel}</a>
      {heading}
      {agent ? <p className="agent-inspector-id"><code>{id}</code> <CompanyAgentStatus enabled={agent.enabled} /></p> : null}
      <dl className="enterprise-values">
        {scope ? <>
          <div><dt>Project</dt><dd><code>{scope.project}</code></dd></div>
          <div><dt>Workspace</dt><dd><code>{scope.workspace}</code></dd></div>
        </> : <div><dt>設定範圍</dt><dd>公司目錄</dd></div>}
        {agent ? <div><dt>公司 Agent 版本</dt><dd>{agent.revision ?? '未回報'}</dd></div> : null}
        {assignment ? <div><dt>分配版本</dt><dd>{assignment.revision || '未回報'}</dd></div> : null}
      </dl>
      <div className="ag-actions agent-inspector-actions">
        {releaseHref ? <a className="button primary" href={releaseHref}
          data-agent-release-link>{releaseLabel}</a> : null}
        {sourceHref ? <a href={sourceHref}>查看公司版本</a> : null}
        {taskHistoryHref ? <a href={taskHistoryHref}>查看任務快照</a> : null}
      </div>
    </header>
    {agent ? <Panel title={assignment ? '生效分配' : '生效 Agent'}>
      <div className="agent-inspector-settings">
        <dl className="enterprise-values">
          <div><dt>能力</dt><dd><code>{agent.capability}</code></dd></div>
          <div><dt>模型路由</dt><dd>{modelRoutes[agent.model_route]}</dd></div>
          {agent.model_id ? <div><dt>模型 ID</dt><dd><code>{agent.model_id}</code></dd></div> : null}
          <div><dt>每件任務模型請求上限</dt><dd><code>{agent.model_requests}</code></dd></div>
          <div className="agent-inspector-pricing"><dt>每筆成功任務費率</dt><dd>{formatAgentPrice(agent.pricing)}</dd></div>
          <div><dt>工具白名單</dt><dd><IdentifierList values={agent.tools} /></dd></div>
          {assignment ? null : <div><dt>核准 Skill</dt><dd><SkillList skills={agent.skills} /></dd></div>}
        </dl>
        {agent.harness ? <details className="admin-details">
          <summary>檢視平台 Harness</summary><p className="agent-inspector-instructions">{agent.harness}</p>
        </details> : <p className="ag-hint">平台 Harness 未設定。</p>}
        {assignment ? <AssignmentSources assignment={assignment} /> : null}
      </div>
    </Panel> : null}
    {children}
  </section>;
}

function SkillList({ skills }: { skills: string[] }) {
  return skills?.length ? <IdentifierList values={skills} /> : '零個 Skill';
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

export function AssignmentSources({ assignment }: { assignment: WorkspaceAgentAssignment }) {
  const { agent, allow_project_customization: delegated, customization } = assignment;
  const override = delegated ? customization.skills : null;
  const domain = delegated ? customization.domain_instructions : '';
  return <div className="agent-assignment-sources">
    <p className="ag-hint">{delegated ? 'Project 可自訂領域指示與公司核准的 Skill。' : '委派已關閉，目前沿用公司設定。'}</p>
    <SettingSources label="Skill" company={<SkillList skills={agent.skills} />}
      override={!delegated ? '委派已關閉' : override === null ? '沿用平台 Skill' : override.length ? <SkillList skills={override} /> : '明確選用零個 Skill'}
      effective={<SkillList skills={override ?? agent.skills} />} />
    <SettingSources label="領域指示" company="Workspace 專屬欄位"
      override={domain ? <p className="agent-inspector-instructions">{domain}</p> : delegated ? '未設定' : '委派已關閉'}
      effective={domain ? <p className="agent-inspector-instructions">{domain}</p> : '無領域指示'} />
  </div>;
}
