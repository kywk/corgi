# Rudy 草稿套用 v1

管理台從「Rudy」預檢 Workspace 建立時的驗證額度、比較客服模型的實測紀錄。Project 自有 Harness／Skill 從「隔離試跑」維護發布必要案例，在「版本與管理」預檢、覆核與發布。 [OpenAPI](openapi-v1.json) · [RUDY-04 需求](../docs/requirements/rudy-assistant/spec.md) · [操作範例](../examples/rudy-apply/README.md)

建立空專案、調整專案預算及重排客服模型使用 [側欄操作契約](http-v1.md#rudy-側欄操作i4)。`project.create` 由管理者指定 `workspace_id`、`name` 與選填的 `slug`。不可指定 `project_id`。套用後以回執頂層的 `project_id` 導向正式專案，重送沿用同一收據。預覽最長有效 10 分鐘，受連線可用期限限制。稽核動作為 `rudy.action.preview` 和 `rudy.action.apply`，以 request_id 關聯預覽 ID，reason_code 區分三種操作。

## Workspace 配額預檢與確認

以下路徑接在 `/v1/admin/rudy/workspaces/preflights`。需要具名管理身分及全平台 `workspace.write` 權限。

| 方法 | 請求 | 回應 |
| --- | --- | --- |
| `POST` | `workspace_id`、`validation_limit_tokens` | `201`，包含 `preflight_id`、操作者、作用範圍、配額和各檢查結果。可要求檢查 0 至 1,024 Token。 |
| `GET /{preflight_id}` | 空本文 | `200`，由原預檢人員重開紀錄。 |
| `POST /{preflight_id}/apply` | `{"confirmed":true}` | `201`，使用 Workspace API 的建立邏輯並回傳 `applied_at`。同一人重送同一確認回 `200` 與原結果。 |

`checks.scope_available` 檢查 Workspace ID 是否可用。`checks.budget_ready` 檢查平台驗證配額是否符合指定上限。Workspace 預檢保留當時額度與重置時間，效期最長五分鐘且不得跨過配額重置。確認時重新檢查配額，並在同一交易套用 `POST /v1/admin/workspaces` 的名稱、識別碼及重複檢查規則，記錄確認收據。Workspace 名稱取預檢的 `workspace_id`。Project 後續透過 `POST /v1/admin/workspaces/{workspace_id}/projects` 建立。

其他人讀取該預檢回 `404`。預檢有阻擋或 Workspace ID 已被使用時回 `409 invalid_state`，預檢到期回 `409 version_conflict`，配額低於已確認的上限回 `409 rudy_quota_exhausted`。稽核動作為 `rudy.workspace.preflight` 與 `workspace.create`，以 Workspace ID、預檢 ID 及具名操作者關聯。

## 客服模型版本比較

「模型版本比較」使用首個 Gateway 的同一合成提示。選定模型後可比較目前連線與該模型的歷史工作，欄位包含 Provider／模型識別、草稿與連線版號、結果、用量和原工作 ID。首測前顯示尚未驗證。有結果待查或用量待對帳時保留待確認狀態。更換端點、Provider 或憑證會切換連線版號，已完成的實測保留在歷史；顯示名稱的異動沿用原連線與證據。僅重新實測需要確認的指定模型。啟用由具名管理者確認，Gateway 仍只接受目前清冊、連線及所選模型的最新通過結果。 [首個 Gateway 契約](rudy-gateway-v1.md#證據與啟用)

## Harness／Skill 必要案例

路徑接在 `/v1/admin/workspaces/{workspace_id}/projects/{project_id}/agent-resources/{resource_id}/sandbox/evidence`。以原資源庫權限檢查整個 Project。具名管理者可儲存方案、預檢試跑、審閱與發布。

| 方法 | 請求 | 回應 |
| --- | --- | --- |
| `GET` | 空本文 | `200`，含 `plan`、`draft_version`、`baseline_revision`、可用的版本摘要及逐案結果。未設定時 `plan:null`。草稿或發布版缺少時版本為 `0`。 |
| `PUT` | `expected_plan_version`、`settings` | `200`，同 GET。首次傳 `0`。設定採隔離試跑的請求格式，含目前草稿版本、指定 Worker、`provider_id` 與 `model_id`、費用上限及 1–10 項合成案例。Workspace 與 Project 取自路徑。 |
| `POST /runs` | `expected_plan_version`、`expected_draft_version`、`case_ids`、`idempotency_key`，選填 `baseline_revision` | `201`，以所選版本與案例建立 Sandbox 費用預檢。省略基準版或傳 `0` 驗證草稿，正值應等於目前發布版。相同請求及冪等鍵回原預檢。 |

兩版使用同一方案的案例輸入、斷言、工具替身、模型及指定 Worker。費用仍由原 Project 負擔，需在原 `/sandbox/runs/{run_id}/start` 確認。比較欄位的 `status` 為 `passed`、`failed`、`pending` 或 `not_verified`，能連回原工作。基準版結果用於觀察行為差異，首版可直接驗證候選。已撤銷或已清除正文的版本無法試跑。

Gateway 依案例 ID、輸入、替身、斷言、模型請求上限、資源執行內容及基準、作用範圍、指定 Worker、模型連線與有效費率辨認可沿用的結果。已開始的試跑優先於尚未開始的費用預檢，後續已開始的同案試跑會取代其舊證據。採用方案時以指定 Worker 的掛載回報與 Gateway 算出的斷言為準，每輪上游回應須帶相同模型識別。改資源顯示名稱或替身案例標題可沿用證據。改案例的輸入、斷言或實際送出的工單標題會使該案需要重驗。

同一方案可包含工具替身與真實工單案例。儲存方案時以 `test_site_id` 選擇核准的測試站，並在有外部寫入的案例明示 `create_test_ticket:true`，選案預檢再附該次工作的冪等鍵。只選替身案例時，預檢採替身模式。選到真實工單案例時，預檢列出寫入目的地並使用原試跑的具名寫入確認。站點、憑證或清理許可變更會使真實工單證據失效。

工單結果待確認時，對應案例會阻擋發布。使用原 `work_id` 對帳，取得站點的 `ticket_id` 後，已完成且其他必要斷言通過的原工作可用於預檢與發布。逾時試跑仍可補齊工單紀錄，整體執行保持尚未驗證。比較及發布記錄中的 `external_ticket` 保留原工作識別和確認工單編號，清理結果從原試跑查閱。工具替身的 `external_result` 維持 `not_verified`。 [外部測試站契約](rudy-sandbox-v1.md#測試站轉接服務)

## 預檢、覆核與發布

具名管理者新建的純文字 Project 資源會啟用證據門檻，API 建立請求可傳 `rudy_evidence_required:true` 啟用。既有資源儲存方案後也套用門檻，之後的草稿延續方案。平台資源沿用 [發布契約](agent-resources-v1.md#權限與發布)。

草稿讀取以 `rudy_evidence_required:true` 標示門檻。缺少方案時，原 `/draft/preflight` 列出 `rudy_plan_required`。有方案時回傳 `rudy_evidence`，必要候選案例缺少目前的通過證據則列出 `rudy_evidence_required`。使用 `/publish` 時一併傳 `preflight_id` 與 `expected_draft_version`。Gateway 重新核對方案、版本與每筆證據，預檢後依賴變更回 `409 version_conflict`，缺少預檢、必要證據或核准回 `409 invalid_state`。

啟用原發布治理或草稿增加必要工具時，另一位具名管理者須在同一預檢上核准。草稿作者、草稿編輯者及該草稿的案例方案編輯者均無法自批。更新案例方案會重置預檢及覆核，未受影響的案例證據可沿用。發布版本保留 `rudy_evidence` 快照、確認者、覆核與原試跑編號，並以稽核事件關聯預檢。 [整合驗收](../integration/README.md#rudy-04-依證據套用草稿)

## 平台驗收案例

專案管理者從 `GET /sandbox/evidence` 的 `platform_cases` 取得可用案例集。每組含 `platform_policy:{resource_id,revision}`、`harness_revision`、`required` 與逐案結果。`required:true` 表示當前有分配或已發布路由同時使用該平台 Harness 與此 Project 資源。只要該 Project 的生效規則（基準或 Project 例外）為 required，且未受緊急封鎖，即可在分配或路由首次採用目標能力前先行試跑。跨 Project 嘗試讀取原資源的證據或試跑回 `404 not_found`。

在 `POST /sandbox/evidence/runs` 加上取得的 `platform_policy` 並傳入該組 `case_ids`。Gateway 使用該政策的案例輸入與斷言，從原 Rudy 方案取得 Worker、Provider／模型、費用上限與每案請求上限。固定的 Harness 放入 `platform_required` 層，候選資源放入 `standard` 層。平台案例不開放工具，仍須由 Project 確認試跑費用。若政策或固定的 Harness 在啟動前已變更，該次預檢失效。專案案例和平台案例的證據各自核對，即使案例 ID 相同也是獨立結果。

Project 資源發布預檢與交易內重驗所有必要平台案例。若有案例失敗，`blockers` 或 `409` 錯誤回 `platform_cases_failed`。缺少通過結果或結果已過期時回 `platform_cases_required`。兩者的 `field` 可指向 `/platform_cases/{案例集索引}/cases/{案例索引}`。適用平台案例的草稿需要 Rudy 方案。既有試跑可驗證純文字，必須載入套件或使用工具才能通過的資源無法取得平台通過證據。

新增掛載或切換固定資源版號時，分配與工作台發布會檢查該版對目前政策的通過證據。可使用該版發布時保存的證據，或對最新發布版試跑。後者在試跑請求傳 `baseline_revision` 及 `expected_draft_version:0`，使用同一 Rudy 方案。資源若尚未儲存方案，先開啟草稿以建立方案。政策更新後既有掛載持續生效，發布下一個資源版本或新加掛載時以當時政策重驗。

分配與工作台的掛載阻擋以 `field` 指向該筆引用。分配使用原群組的零起算索引，例如 `/customization/agent_resources/project_skill_refs/1` 或 `/customization/agent_resources/harness_refs/0`。工作台使用該目標與 Agent 的生效資源清單索引，例如 `/resources/3`。預檢在 `target_checks` 記錄阻擋項目。預檢仍有效且有平台案例阻擋時，發布以 `409` 回傳第一筆此類阻擋項目的位置。

分配與工作台的掛載錯誤均附 `platform_case`。`platform_policy` 與 `resource` 各含 `resource_id` 和 `revision`，分別指向平台政策版和本 Project 資源版。`case_ids` 依政策順序列出缺少有效通過證據的案例，未試跑時列出該政策的全部案例。只要其中一案具有效失敗結果，錯誤碼為 `platform_cases_failed`，其餘缺證情形回 `platform_cases_required`。跨 Project 引用回 `not_found`。
