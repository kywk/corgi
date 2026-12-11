# Rudy Harness 與 Skill 隔離試跑 v1

在 Project 自有資源的「隔離試跑」分頁，具名管理者可用合成案例試跑已儲存的單一純文字草稿。第一次試跑即可使用草稿第 1 版。每次試跑的 Workspace 與 Project 由資源路徑決定。Worker 與 Provider／Model 可各自指定或交由 Gateway 選擇。 [需求與 RUDY-03 驗收](../docs/requirements/rudy-assistant/spec.md) · [OpenAPI](openapi-v1.json) · [部署範例](../examples/rudy-sandbox/README.md)

## 管理端

以下路徑接在 `/v1/admin/workspaces/{workspace_id}/projects/{project_id}/agent-resources/{resource_id}/sandbox`。沿用 Project 自有資源庫的整案權限。預檢、啟動及取得選項需具名的資源管理者。讀者可按資源庫權限查閱紀錄。越界查詢回 `404`，欠缺操作權限回 `403`。啟動須由建立該筆預檢的同一具名管理者確認。

| 方法與子路徑 | 輸入 | 回應 |
| --- | --- | --- |
| `GET /options` | | `200`。路徑所屬 Workspace、該 Project 已核准的 Worker、可用且已計價的 `provider_id`／`model_id` 配對及選填的 `test_sites`。Worker 選項可附即時阻擋原因。 |
| `POST /runs` | 草稿版本、選填的目標、費用上限與案例 | `201`。先預檢並建立紀錄。`prepared` 表示可確認費用，`not_verified` 帶阻擋原因。 |
| `POST /runs/{run_id}/start` | 替身模式用空本文。首次啟動真實測試站須送 `{"confirm_external_write":true}`。 | `202`。重新核對當時條件並據以預留，回傳同一筆試跑。外部操作缺少確認時回 `409 sandbox_external_confirmation_required`。 |
| `GET /runs` | | `200`。最近 30 筆試跑摘要，依建立時間由新到舊排列。 |
| `GET /runs/{run_id}` | | `200`。原草稿、選路方式、預檢所用目標、實際領件的 Worker、模型繫結、斷言、費用、外部工單與回收紀錄。 |
| `POST /runs/{run_id}/tickets/{case_id}/reconcile` | 空本文 | `200`。試跑結束後，以原工作識別查詢待確認的工單。已確認的結果直接回原收據。 |
| `POST /runs/{run_id}/tickets/{case_id}/cleanup` | `{"confirm_cleanup":true}` | `200`。試跑結束後，在允許清理的站點刪除已確認的工單。回應含原工單編號和目前清理狀態。 |

預檢輸入採 `input_kind: synthetic`。每筆試跑包含 1–10 個案例，每案可用 1–4 次模型請求。案例可設定 1–16 個斷言與最多 16 個工具替身。每個替身宣告 `id`、函式 `name`、`parameters`、選填 `description` 與固定 JSON `response`。草稿要求的工具須逐案在預檢中設定。案例輸入為 JSON 物件。`output_equals` 與 `output_contains` 比對模型輸出文字，`fixture_called` 依工具 ID 核對替身呼叫。替身模式的 `external_result` 維持 `not_verified`。 [替身預檢本文](../examples/rudy-sandbox/case.json)

選用真實測試站時，`test_site_id` 須屬於路徑的 Workspace 與 Project，`idempotency_key` 必填，且 `model_requests_per_case` 至少為 2。至少一個案例須明示 `create_test_ticket: true`，並含 `{"kind":"external_result","expected":"tickets.create"}`。同案的 `tickets.create` 由測試站工具提供，其他資料維持案例聲明的工具替身。預檢回應揭露目的地和逐案的外部寫入計畫。相同 Workspace、Project、資源、具名操作者與鍵重送相同內容會取得原試跑，內容不同回 `409 idempotency_conflict`。 [測試站預檢本文](../examples/rudy-sandbox/ticket-case.json)

