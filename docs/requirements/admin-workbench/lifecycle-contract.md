# W6 Agent 生命週期資料契約

公司 Agent 詳情讀取 Gateway 的生效責任人與用途。停用影響取自發布預檢。具名授權管理者可在已配置的隔離 Workspace 比較兩版試跑結果。開發預覽使用唯讀合成案例。

## 責任人與用途

- 公司草稿與版本保存 `lifecycle: { owner_actor_id: string | null, purpose: string | null }`。`owner_actor_id` 使用 Gateway 依驗證過的 OIDC 身分映射產生的穩定識別碼，介面可從帳戶選單查閱自己的識別碼。撤權後，歷史版本仍保留原識別碼。用途上限為 1,000 個 UTF-16 碼元。
- 值隨公司版本發布生效。具名全域平台管理者持 `agent.lifecycle.edit` 時可編輯公司草稿。UI 編輯另須持欄位讀權，以取得目前值。省略欄位沿用草稿或建立時的基準版本，無基準時為 `null`。個別欄位可用 `null` 清除。回復及重設基準沿用既有發布與版本檢查。
- `agent.lifecycle.read` 搭配資源權限決定單筆目錄、草稿、版本及預檢的欄位投影。有讀權時，`null` 表示未設定。稽核的 `lifecycle_change` 回傳實際授權範圍、基準版本與欄位異動，原值與新值使用相同的欄位讀權。 [HTTP v1 責任人與用途](../../../contracts/http-v1.md#公司-agent-責任人與用途)

## 停用影響

- 第一版沿用現有 `ReleasePreflight` 的 `changes`、`affected_workspaces`、`workspace_checks` 與 `at`。摘要取自所選尚未發布的公司草稿，僅使用 `enabled` 從 `true` 改為 `false` 的預檢。預檢必須對應同一草稿 ID、草稿版本及目前生效的基準版本。結果描述預檢當時的影響。
- 以 `(project_id, workspace_id)` 確認每筆 Workspace 並對應前後檢查原因。明確的空陣列代表本次預檢未列出受影響的 Workspace。缺少完整範圍時標示未知。個別檢查缺值時只顯示已回報的項目。
- 後續若需要分頁，建議以 `preflight_id` 固定時間、草稿版本及查詢範圍。回應包含 `scope`、`total`、`coverage`、`items`、`next_cursor`。服務端先依有效 grant 過濾，再從同一份快照計數與分頁。只有可完整計數的範圍回傳 `total`。需要呈現新增的不可用數量時，從同一份檢查計算 `ready` 到 `agent_disabled` 的轉移。

## 測試案例與版本試跑

| 資料 | 建議欄位與規則 |
| --- | --- |
| 測試集 | `suite_id`、`suite_revision`、`agent_id` 及案例清單。每個案例有 `case_id`、受管的測試輸入參照與驗證條件。比較兩版時固定同一測試集版本和案例集合。 |
| 試跑 | `run_id`、`target`、`baseline`、`candidate`、`suite_id`、`suite_revision`、`requested_by`、`status`、`created_at`、`finished_at`、`expires_at`。版本參照固定 `revision` 或 `draft_id` 與 `draft_version`。記錄使用的政策、模型和工具版本。 |
| 結果比較 | 每個 `case_id` 分別回傳兩版的 `outcome`（`passed`、`failed`、`skipped`、`error`）、`reason_code` 與可依權限顯示的摘要。回應帶有效案例數、缺漏數及估算時間。影響預估附計算依據，資料不足時標示未知。 |
| 費用 | 執行前揭露 `estimated_cost` 及依幣別表示的上限，金額使用 `amount_minor`。執行後記錄實際模型用量和費用，標記 `execution_kind: evaluation`。試跑費用獨立歸帳，WB-03 正式任務量、成功率、活躍 Workspace、首次等待及正式費用依此標記排除。 |

讀取與執行分別使用 `agent.evaluation.read`、`agent.evaluation.run`。具名平台管理者從公司 Agent 詳情開啟試跑，選擇隔離 Workspace，保存合成或已核准去識別化案例，選擇兩版並確認費用。內建 Chat Worker 使用核准的 Gateway 模型與案例工具替身，結果與費用透過試跑 ID 查詢。[上線契約](../../../contracts/http-v1.md#agent-版本試跑) · [驗收紀錄](evaluation-evidence.md)

## 讀取狀態

| 狀態 | 呈現 |
| --- | --- |
| 契約未啟用 | 在有權檢視的頁面標示「尚未提供」。 |
| 有讀權且無資料 | 責任人或用途顯示「未設定」。試跑未有結果時顯示空狀態。 |
| 授權不足或撤回 | 由 Gateway 拒絕或投影資料，前端清除失去授權的資料。跨範圍查不到資源時沿用現有 404 語意。 |
| 查詢失敗或回傳不完整 | 失敗提供重試。資料缺漏時標示缺少欄位或未知範圍。 |

[功能規格（WB-05 與 AC-07）](spec.md) · [HTTP v1 發布契約](../../../contracts/http-v1.md#配置治理與版本)
