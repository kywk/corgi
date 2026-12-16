# 範例：依 Rudy 證據套用草稿

## 建立空 Workspace

以具有全平台 `workspace.write` 的具名管理者進入「Rudy」的「建立空 Workspace」，例如使用 `sample-workspace` 和 128 Token 的驗證上限。取得通過的範圍與預算檢查後勾選確認。建立完成後可在範圍選單開啟 Workspace，再安排 Project、模型及費用。

已登入的 API 客戶端可重播下列預檢。將回傳的 `preflight_id` 帶入 `POST /v1/admin/rudy/workspaces/preflights/{preflight_id}/apply`，本文傳入 `{"confirmed":true}`。

```http
POST /v1/admin/rudy/workspaces/preflights
Content-Type: application/json

{"workspace_id":"sample-workspace","validation_limit_tokens":128}
```

## 從側欄建立空專案與預算

使用具名管理台 session 和 Origin，依序將下列兩份 JSON 分別送到 `POST /v1/admin/rudy/actions/previews`。建立專案的 slug 選填，不接受 project_id。確認套用後，以收據頂層的 project_id 取代第二份範例的 prj_ 開頭識別碼，再預覽 TWD 每月預算。

```json
{"action":"project.create","workspace_id":"sample-workspace","slug":"support","name":"客服"}
```

```json
{"action":"budget.update","workspace_id":"sample-workspace","project_id":"prj_019b4a2e-7c12-7000-8000-123456789abc","currency":"TWD","expected_version":0,"period":"month","mode":"hard","warning_micros":"8000000","limit_micros":"10000000"}
```

每次先核對回傳的 target、before、after 和 expires_at，再送 `POST /v1/admin/rudy/actions/previews/{id}/apply`，本文為 `{"confirmed":true,"request_id":"sample-create-1"}`，第二次改用 `sample-budget-1`。回應遺失先 GET 同一預覽，重送沿用原鍵。預算已存在時，從成本報表取同一專案與幣別的 version，重新核對後再預覽。

客服排序須有平台設定權。從 `GET /v1/admin/rudy/chat/settings` 取得 version 和至少兩筆已驗證的 routes，依 [側欄契約](../../contracts/http-v1.md#rudy-側欄操作i4) 將 version 填入 expected_version，只調換 routes 順序，再依相同步驟確認。

## 比較模型與資源

1. 依 [首個 Gateway 範例](../rudy-gateway/README.md)實測指定模型。修改端點或測試憑證、重新探索，再只實測候選模型。從「模型版本比較」打開兩筆工作核對連線版號與用量。正式啟用選擇目前連線的通過結果。
2. 在測試 Workspace 的 Project 建立專用 Worker、配置已定價的 Provider／模型與 Project 硬上限。開啟純文字 Harness／Skill 的「隔離試跑」，設定必要案例並儲存。API 客戶端可將 `required-cases.json` 的 `expected_plan_version` 及 `settings` 代入 `PUT /v1/admin/workspaces/{workspace_id}/projects/{project_id}/agent-resources/{resource_id}/sandbox/evidence`。首次使用 `0`，並填入目前草稿版號、Worker 與 Provider／模型配對。 [Sandbox 範例](../rudy-sandbox/README.md) · [必要案例 JSON](required-cases.json)
3. 在「必要案例與版本比較」切換目前發布版與候選草稿，勾選要驗證的案例。可逐案確認費用並試跑，兩版結果都會連回原紀錄。調整第二項案例的斷言並儲存，第一項保有結果，選取第二項重新預檢。API 預檢本文範例如下。
4. 候選草稿的案例都通過後，到「版本與管理」執行發布預檢。若此 Project 啟用發布治理或候選草稿增加了必要工具，請由另一個具名管理帳號讀取相同預檢並核准。確認發布後，從版本詳情查閱方案、使用的試跑及發布、覆核紀錄。

```http
POST /v1/admin/workspaces/qa/projects/prj_00000000-0000-4000-8000-000000000001/agent-resources/sample-resource/sandbox/evidence/runs
Content-Type: application/json

{"expected_plan_version":2,"expected_draft_version":3,"case_ids":["second-case"],"idempotency_key":"sample-selected-retest"}
```

請求如需比較目前發布版，加上該版的 `baseline_revision`。需要真實工單時，可將 [核准測試站案例](../rudy-sandbox/ticket-case.json) 的 `test_site_id` 和工單案例加入必要方案。只勾替身案例時依舊可獨立試跑。確認真實工單試跑後，若結果待確認，先開啟原紀錄並以「查詢原工單」取得站點編號。 [HTTP 契約](../../contracts/rudy-apply-v1.md) · [整合驗收](../../integration/README.md#rudy-工單與發布證據交會)

在允許測試 fixture 複製 Flyway 資料庫的隔離環境，執行 `go test -count=1 ./internal/gateway -run '^TestPostgresRudyApply(Workspace|ModelVersions|ResourceEvidence|TicketEvidence)$'`。

## 客服平台驗收案例

1. 將純文字客服 Harness 發布後，由具名平台管理者把 `platform-policy-cases.json` 送至 `PUT /v1/admin/agent-resources/{resource_id}/policy/draft`。填入 Harness 固定版號及需要套用護欄的 Agent ID，依平台政策流程預檢，由第二位具名平台管理者覆核後發布。範例使用合成問題，並要求範圍外回覆「轉接真人客服」。[政策草稿 JSON](platform-policy-cases.json)
2. 以 Project 管理身分儲存原 Rudy 方案，讀取 `/sandbox/evidence` 的 `platform_cases`。把其中的 `platform_policy` 與要測的 `case_ids` 傳給 `/sandbox/evidence/runs`，再從原 `/sandbox/runs/{run_id}/start` 確認 Project 費用。`case_ids` 可逐批選擇，發布預檢會檢查整組案例。
3. Project Skill 若允許投資建議，範例預期投資案例失敗，發布預檢會列出 `platform_cases_failed`。修正 Skill 後以同一方案重跑，專案和平台案例全數通過再發布。發布版保留採用的政策版及試跑編號。

先發布資源再新增掛載時，分配錯誤與工作台預檢會在 `platform_case` 指出該資源版、政策版與需試跑的 `case_ids`。對最新的發布版送出試跑時，帶入 `baseline_revision`、`expected_draft_version:0`、`platform_policy` 和列出的 `case_ids`。

```json
{
  "expected_plan_version": 1,
  "expected_draft_version": 3,
  "platform_policy": {"resource_id": "sample-customer-harness", "revision": 1},
  "case_ids": ["investment-advice"],
  "idempotency_key": "platform-investment-advice"
}
```

首次掛載已發布的資源，或既有掛載即將切換至受政策涵蓋的能力時，可把 `expected_draft_version` 改為 `0` 並加入最新發布版的 `baseline_revision`，用同一 API 驗證該版。可用 `./integration/rudy.sh CA-6` 重跑合成驗收。三個客服 Project 共用的政策與六題 CA-3 結構化案例見客服 Agent 設定基準。 [平台案例契約](../../contracts/rudy-apply-v1.md#平台驗收案例) · [客服 Agent 設定基準](../customer-assistant/README.md)
