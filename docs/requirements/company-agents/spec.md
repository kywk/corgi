# 公司 Agent 目錄、專案分配與消費契約

公司 Agent 使用穩定的 `agent_id`。平台管理者將版本分配到 Workspace 內的 Project。受管 Agent 由可替換的節點執行，[遠端 Agent](../../../contracts/remote-agents.md) 使用核准的端點與版本，不要求本地模型。

## 介面與權限

- 平台 CRUD 使用 /v1/admin/company-agents 與 /v1/admin/company-agents/{agent_id}。受管模型 Agent 設定包含 id、name、enabled、capability、provider_id、model_id、model_route、model_requests、tools、harness、skills、pricing。首版支援免費與每個成功任務固定價格；以整數最小貨幣單位記帳並記錄幣別。
- 平台以 /v1/admin/workspaces/{workspace_id}/projects/{project_id}/agents/{agent_id} 管理分配及是否允許專案自訂。預設使用平台 Harness 與 Skill；開放時專案管理者可修改授權的領域指示及選用核准 Skill 子集。消費端無設定權。不得藉由領域指示擴大工具、模型、節點或憑證權限。
- 已發布的 Agent 或 Group 各有別名。宿主依[消費端授權](../../../contracts/agent-consumers.md)讀名片或選用目錄 `GET /v1/projects/{project}/agents`，依[A2A 與 MCP](../../../contracts/a2a.md)傳入業務資料。Gateway 解析授權、路由、工具及預算，消費端不能覆寫執行設定。
- 任務保存生效配置、Harness／Skill 及費率快照。Worker 實際取得生效設定；同一任務重試不重複計價。歷史任務可查詢。
- 平台管理台提供公司 Agent 建立、修改、停用與分配。專案頁顯示已分配項目及可編輯欄位，後端驗權。宿主使用發布別名與業務契約。

## 驗收

A1 分配、授權及發布後，獲授權的 Project 消費端可探索與送件，跨 Project、停用與撤權均拒絕。
A2 透過 A2A／MCP 送件時 拒絕執行參數覆寫。切換模型或節點後宿主原請求仍可使用。
A3 測試專案層委派與禁止委派，Worker 收到生效設定，執行中任務保留快照。
A4 成功任務依原費率結算一次；失敗與重送不產生額外費用。
A5 平台與專案角色走管理台完成上述操作。升級、API、回復與宿主交接文件有可操作步驟。
