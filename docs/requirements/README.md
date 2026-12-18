# 需求與驗收索引

範圍統一為 Workspace ⊃ Project。多專案身分、路由與啟停依[多專案規格](project-availability/spec.md)。其餘發布與執行需求以 [Agent Gateway 規格](agent-gateway/spec.md)與[放行條件](agent-gateway/acceptance.md)判斷目標及驗收範圍。實際可呼叫的操作依下表契約、Gateway 實作與契約測試核對。歷次工作包與測試結果只代表當時的版本。

| 要確認的事項 | 需求與驗收 | 現行契約 |
| --- | --- | --- |
| 消費端註冊、Agent 配給與版本審核 | [Q1–Q74](consumer-registration/spec.md) · [開工](consumer-registration/kickoff.md) · [分工](consumer-registration/tasks.md) · [驗收](consumer-registration/acceptance.md) | 設計中，尚未實作註冊與配給握手 |
| 子專案建立、獨立配給及跨工作區移轉 | [Q1–Q46](subproject/spec.md) · [架構流程圖](subproject/architecture.md) · [分批計畫](subproject/plan.md) · [開工](subproject/kickoff.md) | SP0–SP7 已通過本機隔離驗收。[Q42–Q46](subproject/spec.md#sp7-正式決策q42q46) 已確認，見[下游差異](subproject/sp7-downstream.md)與[驗收矩陣](subproject/acceptance.md) |
| SP8 雙消費端整合 | [影響盤點](subproject/sp7-consumer-impact.md) · [規格](subproject/sp8/spec.md) · [架構圖](subproject/sp8/architecture.md) · [開工](subproject/sp8/kickoff.md) | [批次](subproject/sp8/plan.md) · [分工](subproject/sp8/tasks.md) · [AC25–34](subproject/sp8/acceptance.md) 實測紀錄 |
| 多專案授權、SDK 握手與獨立啟停 | [目標規格](project-availability/spec.md) · [分批計畫](project-availability/plan.md) · [開工](project-availability/kickoff.md) | [HTTP v1](../../contracts/http-v1.md#消費端) · [架構](project-availability/architecture.md) · [B0～B4 已放行](project-availability/verification.md)，B5 子專案另案 |
| 發布、探索、送件、補件與成果 | [公司 Agent](company-agents/spec.md)、[產品租戶](product-tenants/spec.md)、[客服](customer-assistant-consumer/spec.md) | [消費端授權](../../contracts/agent-consumers.md)、[A2A 與 MCP](../../contracts/a2a.md)、[調度](../../contracts/workbench-dispatch-v1.md) |
| 角色、管理查詢、流程及營運 | [專案工作台](project-workbench/SPEC.md)、[營運工作台](operations-workbench/spec.md)、[Rudy](rudy-assistant/spec.md)、[保留矩陣](enterprise-agent-gateway/retention.md) | [HTTP v1](../../contracts/http-v1.md)、[OpenAPI](../../contracts/openapi-v1.json) |
| 核發、輪替、成本與通知 | [Key 治理](consumer-governance/spec.md)、[案例](consumer-governance/acceptance.md) | [治理管理路由](../../contracts/http-v1.md#消費端治理管理路由)、[事件](../../contracts/consumer-events-v1.md) |
| 上游、節點與執行政策 | [節點](agent-nodes/spec.md)、[常駐連線](outbound-sessions/spec.md)、[資源庫](agent-resources/spec.md)、[政策](agent-resource-policy/spec.md) | [遠端 Agent](../../contracts/remote-agents.md)、[Worker MCP](../../contracts/worker-mcp-v1.md)、[資源政策](../../contracts/agent-resource-policy.md) |

[資料庫版本](../../db/README.md) · [整合驗收入口](../../integration/README.md) · [單軌重建紀錄](single-track/acceptance.md) · [前期管理台紀錄](admin-workbench/README.md)
