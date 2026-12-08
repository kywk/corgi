# Rudy 首個 Gateway 接入 v1

平台管理者從登入後工作台的「Rudy」進入固定引導。接入草稿位於全平台範圍，以 `provider.settings.write` 驗讀寫權限。啟用另要求目前的管理身分為具名人員，來自已驗證的管理會話或可信宿主的具名管理身分。Bootstrap 可準備草稿、探索及實測。

## 管理 API

下表路徑以前綴 `/v1/admin/workbench/rudy/gateway` 為準。回應使用 `Cache-Control: no-store`，請求與回應 DTO 見 [OpenAPI](openapi-v1.json)。

| 方法 | 請求 | 回應 |
| --- | --- | --- |
| `GET` | 空本文 | `200`，含 `draft`、`activation`、`quota`、`verification_plan` 及 `verifications`。初始草稿與啟用均為 `null`。紀錄依新到舊排列，包含最近 20 筆及目前清冊各模型在現行、較早連線的各一筆最新實測。 |
| `PUT` | `provider_id`、`name`、`endpoint`、`expected_version`，選填 `credential` | `200`，同 GET。建立傳版本 `0`，更新傳目前 `draft.version`。 |
| `POST /discover` | `{"expected_version":2}` | `200`，同 GET。從 `draft.discovery_status`、`discovery_error_code` 和 `models[]` 判斷結果。 |
| `POST /verifications` | `Idempotency-Key` 標頭及 `model_id`、`connection_version`、`hard_limit_tokens`。另可傳 `previous_work_id`、`accept_unknown_usage`。 | `201` 單筆實測紀錄。用同鍵與相同本文查詢原工作時，進行中回 `202`，已有結果回 `200`。 |
| `GET /verifications/{work_id}` | 空本文 | `200`，原工作及其實測、配額入帳狀態與時間。 |
| `POST /activate` | `expected_version`、`work_id`、`confirmed:true` | `200`，同 GET。回應的 `activation` 含指定 Provider、模型、實測工作、草稿版本、具名確認者及時間。 |

草稿建立後可另行設定憑證。提交同一端點且省略 `credential` 時沿用已設定的值，傳入空字串可清除。更換端點或 Provider ID 時會撤下原憑證，可同時提供新值。憑證在伺服器加密保存，回應只提供 `credential_configured`。端點採 OpenAI 相容 API 基底 URL，沿用 [Provider 的端點規則](workbench-providers-v1.md#探索與同步)。

探索呼叫既定端點的 `GET /models`，沿用 Provider 的分頁、大小與逾時限制。實測僅把固定文字、指定模型 ID、非串流及單一回覆的限制送到該端點的 `POST /chat/completions`。成功須有同一模型 ID、一則有內容的助理回應及符合上限的用量。實測與探索的錯誤只回固定代碼，實測證據保存身分、狀態與用量中繼資料。

## 平台驗證配額

- `quota.pool` 為 `platform_validation`，每個 UTC 日全平台共用 1,024 Token。`resets_at` 為下一個 UTC 日的起點。
- `verification_plan` 指定單次預估輸入 60 Token、輸入上限 64 Token、輸出上限 64 Token、硬上限 128 Token。呼叫端送回目前硬上限以確認本次預留。Gateway 在交易中先檢查餘額並預留 128 Token，再發送一次上游請求，送出的 `max_tokens` 為 64。
- `usage_status` 為 `measured` 時按 `input_tokens` 加 `output_tokens` 入帳。能確認請求未送出的 `not_sent` 為 0。進行中 `reserved` 與用量待確認 `unknown` 均保留全額。上游回報超出界限時實測失敗，保留全額配額。
- 呼叫上游最長 10 秒，可受 Gateway 更短的呼叫期限限制。回應逾時會以 `failed` 記錄，並可用工作 ID 重開。Gateway 中斷後仍留有預留，下一次讀取會將逾期且未結算的工作標為 `verification_interrupted`。同一模型另開工作須提供最新的 `previous_work_id`，前一筆用量待確認時須明確傳 `accept_unknown_usage:true`。

此配額以 Token 計量，由首個 Gateway 與後續客服模型實測共用，獨立於 Project 帳本與客服對話配額。上游帳單以供應商回報為準。[客服選路與配額](rudy-chat-v1.md)

## 證據與啟用

啟用使用目前草稿版本、目前清冊與該模型的最新通過實測。端點、Provider ID 或憑證變更會遞增 `connection_version` 並清空清冊。歷史紀錄可查閱。只更改顯示名稱會遞增草稿版本，有效證據可沿用。

版本比較以同一模型及原實測工作呈現連線改動前後的結果。可單獨重新實測候選模型。 [版本比較及套用](rudy-apply-v1.md#客服模型版本比較)

成功啟用會在同一交易建立已啟用的 `openai_compatible` Provider、儲存清冊和 Rudy 首個客服模型綁定，並留下 `rudy.gateway.activate` 稽核事件。新清冊僅啟用本次選定的模型。事件連結確認者、草稿版本及實測工作。相同具名確認者重送相同確認會取得原結果。Workspace 使用權沿用 [Provider grant](workbench-providers-v1.md) 管理。

| 代碼 | 條件 |
| --- | --- |
| `401 unauthenticated`、`403 forbidden`、`404 not_found` | 會話、具名身分、授權或工作識別核對失敗。 |
| `409 version_conflict` | 草稿或連線版本改變、探索被更新的請求取代、重試引用過期工作或指定模型仍在實測。 |
| `409 invalid_state` | 缺少可執行的草稿或憑證，或已完成首個 Gateway 啟用。 |
| `409 rudy_provider_exists` | Provider ID 已有正式資料。 |
| `409 rudy_discovery_required`、`409 rudy_evidence_required` | 缺少目前連線的清冊或指定模型的通過證據。 |
| `409 rudy_hard_limit`、`409 rudy_quota_exhausted` | 核准硬上限與目前方案不符，或剩餘平台配額不足。 |
| `409 rudy_usage_unconfirmed`、`409 idempotency_conflict` | 另開工作缺少用量待確認的明確同意，或同一冪等鍵的請求內容不同。 |

操作範例與驗收指令見 [接入範例](../examples/rudy-gateway/README.md)及[整合驗收](../integration/README.md#rudy-首次接入)。
