# Rudy 模型排錯

`GET /v1/admin/workspaces/{workspace_id}/rudy/model-diagnosis` 讀取指定範圍的模型資格與可核對的 Gateway 紀錄。使用目前的管理身分，每次查詢重新驗證授權。回應帶 `Cache-Control: no-store`。

## 查詢

| 參數 | 規則 |
| --- | --- |
| 路徑 `workspace_id` | 必填，使用 Workspace ID。 |
| `project_id` | 選填，使用該 Workspace 下的 Project ID。指定後加查 Project 政策。 |
| `provider_id`、`model_id` | 模型模式成對必填。依完整配對查詢，模型 ID 請做 URL 編碼。 |
| `task_id`、`attempt_id` | 任務模式必填 `task_id`，可另指定同一任務的 Attempt。此模式從任務或 Attempt 的 Agent 快照取出 `provider_id` 與 `model_id`，並帶回任務所屬的 Project。 |

模型模式與任務模式各自使用一組參數。重複參數、未知欄位、空白識別碼或混用模式回 `400 invalid_request`。缺少有效管理身分回 `401 unauthenticated`。缺少查詢動作權限回 `403 forbidden`。範圍超出授權、Project 父層不符、模型配對查無、任務查無或 Attempt 與任務不符回 `404 not_found`。

模型模式需同範圍的 `rudy.model.diagnose`，適用於 `superadmin`、`ai manager`、`workspace admin`、`workspace manager`、`business manager`。任務模式另需同範圍的 `settings.read`，依任務的 Workspace 與 Project 讀取任務。每項動作依目前有效指派判定。`audit` 繼續透過稽核路由查閱獲授權的事件。

## 回應

| 欄位 | 依據 |
| --- | --- |
| `scope`、`checked_at` | 已驗證的 Workspace／Project 及 Gateway 檢查時間。 |
| `status`、`blockers` | `eligible` 表示目前查到的設定均符合。`blocked` 附原因代碼。`unverified` 表示能引用該任務的中繼資料，派送紀錄尚無可確認的 Provider／模型配對。 |
| `model` | 精確的 Provider／模型配對、設定版本、Gateway 記錄的可用狀態、同步狀態與成功時間、可取得的 Manager revision、模型啟用及清冊狀態，以及本 Workspace 的 `missing`、`granted` 或 `revoked`。 |
| `project` | 目前的 Project `status`、`policy_version`、Workspace 狀態 `workspace_enabled` 與模型是否符合政策 `model_allowed`。依目前狀態及模型政策回報 `workspace_unavailable`、`project_unavailable` 或 `project_model_policy_denied`。 |
| `task` | 已授權任務或指定 Attempt 的識別碼、狀態、原因代碼及可取得的發布、政策和模型設定版本。`updated_at` 為任務更新時間。 |
| `actions` | `workspace_provider_grants` 需同 Workspace 的 `provider.grant.write`。`provider_settings` 需全域 `provider.settings.write`。前台以連結開啟既有設定頁，設定路由會再次驗權。 |

Gateway 沿用調度的 Provider 可用與 Workspace 模型資格檢視。`blockers` 涵蓋平台啟停、上游就緒、清冊、Workspace grant、Project 狀態與模型政策。當前資格與歷史任務各自保留來源及版本。診斷使用資料庫中繼資料，無須客服模型或即時上游請求。回應僅投影識別碼、版本、狀態及時間，憑證、端點、任務內容、上游本文和其他 Workspace 的資料留在原授權入口。

前台的全站 Rudy 按鈕、Provider 缺少使用權、停用或未就緒的模型、空可用清單及任務模型錯誤共用一個診斷面板。面板保留來源頁、作用範圍及已知錯誤代碼，任務以工作識別碼重新查詢。畫面切換、會話變更及登出會清除暫存的診斷並取消仍在進行的請求。

[OpenAPI](openapi-v1.json) · [HTTP 範例](../examples/rudy-model-diagnosis/README.md) · [驗收入口](../integration/README.md#rudy-01-模型排錯)
