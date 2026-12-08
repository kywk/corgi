# 範例：依 Rudy 證據套用草稿

## 建立空 Workspace

以具有全平台 `project.write` 的具名管理者進入「Rudy」的「建立空 Workspace」，例如使用 `sample-workspace` 和 128 Token 的驗證上限。取得通過的範圍與預算檢查後勾選確認。建立完成後可在範圍選單開啟 Workspace，再安排 Project、模型及費用。

已登入的 API 客戶端可重播下列預檢。將回傳的 `preflight_id` 帶入 `POST /v1/admin/workbench/rudy/workspaces/preflights/{preflight_id}/apply`，本文傳入 `{"confirmed":true}`。

```http
POST /v1/admin/workbench/rudy/workspaces/preflights
Content-Type: application/json

{"workspace_id":"sample-workspace","validation_limit_tokens":128}
```

## 比較模型與資源

1. 依 [首個 Gateway 範例](../rudy-gateway/README.md)實測指定模型。修改端點或測試憑證、重新探索，再只實測候選模型。從「模型版本比較」打開兩筆工作核對連線版號與用量。正式啟用選擇目前連線的通過結果。
2. 建立專用 Worker、測試 Workspace、已定價模型及 Project 硬上限。開啟純文字 Harness／Skill 的「隔離試跑」，設定必要案例並儲存。API 客戶端可將 `required-cases.json` 的 `expected_plan_version` 及 `settings` 代入 `PUT /v1/admin/projects/{project_id}/agent-resources/{resource_id}/sandbox/evidence`。首次使用 `0`，並填入目前草稿版號、Workspace、Worker 及模型。 [Sandbox 範例](../rudy-sandbox/README.md) · [必要案例 JSON](required-cases.json)
3. 在「必要案例與版本比較」切換目前發布版與候選草稿，勾選要驗證的案例。可逐案確認費用並試跑，兩版結果都會連回原紀錄。調整第二項案例的斷言並儲存，第一項保有結果，選取第二項重新預檢。API 預檢本文範例如下。
4. 候選草稿的案例都通過後，到「版本與管理」執行發布預檢。若此 Project 啟用發布治理或候選草稿增加了必要工具，請由另一個具名管理帳號讀取相同預檢並核准。確認發布後，從版本詳情查閱方案、使用的試跑及發布、覆核紀錄。

```http
POST /v1/admin/projects/sample-project/agent-resources/sample-resource/sandbox/evidence/runs
Content-Type: application/json

{"expected_plan_version":2,"expected_draft_version":3,"case_ids":["second-case"],"idempotency_key":"sample-selected-retest"}
```

請求如需比較目前發布版，加上該版的 `baseline_revision`。需要真實工單時，可將 [核准測試站案例](../rudy-sandbox/ticket-case.json) 的 `test_site_id` 和工單案例加入必要方案。只勾替身案例時依舊可獨立試跑。確認真實工單試跑後，若結果待確認，先開啟原紀錄並以「查詢原工單」取得站點編號。 [HTTP 契約](../../contracts/rudy-apply-v1.md) · [整合驗收](../../integration/README.md#rudy-工單與發布證據交會)
