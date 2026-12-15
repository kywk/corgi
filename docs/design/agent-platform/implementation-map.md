# 專案工作台功能對照

這份對照用來評估新版 UI 與現行 Gateway 的銜接。工作台採用 Workspace → Project → Group／Agent；正式服務由 Workspace 核發消費端 Key，逐專案檢查操作及目標授權。原型的修改、角色切換、試跑、費用與稽核資料皆在瀏覽器內處理。

| 工作台入口 | 現行實作依據 | 原型的設計決定 |
| --- | --- | --- |
| 登入、頂列與側欄 | [登入](../../../ui/admin/src/admin-login.tsx)、[共用外框](../../../ui/admin/src/workbench/workbench-shell.tsx)、[範圍守衛](../../../ui/admin/src/workbench/workbench-access.ts) | 正式介面依[六組導覽對照](../../requirements/operations-workbench/interaction.md)與有效授權產生搜尋和收藏，登入返回與離頁行為見[設計規範](../../../ui/admin/DESIGN.md)。 |
| 專案首頁、Provider 授權、調度演練 | [Provider 模型](../../../ui/admin/src/providers/providers-models.tsx)、[節點就緒判定](../../../internal/gateway/node_readiness.go)、[HTTP v1](../../../contracts/http-v1.md) | 移至全域 Provider 模型清單，再按 Workspace 授權。下游可選已發布的 Group 或直接呼叫 Agent。演練可注入逾時並逐次追查。 |
| Agent 工作、工作流程、執行節點 | [工作診斷](../../../ui/admin/src/enterprise/diagnostics.tsx)、[工作流程](../../../internal/gateway/workflow_views.go)、[節點清冊](../../../ui/admin/src/nodes.tsx) | 將工作、嘗試路徑、版本快照、節點心跳與席位放回專案脈絡；流程步驟連到對應工作。 |
| 用量與費用、專案執行政策 | [費用](../../../ui/admin/src/enterprise/costs.tsx)、[Project 政策](../../../ui/admin/src/projects/projects.tsx) | 分列模型計量、成功任務費及待對帳預留；平台上限限制專案併行席位與模型請求額度。 |
| 消費端憑證 | [Workspace API Keys](../../../ui/admin/src/keys/keys.tsx) | Workspace 核發、輪替、撤銷；新舊 Key 可在切換期間並存，示範密鑰僅顯示一次。管理者身分另由存取權頁處理。 |
| 版本與發布、Harness／Skill | [發布預檢](../../../internal/gateway/release_preflight.go)、[發布收件匣](../../../internal/gateway/release_inbox.go)、[資源版本](../../../contracts/agent-resources-v1.md)、[資源政策](../../../contracts/agent-resource-policy.md) | 區別公司版本、專案分配與下游可呼叫目標；草稿可預檢、覆核與發布。套件採單一入口附件示範正式系統的多附件流程。 |
| 版本試跑 | [版本比較與成本上限](../../../ui/admin/src/enterprise/evaluation-api.ts)、[試跑執行](../../../internal/gateway/evaluation_worker.go) | 編輯合成案例與兩份示範輸出，預覽費用上限，逐案比較結果。試跑歷程與營運工作分開計量。 |
| 身分與存取權、稽核事件 | [LDAP 映射](../../../internal/gateway/ldap.go)、[授權判定](../../../internal/gateway/admin_authorization.go)、[稽核匯出](../../../internal/gateway/enterprise_diagnostics_routes.go) | 六種角色作為新版產品範本，介面呈現直接指派、群組映射、範圍與有效權限。LDAP 群組、會話、具名覆核與匯出均以本機資料模擬。 |

Workspace API Key 依專案授權。正式 ID 由系統核發，操作及範圍依[後臺權限](../../requirements/project-availability/admin.md)逐次驗證。
