# 專案工作台功能對照

這份對照用來評估新版 UI 與現行 Gateway 的銜接。工作台採用 Workspace → Project → Group／Agent；正式服務目前以 Project 界定 Workspace 與消費端 Key 的範圍。原型的修改、角色切換、試跑、費用與稽核資料皆在瀏覽器內處理。

| 工作台入口 | 現行實作依據 | 原型的設計決定 |
| --- | --- | --- |
| 登入、頂列與側欄 | [登入](../../../ui/admin/src/admin-login.tsx)、[共用外框](../../../ui/admin/src/workbench-shell.tsx)、[範圍守衛](../../../ui/admin/src/workbench-access.ts) | 正式介面依[六組導覽對照](../../requirements/operations-workbench/interaction.md)與有效授權產生搜尋和收藏，登入返回與離頁行為見[設計規範](../../../ui/admin/DESIGN.md)。 |
| 專案首頁、Provider 授權、調度演練 | [Provider 模型](../../../ui/admin/src/providers-models.tsx)、[節點就緒判定](../../../internal/gateway/node_readiness.go)、[HTTP v1](../../../contracts/http-v1.md) | 移至全域 Provider 模型清單，再按 Workspace 授權。下游可選已發布的 Group 或直接呼叫 Agent。演練可注入逾時並逐次追查。 |
| Agent 工作、工作流程、執行節點 | [工作診斷](../../../ui/admin/src/enterprise/diagnostics.tsx)、[工作流程](../../../internal/gateway/workflow_views.go)、[節點清冊](../../../ui/admin/src/nodes.tsx) | 將工作、嘗試路徑、版本快照、節點心跳與席位放回專案脈絡；流程步驟連到對應工作。 |
| 用量與費用、專案執行政策 | [費用](../../../ui/admin/src/enterprise/costs.tsx)、[Project 政策](../../../ui/admin/src/projects.tsx) | 分列模型計量、成功任務費及待對帳預留；平台上限限制專案併行席位與模型請求額度。 |
| 消費端憑證 | [Project Keys](../../../ui/admin/src/keys.tsx) | Project 核發、輪替、撤銷；新舊 Key 可在切換期間並存，示範密鑰僅顯示一次。管理者身分另由存取權頁處理。 |
| 版本與發布、Harness／Skill | [發布預檢](../../../internal/gateway/release_preflight.go)、[發布收件匣](../../../internal/gateway/release_inbox.go)、[資源版本](../../../contracts/agent-resources-v1.md)、[資源政策](../../../contracts/agent-resource-policy.md) | 區別公司版本、專案分配與下游可呼叫目標；草稿可預檢、覆核與發布。套件採單一入口附件示範正式系統的多附件流程。 |
| 版本試跑 | [版本比較與成本上限](../../../ui/admin/src/enterprise/evaluation-api.ts)、[試跑執行](../../../internal/gateway/evaluation_worker.go) | 編輯合成案例與兩份示範輸出，預覽費用上限，逐案比較結果。試跑歷程與營運工作分開計量。 |
| 身分與存取權、稽核事件 | [LDAP 映射](../../../internal/gateway/ldap.go)、[授權判定](../../../internal/gateway/admin_authorization.go)、[稽核匯出](../../../internal/gateway/enterprise_diagnostics_routes.go) | 六種角色作為新版產品範本，介面呈現直接指派、群組映射、範圍與有效權限。LDAP 群組、會話、具名覆核與匯出均以本機資料模擬。 |

正式串接前需決定既有 Workspace 識別碼如何移轉、既有 Project Key 如何對應新版 Project，以及六種角色如何映射到每條 API 的動作與範圍。這三項決策會影響既有下游服務與後端授權。
