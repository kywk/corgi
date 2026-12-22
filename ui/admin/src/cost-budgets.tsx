import { useMemo } from 'react';
import type { Fields } from './api';
import { Badge } from './components/feedback';
import { formatMicros, term } from './format';
import { useResource } from './resources';

/** 專案清單本身沒有預算，從成本報表併入每一列。 */
export function useCostBudgets(rows: Fields[], workspaceId: string, enabled: boolean): Fields[] {
  const { data } = useResource<{ budgets: Fields[] }>('listCosts', enabled && workspaceId ? { workspaceId, limit: 1 } : null);
  return useMemo(() => {
    if (!enabled || !data) return rows;
    const byProject = new Map<unknown, Fields[]>();
    for (const budget of data.budgets) byProject.set(budget.projectId, [...(byProject.get(budget.projectId) ?? []), budget]);
    return rows.map((row) => ({ ...row, costBudgets: byProject.get(row.id) ?? [] }));
  }, [rows, data, enabled]);
}

function BudgetLine({ budget }: { budget: Fields }) {
  const ended = Date.parse(String(budget.periodEnd)) <= Date.now();
  const used = Number(budget.estimatedCostMicros) + Number(budget.heldMicros);
  return (
    <div className="budget-line">
      <span>
        {term(budget.period)} {formatMicros(budget.limitMicros, budget.currency)}
      </span>
      <small>已用 {formatMicros(used)}</small>
      {ended ? <Badge tone="warn">週期已結束，請重新設定</Badge> : <Badge value={budget.status} />}
    </div>
  );
}

export function CostBudgets({ value }: { value: unknown }) {
  if (!Array.isArray(value)) return <span className="faint">載入中</span>;
  if (!value.length) return <span className="faint">尚未設定</span>;
  return value.map((budget: Fields) => <BudgetLine key={`${budget.period}:${budget.currency}`} budget={budget} />);
}
