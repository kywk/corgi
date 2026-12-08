# Rudy Harness 與 Skill 隔離試跑 v1

在 Project 自有資源的「隔離試跑」分頁，具名管理者可用合成案例試跑已儲存的單一純文字草稿。第一次試跑即可使用草稿第 1 版。每次試跑指定一個 Workspace、一個 Worker 與一個已定價的 Gateway 模型。 [需求與 RUDY-03 驗收](../docs/requirements/rudy-assistant/spec.md) · [OpenAPI](openapi-v1.json) · [部署範例](../examples/rudy-sandbox/README.md)

## 管理端

以下路徑接在 `/v1/admin/projects/{project_id}/agent-resources/{resource_id}/sandbox`。沿用 Project 自有資源庫的整案權限與 Workspace 作用範圍。預檢、啟動及取得選項需具名的資源管理者。讀者可按資源庫與 Workspace 權限查閱紀錄。越界查詢回 `404`，欠缺操作權限回 `403`。啟動須由建立該筆預檢的同一具名管理者確認。

| 方法與子路徑 | 輸入 | 回應 |
| --- | --- | --- |
| `GET /options` | | `200`。啟用的 Workspace、該範圍已核准的 Worker 及可用計價模型。Worker 選項可附即時阻擋原因。 |
| `POST /runs` | 草稿版本、目標、費用上限與案例 | `201`。先預檢並建立紀錄。`prepared` 表示可確認費用，`not_verified` 帶阻擋原因。 |
| `POST /runs/{run_id}/start` | 空本文 | `202`。重新核對當時條件並據以預留，回傳同一筆試跑。 |
| `GET /runs` | | `200`。最近 30 筆試跑摘要，依建立時間由新到舊排列。 |
| `GET /runs/{run_id}` | | `200`。原草稿、指定與實際 Worker、模型繫結、案例斷言、費用及回收紀錄。 |

預檢輸入採 `input_kind: synthetic`。每筆試跑包含 1–10 個案例，每案可用 1–4 次模型請求。案例可設定 1–16 個斷言與最多 16 個工具替身。草稿要求的工具須逐案提供替身。每個替身宣告 `id`、函式 `name`、`parameters`、選填 `description` 與固定 JSON `response`。案例輸入為 JSON 物件。`output_equals` 與 `output_contains` 比對模型輸出文字，`fixture_called` 依工具 ID 核對替身呼叫。`external_result` 一律保留 `not_verified`，即使同案的文字或工具替身斷言通過。 [可重播的預檢本文](../examples/rudy-sandbox/case.json)

