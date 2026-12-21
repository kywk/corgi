import { schemas } from './generated/admin-routes';

export interface Schema {
  $ref?: string;
  type?: string | string[];
  properties?: Record<string, Schema>;
  required?: string[];
  items?: Schema;
  enum?: unknown[];
  const?: unknown;
  anyOf?: Schema[];
  oneOf?: Schema[];
  description?: string;
  format?: string;
  minimum?: number;
  maximum?: number;
  minLength?: number;
  maxLength?: number;
  minItems?: number;
  writeOnly?: boolean;
}

const dictionary: Record<string, string> = {
  name: '名稱',
  id: '識別碼',
  alias: '發布別名',
  reason: '原因',
  revision: '版本',
  expectedRevision: '預期版本',
  enabled: '啟用',
  available: '可用',
  status: '狀態',
  description: '說明',
  kind: '類型',
  environment: '環境',
  agentIds: '成員 Agent',
  agentId: 'Agent ID',
  groupId: '群組 ID',
  targetType: '目標類型',
  targetId: '目標 ID',
  action: '操作',
  requestedBy: '送審人',
  request: '覆核內容',
  workspaceId: '工作區 ID',
  sourceWorkspaceId: '來源工作區 ID',
  projectId: '專案 ID',
  connectionMode: '連線模式',
  role: '角色',
  endpoint: '上游端點網址',
  cardUrl: '上游 Agent Card 網址',
  authType: '認證方式',
  authConfig: '認證設定',
  headerName: '標頭名稱',
  tokenUrl: 'Token 端點網址',
  clientId: 'Client ID',
  scopes: '授權範圍',
  modelProfile: '模型設定檔',
  availableSlots: '可用槽位',
  capacity: '總容量',
  lastSeenAt: '最近心跳',
  maxConcurrency: '最大並發數',
  rateLimitRps: '每秒請求上限 (RPS)',
  modelRequestBudget: '請求配額上限',
  capabilities: '能力清單',
  tools: '工具清單',
  resourcePools: '資源池清單',
  modelIds: '模型 ID 清單',
  settings: '設定',
  textBody: '技能內容',
  draft: '草稿',
  latestRevision: '最新版本',
  changeReasonCode: '變更原因代碼',
  requiredTools: '必要工具',
  expectedDraftVersion: '預期草稿版本',
  preflightId: '預檢 ID',
  baseRevision: '基礎版本',
  grants: '專案授權',
  actions: '允許操作',
  targets: '發布目標',
  createSubproject: '允許建立子專案',
  owner: '持有人',
  owningTeam: '負責團隊',
  expiresAt: '到期時間',
  maskedKey: '遮罩 Key',
  background: '專案背景',
  limits: '限制',
  policy: '政策',
  eventTypes: '事件類型',
  url: '接收網址',
  currency: '幣別',
  period: '週期',
  at: '時間',
  outcome: '結果',
  userId: '使用者',
  estimatedCostMicros: '預估成本（微單位）',
  accessClient: '用戶端 ID',
  credential: '憑證',
  lineage: 'Key 譜系 ID',
};

export const label = (name: string) => dictionary[name] ?? name;

export function primaryType(type?: string | string[]): string | undefined {
  if (Array.isArray(type)) return type.find((t) => t !== 'null');
  return type;
}

export function isNullable(schema: Schema, seen = new Set<Schema>()): boolean {
  if (seen.has(schema)) return false;
  seen.add(schema);
  if (Array.isArray(schema.type) && schema.type.includes('null')) return true;
  if (schema.type === 'null') return true;
  if (schema.$ref) {
    const target = schemas[schema.$ref.split('/').pop() as keyof typeof schemas] as Schema | undefined;
    if (target && isNullable(target, seen)) return true;
  }
  return !!(schema.anyOf ?? schema.oneOf)?.some((s) => isNullable(s, seen));
}

export function resolve(schema: Schema): Schema {
  if (schema.$ref) return resolve(schemas[schema.$ref.split('/').pop() as keyof typeof schemas] as Schema);
  const choice = (schema.anyOf ?? schema.oneOf)?.find((s) => primaryType(s.type) !== undefined || s.$ref);
  return choice && !schema.properties ? resolve(choice) : schema;
}
