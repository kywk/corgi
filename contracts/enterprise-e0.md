# 企業 Agent Gateway E0 契約

本契約供 E1 身分、E2 發布、E3 營運資料與 U1 管理台共用。定義企業角色、發布操作與事件格式。所有 fixture 均為合成資料。[企業規格](../docs/requirements/enterprise-agent-gateway/spec.md) · [實作追蹤](../docs/tracking/implementation.md#企業-agent-gateway) · [資料保存表](../docs/requirements/enterprise-agent-gateway/retention.md)

## 身分與範圍矩陣

範圍為 `(workspace_id, project_id)`，Workspace 擁有多個 Project，Project ID 在 Workspace 內唯一。一筆指派同時綁定角色和範圍：Workspace 指派涵蓋其下所有 Project，只有明確的全域指派可讀取全域資料。缺少授權範圍時預設拒絕。

| 身分 | 管理與操作權限 | 範圍 |
| --- | --- | --- |
| `superadmin` | 建立 Workspace，維護 Provider、模型、節點、資源池、公司 Agent 目錄、角色指派、治理設定、事件出口，並可操作所有 Workspace 內的功能。 | 全域。 |
| `ai manager` | 檢視 Provider 與模型，授權 Workspace 使用 Provider。 | 全域。 |
| `workspace admin` | 管理 Workspace 內所有 Project：政策、消費端 Key、治理、預算、Agent 配置與任務檢視。 | 指派的 Workspace。 |
| `workspace manager` | 管理 Agent、Group、資源、發布與演練。Key 寫入拒絕。 | 指派的 Workspace。 |
| `business manager` | 唯讀統計、成本與設定，密鑰遮蔽。 | 全域。 |
| `audit` | 讀取稽核事件與發布歷程的中繼資料。匯出須另外授予 `audit.export`，外洩通報另需 `key.leak.report`。 | 指派範圍。 |
| 消費端（Workspace API Key 或 OAuth） | 以服務或委派主體送件、讀取、補件、取消與取用資源。不具管理權限。 | 憑證所屬 Workspace、路徑指定且獲授權的 Project、消費端及主體。 |
| 節點 | 報到、續租、領件，以及對自身的 attempt 申請工具、使用受管模型與提交。 | 綁定的 `node_id` 與仍有效的租約。 |

角色 × 動作 × 範圍的完整矩陣見 [RBAC fixture](fixtures/project-workbench/rbac/workbench.json) 與 [HTTP v1](http-v1.md#角色與動作)。

- 值班與稽核可讀取及結束自己的 session。Project／Workspace 選單只投影名稱及識別碼。值班的任務明細使用調查用投影，稽核查詢使用事件投影。兩種角色皆拒絕設定寫入、完整組態與憑證存取。匯出須在請求範圍內同時有稽核讀取與 `audit.export` 權限。
- Project 管理者更新政策受平台上限約束。Workspace 寫入須落在可管理範圍。Key 核發與譜系管理需要 Workspace 層級授權。專案成本警示另以 Project 與譜系核對授權。Project 模型設定、全域節點、資源池與公司 Agent 目錄由平台管理。
- 瀏覽器、直接 API、深連結與內嵌宿主共用授權判定。清單、明細、統計、搜尋與匯出先依目前授權限縮，再分頁與計數。缺少、過期或撤銷憑證回 `401 unauthenticated`。角色不得執行該動作回 `403 forbidden`。允許動作但資源超出範圍時回 `404 not_found`，與查無資料相同。可見範圍內無資料時回空清單。
- 獨立模式以經驗證的 LDAP `(目錄 URL, subject)` 對應穩定 `actor.id`，透過核准群組取得角色及範圍。內嵌模式由可信 `IdentityProvider` 驗證並映射身分。兩者在每次操作重查有效授權。管理行為使用具名 actor，消費端依[憑證與綁定](agent-consumers.md)辨識主體。緊急登入須關聯可追溯的操作者及使用理由。發布核准須由具名管理者執行。
- 機器憑證記錄 ID、用途、範圍、到期、撤銷及最後使用時間。輪替沿用原授權範圍核發另一把憑證。重疊期間兩者有效，任一把到期或撤銷後下次請求即拒絕。核發時僅回傳一次密鑰。

## 配置版本與發布

公司 Agent 沿用穩定 `agent_id`，發布版本 `revision` 在各目標內遞增。目錄目標以 `agent_id` 識別。Project Agent 目標以 `(workspace_id, project_id, agent_id)` 識別。任務沿用送件時保存的快照。

| 操作 | 契約 |
| --- | --- |
| 建立與編輯 | 草稿以 `draft_id`、`draft_version` 及目標的 `base_revision` 識別。編輯提供 `expected_draft_version`，成功後遞增並使舊的審查決定失效。重設基準也產生新草稿版本。 |
| 預檢 | 記錄草稿版本、基準版本、變更原因 `change_reason_code`、受影響的 Project／Workspace 與結構化差異，涵蓋模型出口、工具與費率。正式環境擴權或改價須取得不同具名管理者的核准。 |
| 核准與駁回 | 審查綁定目標、`draft_id` 與 `draft_version`，記錄審查人、時間及審查結果。作者無法自核。駁回的版本禁止發布，可編輯成新草稿版本再送審。 |
| 發布 | 在同一交易重查範圍、草稿版本、核准、目前生效版本與預檢所依賴的版本。相符才寫入不可變的新版本及發布事件。已啟用治理的範圍，直接寫入 API 同樣被拒絕。 |
| 回復 | 取指定舊版內容建立新草稿並重新預檢，依同一規則審查、發布。結果有新的 `revision`、`previous_revision` 與 `restored_from_revision`。 |

| 條件 | HTTP | `error.code` |
| --- | --- | --- |
| 草稿版本過期、發布基準或預檢依據已變 | 409 | `version_conflict` |
| 作者自核或角色缺少審查權限 | 403 | `forbidden` |
| 缺少目前草稿版本的核准、草稿已駁回 | 409 | `invalid_state` |
| 資源不在操作者授權範圍 | 404 | `not_found` |

錯誤沿用 v1 的 `error.code` 和 `error.message`。遇到版本衝突時，在授權範圍內重讀草稿、生效設定及差異，再以目前版本重試。版本 fixture 的 `operation` 是核心與 UI 共用的操作名稱，實際路徑由 E2 定義。[版本、錯誤與快照案例](fixtures/enterprise-e0/versions.json)

送件時凍結 Agent 及分配的 `agent_revision`、`assignment_revision`、有效執行設定、費率與 `policy_version`。`model_version` 是 attempt 所用的模型設定版本，`lease_version` 用於租約並行控制。發布及回復只影響新送件，原請求重送沿用原任務及其快照。暫停或撤銷授權仍在現有檢查點即時生效。成功任務依快照結算一次。[公司 Agent 契約](http-v1.md#公司-agent-目錄與-project-agent)

## 事件與匯出

E3 事件採 `schema_version: 1`、穩定且在部署內唯一的 `event_id`、UTC `at`、`action`、`outcome`、`reason_code`、`actor` 與 `scope`。`actor` 包含 `kind`、內部 `id` 及適用時的 `role`。行為人種類為 `human`、`consumer`、`node`、`system`。無法辨識的行為人省略。`scope` 以 Project 及適用時的 Workspace 表示，空物件代表全域。稽核資料缺少 actor 或版本時省略該欄位。同一筆舊稽核 ID 在 E3 重送時沿用同一個 `event_id`。[現行 AuditEvent](../internal/gateway/audit.go)

依事件帶入相關的 `agent_id`、`task_id`、`attempt_id`、`node_id`、`tool_id`、`request_id`、`draft_id` 和版本。模型收據依 `(attempt_id, request_id)` 關聯。同時有送件快照與即時判定時，以 `policy_version` 表示快照，以 `decision_policy_version` 表示判定當下版本。排隊尚未領件時省略 `attempt_id`，只有已確認造成等待的節點才帶入 `node_id`。`outcome` 使用 `ok`、`blocked`、`denied`、`failed` 或 `unknown`，`reason_code` 使用固定代碼。

| `action` | `reason_code` 範例 | 關聯與來源 |
| --- | --- | --- |
| `task.create`、`task.queue`、`task.stop` | `accepted`、`model_not_ready`、`no_eligible_node`、`capacity_exhausted`、`project_concurrency_exhausted`、`model_budget_exhausted`、`policy_revoked`、`lease_expired` | 送件及停止沿用 v1 來源。E3 將排隊原因變化記成可追查事件。 |
| `attempt.claim`、`attempt.finish` | `claimed`、`succeeded`、`execution_failed`、`input_required`、`cancelled` | 關聯 task、attempt、node、租約版本。未領件的輪詢不產生 claim 事件。 |
| `policy.evaluate`、`tool.grant`、`tool.consume` | `policy_allowed`、`policy_denied`、`policy_revoked` | 關聯即時政策版本與適用時的 task、attempt、tool。 |
| `model.request`、`model.result`、`model.reserve`、`model.settle` | `reserved`、`succeeded`、`failed`、`unknown` | 關聯 attempt、收據 ID、模型設定版本及 `model_route`。 |
| `revision.approve`、`revision.reject`、`revision.publish`、`revision.rollback` | `approved`、`rejected`、`published`、`restored` | 關聯具名操作者、草稿、發布版本與 `change_reason_code`。經授權的稽核讀取可由版本連到結構化差異。 |
| `auth.login`、`credential.rotate`、`credential.revoke` | `authenticated`、`unauthenticated`、`rotated`、`revoked` | 使用可確認的 actor、憑證 ID 與作用範圍。拒絕事件僅向有權查看的範圍投影。 |
| `retention.purge` | `expired`、`failed` | 清理的類別、範圍、截止時間、批次 ID 與筆數。 |

管理清單先依授權篩選，依 `at` 由新到舊，同時間依唯一 ID 排序。持久外送依寫入順序使用獨立的 opaque cursor，與訂閱範圍及查詢條件綁定。由下游持久確認後才更新 checkpoint，斷線從已確認的 cursor 重試，下游依 `event_id` 去重。每次續傳重驗範圍。授權範圍內使用錯誤的 cursor 回 `400 invalid_request`，已因保存期限失效則回 `410 cursor_expired`，由接收端確認資料缺口後從仍可取得的邊界重建。[事件、重送與匯出範例](fixtures/enterprise-e0/events.json)

對外遙測預設採明列欄位的投影，包含時間、範圍、事件與關聯 ID、版本、結果代碼及延遲。授權的稽核查詢／匯出可另帶內部 actor 識別及稽核所需的結構化摘要。各投影都排除 prompt、背景與指示全文、輸入與補件、模型回應、工具參數及其摘要雜湊、領域結果及引用、憑證、目錄屬性與原始錯誤訊息。[資料保存表](../docs/requirements/enterprise-agent-gateway/retention.md)