發布必要案例可針對目前發布版或草稿選擇性重驗。方案試跑回傳 `evidence_plan_version`，試跑發布版時附 `baseline_revision`，此時 `draft` 與 `mounted_draft` 記錄該發布版由哪份草稿產生。方案變更後，舊費用預檢在確認時回報 `evidence_plan_changed`。 [必要案例及發布門檻](rudy-apply-v1.md#harnessskill-必要案例)

預檢有效五分鐘。重新送出 `/start` 可依同一 `run_id` 取得原工作和目前狀態。初次確認會核對草稿版本、Workspace 與模型授權、節點可用性、Project 並行額度、模型請求數及費用預算。若條件已變，回應保留原工作編號並標為 `not_verified`。`worker_offline`、`worker_busy`、`worker_draining`、`worker_capability_missing` 與 `worker_isolation_unapproved` 指向原指定節點，由操作者決定下一次的目標。只有 B 可用時，A 的案例維持 `not_verified`。試跑期限為三分鐘與當期預算截止時間兩者較早者。目標遲未領件時以 `worker_did_not_claim` 回收。

## Worker

部署使用單一 Project、容量 1、`kind: worker`、`mode: managed`、`model_route: gateway` 的專用節點。部署方先驗證該 Worker 的外連限於 Gateway，再於 `agent_resource_policy_host_approvals` 核准精確的 `(node_id, project_id, workspace_id, model_route)`，包含 `layered_load`、`gateway_tools_only` 及 `egress_isolation`。Worker 以原 `/register` 和 `/heartbeat` 申報相同能力與 `rudy.sandbox` 專用能力。Gateway 逐次核對核准、當前申報與有效範圍，既有 `/claim` 的新工作候選略過專用節點。 [節點與註冊契約](agent-nodes-v1.md)

下列端點接在 `/v1/nodes/{node_id}/rudy-sandbox`，使用原節點 Bearer。試跑的 claim 綁定實際領件的 Worker 與原節點憑證，其他節點直接呼叫結果回報端點會被拒絕。

| 方法與子路徑 | 輸入 | 回應 |
| --- | --- | --- |
| `POST /claim` | `claim_id` | `200` 回原工作、草稿文字與摘要、案例及期限。`204` 表示該節點沒有可領取的工作。重送原 `claim_id` 可取回仍有效的同一工作。 |
| `POST /runs/{run_id}/model` | `claim_id`、`case_id`、從 0 起算的 `round`、`request_sha256` | `200` 回正規化的 Chat Completions `choices`。Gateway 核對逐輪摘要、使用固定模型及費率並保管模型憑證。 |
| `POST /runs/{run_id}/finish` | `claim_id`、已驗證掛載時附 `loaded_text_sha256` | `200` 回 `run_id`。Worker 釋放記憶體中的暫時執行資料後送出；Gateway 依實際寫入的模型收據獨立計算斷言。 |

逐輪摘要以共用 `rudysandbox.RequestDigest` 計算。Gateway 重播先前模型回應和固定替身回覆，核對當輪摘要後才送出模型請求。相同工作、案例與回合的相同摘要會沿用收據，處理中回 `409 model_request_pending`，摘要不同回 `409 idempotency_conflict`。未知結果保留預留，重新讀取原收據仍無法確認時由具名管理者另開試跑。Worker 在程序記憶體中處理文字、合成輸入及固定替身資料。此版模型入口支援 Project 的直接 HTTP 綁定與已獲 Workspace 授權的 inbound OpenAI 相容 Provider。

## 費用與證據

- 付款方為路徑中的 Project。金額以幣別的百萬分之一為單位，JSON 編碼為十進位字串。`budget` 提供 Project 當期硬上限、操作者本次上限、估算用量、預留金額及費率版本。全程使用相同費率與模型繫結，Project 上限與正式工作共用。金額足夠且當期為 `hard` 模式才可確認預留。Gateway 以每次輸入、輸出 Token 上限乘以最大請求數計算最壞費用，並在每輪送出前重新驗證。
- `usage` 提供已受理模型請求數、上游回報的輸入及輸出 Token、已核計金額與未釋放金額。Token 尚待確認時為 `null`。每筆未知或缺少可靠用量的請求保留該輪上限，無法送出的請求釋放費用。試跑費用在原紀錄查閱，已核計和未釋放金額也會計入 Project 預算警示。
- `mounted_draft` 與 `actual_worker_id` 分別對應驗證過的請求摘要及節點領件。`evidence` 為 `passed`、`failed` 或 `not_verified`。讀取單筆結果時，`evidence_current` 表示執行內容與模型繫結仍對應目前草稿，適用性與各項斷言結果分別查核。顯示名稱可變更，替換執行內容、工具清單、模型端點、憑證或有效費率後須重驗。
- `cleanup.gateway` 表示試跑租約與暫存執行內容已回收。`cleanup.worker` 追蹤 `not_allocated`、`pending`、`released` 或 `unconfirmed`。逾時後可用同一 claim 補報回收，試跑結果與原費用證據仍可重開。工具替身的 `cleanup.external` 為 `not_applicable`。稽核事件以 `request_id` 關聯試跑編號，記錄具名送出者、草稿與 Worker。
