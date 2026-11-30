# 公司 Agent 目錄、專案分配與消費契約

公司 Agent 使用穩定 agent_id。平台管理者建立 Agent、指定能力、受管模型 ID、執行路由、單件模型額度、工具白名單、Harness、Skill 與計價規則。節點是可替換的執行資源。平台管理者將 Agent 分配給 Project 內的 Workspace。消費端使用 Workspace 範圍的 Project key 與原使用者身分。

## 介面與權限

- 平台 CRUD 使用 /v1/admin/company-agents 與 /v1/admin/company-agents/{agent_id}。Agent 設定包含 id、name、enabled、capability、model_id、model_route、model_requests、tools、harness、skills、pricing。首版支援免費與每個成功任務固定價格；以整數最小貨幣單位記帳並記錄幣別。
- 平台以 /v1/admin/projects/{project_id}/workspaces/{workspace_id}/agents/{agent_id} 管理分配及是否允許專案自訂。預設使用平台 Harness 與 Skill；開放時專案管理者可修改授權的領域指示及選用核准 Skill 子集。消費端無設定權。不得藉由領域指示擴大工具、模型、節點或憑證權限。
- GET /v1/agents?workspace_id=… 僅列已分配且啟用的業務 Agent。POST /v1/tasks 僅接受 workspace_id、agent_id、input、idempotency_key。授權、路由、能力、工具、模型、預算皆由 Gateway 解析。所有 A2A 入口沿用相同決策。禁止利用舊格式、舊路徑或專案管理 API 自行選模型或改價。
- 任務保存生效配置、Harness／Skill 及費率快照。Worker 實際取得生效設定；同一任務重試不重複計價。既有歷史任務可查詢；升級先由平台建立分配，再切換產品送件。保留既有受管節點及離線 Gateway 出口。
- 平台管理台提供公司 Agent 建立、修改、停用與分配。專案頁顯示已分配項目及可編輯欄位，後端驗權。宿主只使用 Agent ID 與業務契約。

## 驗收

A1 平台建立並分配後，獲配 Workspace 可探索及送件，其他 Workspace、停用與撤銷均拒絕。
A2 HTTP／A2A 拒絕執行參數覆寫。切換模型或節點後宿主原請求仍可使用。
A3 測試專案層委派與禁止委派，Worker 收到生效設定，執行中任務保留快照。
A4 成功任務依原費率結算一次；失敗與重送不產生額外費用。
A5 平台與專案角色走管理台完成上述操作。升級、API、回復與宿主交接文件有可操作步驟。
