import type { GatewayTask } from './api';

export const taskReasons: Record<string, string> = {
  no_eligible_node: '等候符合 Project 授權和能力需求的節點。',
  capacity_exhausted: '可用節點的席位皆已用完。',
  project_concurrency_exhausted: 'Project 已達併行上限。',
  model_not_ready: '等待模型憑證與節點就緒。',
  model_budget_exhausted: 'Project 模型請求額度已用完。',
  model_cost_route_unavailable: '等待符合 Project 成本預算的受管模型路由。',
  agent_resources_not_ready: '等候可載入此任務 Agent 資源的節點。',
  resource_policy_host_not_ready: '等候具備此資源政策所需能力的核准節點。',
  resource_policy_load_required: '等待宿主完成固定內容載入回報。',
  resource_policy_emergency_disabled: '資源政策已緊急封鎖，任務操作或結果交付受阻。',
  resource_policy_step_failed: 'Gateway 未能驗證必要步驟。',
  resource_policy_result_mismatch: '結果與必要步驟的有效驗證不符。',
  resource_revoked: '任務引用的 Agent 資源版本已撤銷。',
  cancelled: '任務已取消。',
  policy_revoked: '此任務的執行授權已撤銷。',
  lease_expired: '執行租約已逾時。',
  execution_failed: '節點回報執行失敗。',
  input_required: '等候宿主提供補充輸入。',
  workflow_managed: '請到工作流程檢視此父任務的進度。',
};

export const taskStatusLabels: Record<GatewayTask['status'], string> = {
  queued: '排隊中', running: '執行中', waiting_input: '等待補充', cancelling: '取消中',
  succeeded: '已完成', failed: '失敗', cancelled: '已取消',
};