發布必要案例方案須指定 Worker 和模型，可針對目前發布版或草稿選擇性重驗。方案試跑回傳 `evidence_plan_version`，試跑發布版時附 `baseline_revision`，此時 `draft` 與 `mounted_draft` 記錄該發布版由哪份草稿產生。選案含真實工單時，沿用目的地預覽、確認寫入、對帳與清理。方案變更後，舊費用預檢在確認時回報 `evidence_plan_changed`。 [必要案例及發布門檻](rudy-apply-v1.md#harnessskill-必要案例)

### 指定與自動選路

`POST /runs` 可獨立指定 `worker_id` 與 `provider_id`／`model_id` 配對。兩個模型欄位須成對提供。省略 Worker 或模型配對時，Gateway 依識別碼順序選擇當下符合條件的目標。Worker 須在 Project 允許的資源池內，並符合該 Workspace 的隔離核准、線上容量、專用能力與測試站需求。模型須符合 Project 政策、Workspace 的 Provider 授權、試跑支援的路由、有效費率、輸入上限與當期預算。`cost_cap_micros` 以所選模型的費率幣別核對，回傳於 `budget.currency`。 [自動選路本文](../examples/rudy-sandbox/auto-case.json)

預檢保存並回傳 `target_worker_id`、`target_provider_id`、`target_model_id` 和附版號的模型繫結 `model`，自動欄位另以 `auto_worker: true`、`auto_model: true` 標示。`actual_worker_id` 於 Worker 領件後出現，並可用 `run_id` 關聯逐輪用量與派送稽核。若未選出目標，對應的 `target_*_id` 為空字串。找不到合格 Worker 或模型時，狀態為 `not_verified`，分別回 `no_eligible_node` 或 `no_eligible_model`。有相容模型但輸入或費用超限時，沿用 `model_input_limit`、`run_cost_cap_exceeded`、`model_cost_budget_exhausted` 等既有原因。

預檢有效五分鐘。重新送出 `/start` 可依同一 `run_id` 取得原工作和目前狀態。初次確認會核對草稿版本、Workspace 與模型授權、節點可用性、Project 並行額度、模型請求數及費用預算。若條件已變，回應保留同一工作與目標並標為 `not_verified`。`worker_offline`、`worker_busy`、`worker_draining`、`worker_capability_missing` 與 `worker_isolation_unapproved` 指向該次預檢目標。只有 B 可用時，指定 A 的案例維持 `not_verified`。改測其他目標須建立新預檢。試跑期限為三分鐘與當期預算截止時間兩者較早者。目標遲未領件時以 `worker_did_not_claim` 回收。

## Worker

部署使用單一 Project、容量 1、`kind: worker`、`mode: managed`、`model_route: gateway` 的專用節點。部署方先驗證該 Worker 的外連限於 Gateway，再於 `agent_resource_policy_host_approvals` 核准精確的 `(node_id, workspace_id, project_id, model_route)`，包含 `layered_load`、`gateway_tools_only` 及 `egress_isolation`。Worker 以原 `/register` 和 `/heartbeat` 申報相同隔離能力。支援測試站的 Worker 註冊 `rudy.sandbox` 與 `rudy.sandbox.test-site`，只申報 `rudy.sandbox` 的 Worker 支援替身模式。Gateway 逐次核對核准、當前申報與有效範圍，既有 `/claim` 的新工作候選略過專用節點。 [節點與註冊契約](agent-nodes-v1.md)

下列端點接在 `/v1/nodes/{node_id}/rudy-sandbox`，使用原節點 Bearer。試跑的 claim 綁定實際領件的 Worker 與原節點憑證，其他節點直接呼叫結果回報端點會被拒絕。

| 方法與子路徑 | 輸入 | 回應 |
| --- | --- | --- |
| `POST /claim` | `claim_id` | `200` 回原工作、草稿文字與摘要、案例及期限。`204` 表示該節點沒有可領取的工作。重送原 `claim_id` 可取回仍有效的同一工作。 |
| `POST /runs/{run_id}/model` | `claim_id`、`case_id`、從 0 起算的 `round`、`request_sha256` | `200` 回正規化的 Chat Completions `choices`。Gateway 核對逐輪摘要、使用固定模型及費率並保管模型憑證。 |
| `POST /runs/{run_id}/ticket` | `claim_id`、`case_id` | `200` 回 `status` 及已查證時的 `ticket_id`。Gateway 重播模型收據確認原案例已呼叫核准的工具。操作進行中回 `409 sandbox_ticket_busy`，缺少有效工具呼叫回 `409 sandbox_ticket_not_called`。 |
| `POST /runs/{run_id}/finish` | `claim_id`、已驗證掛載時附 `loaded_text_sha256` | `200` 回 `run_id`。Worker 釋放記憶體中的暫時執行資料後送出；Gateway 依實際寫入的模型收據獨立計算斷言。 |

逐輪摘要以共用 `rudysandbox.RequestDigest` 計算。Gateway 重播先前模型回應、固定替身回覆與已保存的工單工具收據，核對當輪摘要後才送出模型請求。相同工作、案例與回合的相同摘要會沿用收據，處理中回 `409 model_request_pending`，摘要不同回 `409 idempotency_conflict`。未知的模型結果保留費用預留。Worker 在程序記憶體中處理文字、合成輸入與工具收據。

[平台案例](rudy-apply-v1.md#平台驗收案例)的領件回應另帶 `platform_harness`，包含固定的資源版、政策版、來源及正文摘要。Worker 驗證兩份文字的摘要，將 Harness 放入 `platform_required` 層並將 Project 資源放入 `standard` 層。Gateway 依同一層次重建模型請求，核對摘要後送出。平台案例政策已改版或固定 Harness 無法取得時，試跑回 `platform_policy_changed`。

## 模型上游

Sandbox 使用 OpenAI 相容 Provider、inbound MCP Manager 或 outbound 推論 Provider 的模型。Gateway 依完整 Workspace／Project 範圍核對 Provider／Model 的授權與 Project 模型政策。所有模型都須有當期有效費率且符合 Project 的硬預算。Manager 模型繫結包含清冊 revision。revision 變更時，舊預檢回報 `model_binding_changed`，已產生的試跑證據須重驗。 [Provider 與模型](workbench-providers-v1.md)

Gateway 使用既有 `corgi/models/chat` 或 outbound session 送出每輪請求。每輪最多 20 秒，並受試跑剩餘期限與 Gateway 模型呼叫期限限制。outbound 請求將該輪的截止時間交給供應服務。確認未送達的回合釋放該輪費用，接受後逾時或失聯且結果不明的回合保留該輪預留。外部 Worker／Manager 節點申報的 `worker_pools` 僅供任務派工，現有節點契約沒有供 Sandbox 直接調用的模型推論入口。 [節點 session 契約](node-sessions-v1.md#推論供應反向呼叫)

## 測試站轉接服務

部署管理者以 `GATEWAY_ADMIN_CONFIG.rudy_sandbox_test_sites` 配置精確的 `project_id`、`workspace_id`、`id`、`name`、HTTPS `endpoint` 和專用 `credential_env`，可選填 `allow_cleanup`。憑證環境變數名稱以 `CORGI_SANDBOX_SITE_` 開頭。設定須由服務該範圍的所有 Gateway 實例載入。目的地限已隔離的工單測試站。URL 使用已核准的完整路徑，且無帳密、查詢參數或片段。Gateway 直接呼叫配置的端點並驗證 TLS，所有重新導向維持原 HTTP 回應。 [測試站設定範例](../examples/rudy-sandbox/test-site-admin-config.json)

模型的 `create_test_ticket` 函式只接受 `{}`。Gateway 固定使用預檢的案例名稱，加上 `[Sandbox] ` 前綴作為工單標題。每案以 `<run_id>/<case_id>` 作為 `work_id`，外部寫入前先保存同一識別。轉接服務須依 `Idempotency-Key` 及 `work_id` 確保每案最多一張工單。以下操作使用同一 HTTPS 端點及專用 Bearer。

| 操作 | Gateway 送出 | 轉接服務回應 |
| --- | --- | --- |
| 建立 | `POST`，本文含 `work_id`、`title`，`Idempotency-Key` 為 `work_id` | `201` 或 `200` 且 JSON 含相同 `work_id` 與站點實際 `ticket_id`。`422` 表示建單已拒絕且無寫入。 |
| 對帳 | `GET`，查詢參數為 `work_id` | 找到時回 `200` 及與建單相同格式的收據。查無資料或未取得有效收據時保留待確認。 |
| 清理 | `DELETE`，查詢參數為 `work_id` 和 `ticket_id`，`Idempotency-Key` 為 `work_id` 加 `/cleanup` | 核對工單確實屬於原工作後清理。清理成功或同鍵已清理回 `204`，可用相同鍵重送。 |

建單逾時或回應不明時 Gateway 先查詢同一 `work_id`，後續重送 Worker 請求回原工具收據。處理中斷或查無有效收據時，工作紀錄會保留 `pending_confirmation`，管理者可按原識別再對帳。另開試跑須重新預檢、確認費用與寫入，可能產生重複工單或額外計費。管理端對帳及清理沿用原工作作用範圍及站點設定。變更目的地、憑證或清理許可會阻擋原工作再次呼叫站點，管理者仍可從原紀錄查到對帳識別與已確認的工單。操作進行中回 `409 sandbox_ticket_busy`，無有效原站點時回 `409 sandbox_test_site_changed`。

## 費用與證據

- 付款方為路徑中的 Project。金額以幣別的百萬分之一為單位，JSON 編碼為十進位字串。`budget` 提供 Project 當期硬上限、操作者本次上限、估算用量、預留金額及費率版本。全程使用相同費率與模型繫結，Project 上限與正式工作共用。金額足夠且當期為 `hard` 模式才可確認預留。Gateway 以每次輸入、輸出 Token 上限乘以最大請求數計算最壞費用，並在每輪送出前重新驗證。
- `usage` 提供已受理模型請求數、上游回報的輸入及輸出 Token、已核計金額與未釋放金額。Token 尚待確認時為 `null`。每筆未知或缺少可靠用量的請求保留該輪上限，無法送出的請求釋放費用。試跑費用在原紀錄查閱，已核計和未釋放金額也會計入 Project 預算警示。
- `mounted_draft` 與 `actual_worker_id` 分別對應驗證過的請求摘要及節點領件。`evidence` 為 `passed`、`failed` 或 `not_verified`。`external_result` 只有在取得原工作對應的站點工單編號後才通過。逾時試跑維持尚未驗證，仍可補齊外部操作證據。單筆結果的 `evidence_current` 同時核對草稿內容、模型繫結及原測試站配置。顯示名稱可變更，替換執行內容、工具清單、端點、憑證或有效費率後須重驗。
- `cleanup.gateway` 表示試跑租約與暫存執行內容已回收。`cleanup.worker` 追蹤 `not_allocated`、`pending`、`released` 或 `unconfirmed`。逾時後可用同一 claim 補報回收，試跑結果與原費用證據仍可重開。
- `external_tickets` 保有逐案 `work_id`、`status`、已確認的 `ticket_id`、`reconciled_at` 和 `cleanup_status`。外部清理須明示執行，試跑逾時及程序釋放租約後仍保留待處理資料。清理狀態可為 `not_applicable`、`pending`、`retained`、`cleaning`、`unconfirmed`、`failed` 或 `deleted`。失敗或待確認時可用原識別明示重試。成功後保留工單編號作為歷史證據。`cleanup.external` 顯示需要處理的整體狀態。稽核事件以 `request_id` 關聯試跑編號，記錄具名送出者、草稿、Worker 及工單操作結果。
