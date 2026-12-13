import { useEffect, useRef, useState } from 'react';
import { Button, Field, Notice, Stepper } from '@agent-gateway/ui';
import type { AdminClient } from '../api';
import { AdminForm, Panel, TextAreaField, TextField } from '../components';
import { projectHref } from '../routes';
import { useUnsavedChanges } from '../unsaved-changes';
import { createWithPlan, templates, templateVersion } from './project-setup-api';
import type { Template } from './project-setup-api';

export function TemplateField({ value, onChange }: { value: Template; onChange: (key: Template) => void }) {
  return <Field label="專案範本" hint={templates[value].hint}>{control =>
    <select {...control} value={value} onChange={event => onChange(event.target.value as Template)}>
      {Object.entries(templates).map(([key, item]) => <option key={key} value={key}>{item.name} v{templateVersion}</option>)}
    </select>}
  </Field>;
}

export function CreateProject({ client, workspace, onCancel }: {
  client: AdminClient; workspace: string; onCancel: () => void;
}) {
  const [id] = useState(() => 'p-' + crypto.randomUUID());
  const [name, setName] = useState('');
  const [background, setBackground] = useState('');
  const [template, setTemplate] = useState<Template>('chat');
  const [review, setReview] = useState(false);
  const [problem, setProblem] = useState<'retry' | 'uncertain'>();
  const [destination, setDestination] = useState('');
  const active = useRef<AbortController | null>(null);
  const dirty = Boolean(name || background || template !== 'chat') && !destination;
  useUnsavedChanges(dirty);
  useEffect(() => () => active.current?.abort(), []);
  useEffect(() => {
    if (!destination) return;
    // The shell checks session.project_ids before mounting the new Project.
    window.history.pushState(null, '', destination);
    window.location.reload();
  }, [destination]);
  const scope = { workspace_id: workspace, project_id: id };
  return <Panel title="新增 Project">
    <Stepper current={review ? 'review' : 'basic'} steps={[
      { id: 'basic', label: '基本資料與範本', complete: review },
      { id: 'review', label: '確認建立', complete: false },
    ]} />
    <AdminForm key={String(review)} focusOnMount title={review ? '建立摘要' : 'Project 基本資料'}
      submit={review ? problem === 'retry' ? '沿用相同 ID 重試' : '建立 Project' : '查看建立摘要'}
      disabled={!name.trim() || problem === 'uncertain'}
      onCancel={() => { if (!dirty || window.confirm('放棄新增專案的內容？')) onCancel(); }}
      onSave={async () => {
        if (!review) return setReview(true);
        const controller = new AbortController();
        active.current = controller;
        const result = await createWithPlan(client, workspace, { id, name: name.trim(), background }, template, controller.signal);
        if (controller.signal.aborted) return;
        if (result === 'retry' || result === 'uncertain') return setProblem(result);
        setDestination(projectHref(scope, undefined, { setup: '1', resume: result === 'resume' ? template : undefined }));
      }}>
      {review ? <>
        <dl className="workbench-facts">
          <div><dt>團隊</dt><dd>{workspace}</dd></div>
          <div><dt>專案</dt><dd>{name.trim()} · <code>{id}</code></dd></div>
          <div><dt>範本</dt><dd>{templates[template].name} v{templateVersion}</dd></div>
          <div><dt>下一步</dt><dd>{template === 'blank' ? templates.blank.hint : '選擇團隊已授權的模型，再核對 Agent 與額度。'}</dd></div>
        </dl>
        <p>新專案預設暫停派工，沒有模型請求額度。建立時不會授權、發布或發 Key。</p>
        {problem === 'uncertain' ? <Notice message="無法確認此 ID 的建立結果或歸屬，已停止寫入。請交由團隊管理員查核此 ID。" />
          : problem === 'retry' ? <Notice message="建立回應遺失，查無此專案。可沿用相同團隊與 ID 重試。" />
          : <div><Button onClick={() => setReview(false)}>返回修改</Button></div>}
      </> : <>
        <TextField label="名稱" required maxLength={256} value={name} onChange={event => setName(event.target.value)} />
        <TextAreaField label="背景" rows={3} value={background} onChange={event => setBackground(event.target.value)}
          hint="提供給 Agent 的工作背景。授權範圍另由任務政策設定。" />
        <TemplateField value={template} onChange={setTemplate} />
      </>}
    </AdminForm>
  </Panel>;
}
