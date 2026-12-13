import type { AgentResourceRef } from './agent-resource-config';
import type { PlatformCaseResults } from '../rudy/rudy-sandbox-api';

export interface PlatformCaseMountLocation {
  platform_policy: PlatformCaseResults['platform_policy'];
  resource: AgentResourceRef;
  case_ids: string[];
}

export const platformCaseMessages = {
  platform_cases_required: '這個版本缺少目前平台政策要求的通過證據。請先執行平台驗收案例。',
  platform_cases_failed: '這個版本的必要平台驗收案例未通過。請查看結果，修正後重新試跑。',
};

export function isPlatformCaseProblem(code?: string): code is keyof typeof platformCaseMessages {
  return Boolean(code && Object.hasOwn(platformCaseMessages, code));
}

export function platformCasePosition(field?: string) {
  const match = field?.match(/^\/platform_cases\/(\d+)\/cases\/(\d+)$/);
  if (!match) return undefined;
  const suiteIndex = Number(match[1]);
  const caseIndex = Number(match[2]);
  return Number.isSafeInteger(suiteIndex) && Number.isSafeInteger(caseIndex) ? { suiteIndex, caseIndex } : undefined;
}

export function platformCaseAt(suites: PlatformCaseResults[], field?: string) {
  const position = platformCasePosition(field);
  if (!position) return undefined;
  const suite = suites[position.suiteIndex];
  const item = suite?.cases[position.caseIndex];
  return item ? { suite, item } : undefined;
}

export function platformCaseLocation(field?: string, suites: PlatformCaseResults[] = []) {
  const found = platformCaseAt(suites, field);
  if (found) return `${found.item.title}（${found.item.case_id}）`;
  const position = platformCasePosition(field);
  return position ? `第 ${position.suiteIndex + 1} 組平台驗收案例的第 ${position.caseIndex + 1} 項` : undefined;
}
