import { useState } from 'react';
import { outcomes } from './format';
import { presets } from './period';
import type { Query, Scope } from './types';
import { scope } from '../i18n';

const t = scope('monitoring');
export const groups = t.group('group.');
const filters = t.group('filter.');
export function reportScope(usage: boolean, scope: Scope, values: Query) {
  // 明確選擇只對當時的工作區與專案有效。
  const sourceOption = usage && scope.workspaceId && scope.projectId
    ? JSON.stringify([scope.workspaceId, scope.projectId])
    : '';
  const shared = !!sourceOption && values.usageScope === sourceOption;
  const filters: Query = { ...values, ...scope };
  if (shared) {
    filters.sourceProjectId = scope.projectId;
    delete filters.projectId;
  }
  return { sourceOption, shared, filters };
}

type Props = {
  values: Query;
  apply: (v: Query) => void;
  mode: string;
  zone: string;
  sourceOption: string;
  shared: boolean;
};
export function Filters({ values, apply, mode, zone, sourceOption, shared: applied }: Props) {
  const [shared, setShared] = useState(applied);
  const [period, setPeriod] = useState(values.period || 'recent');
  const [attempt, setAttempt] = useState(values.unit === 'attempt');
  const history = mode === 'task-history',
    live = mode === 'monitor-live',
    overview = mode === 'overview';
  const fields = history ? { taskId: t('taskId'), attemptId: t('attemptId'), reason: t('reason'), ...filters } : filters;
  const choices = (items: Query) =>
    Object.entries(items).map(([key, name]) => (
      <option value={key} key={key}>
        {name}
      </option>
    ));
  return (
    <form
      className="mon-line mon-query"
      onSubmit={(event) => {
        event.preventDefault();
        const form = new FormData(event.currentTarget);
        const next: Query = {};
        for (const [key, value] of form) if (String(value).trim()) next[key] = String(value).trim();
        apply(next);
      }}
    >
      {sourceOption && (
        <label>
          {t('analysisScope')}
          <select name="usageScope" value={shared ? sourceOption : ''} onChange={(e) => setShared(!!e.target.value)}>
            <option value="">{t('own')}</option>
            <option value={sourceOption}>{t('sharedProjects')}</option>
          </select>
        </label>
      )}
      {mode === 'agent-performance' && (
        <label>
          {t('compareBy')}
          <select name="groupBy" defaultValue={values.groupBy}>
            {choices(groups)}
          </select>
        </label>
      )}
      {!live && (
        <>
          <label>
            {t('periodIn', { zone })}
            <select name="period" value={period} onChange={(e) => setPeriod(e.target.value)}>
              {choices(presets)}
            </select>
          </label>
          {period === 'custom' && (
            <>
              <label>
                {t('startDate')}
                <input
                  required
                  type="date"
                  name="start"
                  defaultValue={values.start}
                  onChange={(e) => {
                    const end = e.target.form!.elements.namedItem('end') as HTMLInputElement;
                    end.min = e.target.value;
                  }}
                />
              </label>
              <label>
                {t('endDate')}
                <input required type="date" name="end" min={values.start} defaultValue={values.end} />
              </label>
            </>
          )}
          {!history && (
            <>
              <label>
                {t('granularity')}
                <select name="granularity" defaultValue={values.granularity || 'hour'}>
                  {choices({ minute: t('minute'), hour: t('hour'), day: t('daily') })}
                </select>
              </label>
              <label className="mon-check">
                <input name="compare" type="checkbox" value="yes" defaultChecked={values.compare === 'yes'} />
                {t('comparePrevious')}
              </label>
            </>
          )}
        </>
      )}
      {history && (
        <>
          <label>
            {t('unit')}
            <select
              name="unit"
              value={attempt ? 'attempt' : 'task'}
              onChange={(e) => setAttempt(e.target.value === 'attempt')}
            >
              {choices({ task: t('task'), attempt: t('attempt') })}
            </select>
          </label>
          <label>
            {t('timeBasis')}
            <select name="timeBasis" key={String(attempt)} defaultValue={values.timeBasis}>
              {choices(
                attempt ? { dispatchedAt: t('step.dispatched'), endedAt: t('step.ended') } : { acceptedAt: t('step.accepted'), completedAt: t('step.completed') },
              )}
            </select>
          </label>
          <label>
            {t('result')}
            <select name="outcome" defaultValue={values.outcome}>
              {choices({ '': t('all'), ...outcomes })}
            </select>
          </label>
        </>
      )}
      {!overview && (
        <details open={Object.keys(fields).some((k) => values[k])}>
          <summary>{t('filters')}</summary>
          <div className="mon-line">
            {Object.entries(fields).filter(([key]) => !shared || key !== 'sourceProjectId').map(([name, title]) => (
              <label key={name}>
                {title}
                <input type="search" name={name} defaultValue={values[name]} />
              </label>
            ))}
          </div>
        </details>
      )}
      <button className="primary">{t('apply')}</button>
      <button type="button" onClick={() => apply({})}>
        {t('clearFilters')}
      </button>
    </form>
  );
}
