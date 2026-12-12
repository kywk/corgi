# 自治內嵌範例

範例宿主從 Go 程式呼叫 `gateway.OpenWithAdmin`，用 `AdminConfig.Identity` 提供兩個具名範例身分，分別提案及覆核。宿主在 `notes` Workspace 建立 `embedded-example` Project，同步 OpenAI 相容 Provider 的模型清冊並授權給 Workspace。接著將免費的 `embedded-notes` Agent 分配到 Project，經草稿、預檢及覆核後發布。宿主以該 Project 的 Key 與原使用者 `local-owner` 呼叫 `GET /v1/targets`，透過 `POST /v1/tasks` 提交型別為 `agent` 的目標，並以相同身分查詢任務及消費工具 grant。Worker 以獨立節點憑證領件並載入 v2 資源。`notes.read` 只允許讀取本機 `welcome` 筆記。

從儲存庫根目錄在 Linux 或 macOS 執行。使用專供此範例、已執行 `scripts/flyway.sh migrate` 的隔離 PostgreSQL 資料庫，並在 `GATEWAY_DATABASE_URL` 設定該資料庫連線資訊。專用狀態目錄保存加密金鑰、宿主憑證與任務輸出，資料庫保存任務、租約與配額。

```sh
demo_state=$(mktemp -d)
go run ./examples/embedded -state "$demo_state" -demo run first-note
```

`-demo` 啟動只監聽 loopback 的模型 fixture，提供模型清冊及 Chat Completions。模型會要求執行 `read_note`，再用工具回傳的資料產生結果。輸出 JSON 包含 `task_id`、`status`、`result_ref` 與 `output`。程式結束後可用同一個資料庫及狀態目錄查詢原任務。

```sh
go run ./examples/embedded -state "$demo_state" status TASK_ID
go run ./examples/embedded -state "$demo_state" -demo run first-note
```

第二次使用 `first-note` 與相同輸入會回傳同一筆任務。使用新的冪等鍵可提交下一筆任務。

每個獨立應用使用自己的 Project Key。本範例重用專用狀態目錄內的 Key，以同一使用者重送時會沿用原任務。獨立核發的另一支 Key 有自己的冪等範圍，讀取原譜系的新任務會回 404。

Key 過期後，宿主送件或查詢會收到 401 `unauthenticated`。換用同譜系的有效 Key 後，以原使用者及 `task_id` 查詢既有任務，或用原冪等鍵重送相同請求。持有有效租約的 Worker 可在 Key 過期後提交結果。Key 撤銷時，執行中的任務進入取消流程，原因為 `policy_revoked`。

使用自己的 OpenAI 相容 Provider 時，將 `GATEWAY_MODEL_ENDPOINT` 設成 API 基底 URL，例如 `https://models.example.invalid/v1`，另設定 `GATEWAY_MODEL_NAME` 與 `GATEWAY_MODEL_API_KEY` 並省略 `-demo`。模型 ID 須出現在 Provider 的 `/models` 清冊中，並符合 Project 政策的識別碼格式。使用不同模型 ID 時，另建隔離資料庫及專用狀態目錄。`-input` 可替換任務內容。

## 輪替 Project Key

核發非正式環境 Key 時，將範例本文送到 `POST /v1/admin/workspaces/{workspace_id}/projects/{project_id}/keys`。以實際的 Workspace、Project、負責人 ID、團隊與用途取代範例值。省略期限時使用平台的 `non_prod_max_days`。管理者可用 `GET /v1/admin/governance-settings` 讀取目前值，保留原值 `current`，例如以 `JSON.stringify({ expected: current, settings: { ...current, non_prod_max_days: 21 } })` 作為同一路徑的 `PUT` 本文。成功後再 GET 核對。收到 `409 version_conflict` 時，重新 GET 比較並再次確認變更。 [核發範例](key-issue.json)

具 `key.issue` 的管理身分可用 `GET /v1/admin/operations/inbox?workspace_id=notes&project_id=embedded-example&kind=key` 查到期提醒。確認來源為 `ok` 後讀取 `total`，按 `source_id` 對照實際 Key。輪替後重新查詢，舊 Key 在重疊期結束或到期後退出。

使用具核發權限的管理身分，將範例本文送到 `POST /v1/admin/workspaces/{workspace_id}/projects/{project_id}/keys/{key_id}/rotate`。`overlap_days` 可省略以套用治理預設。初始預設為 14 天，初始上限為 90 天。管理台可預覽指定天數的撤銷時間，Key 清單的 `revoke_after` 欄位會顯示舊 Key 實際排定的 UTC 時間。 [7 天重疊期範例](key-rotation.json)

收到 `201` 後將一次性憑證存入宿主的機密設定，在 `revoke_after` 前切換部署，並保留原使用者 ID。新舊 Key 在各自有效且尚未撤銷時可並行送件。兩支 Key 共用譜系，新 Key 可重送原請求或查詢原任務與結果。背景工作到期會撤銷舊 Key，後續請求回 `401`，由舊 Key 送出的執行中任務進入取消流程。重複輪替同一支前任 Key 會回 `409 invalid_state`。

## 暫停與恢復 Project Key

具 `key.suspend` 權限的管理者可在工作台的 API Keys 頁暫停或恢復 Key。用 API 操作時，向 `POST /v1/admin/workspaces/{workspace_id}/projects/{project_id}/keys/{key_id}/suspend` 或同一路徑的 `/resume` 動作提交含 `reason` 的 JSON 物件。暫停成功後，Key 的 `status` 為 `suspended`，`suspended_reason` 顯示原因。恢復成功後，`status` 為 `active`。

宿主送件收到 `401 credential_suspended` 時立即停止重試，提示管理者確認恢復時程。恢復後用同一支 Key、原使用者與原冪等鍵重送相同請求。持有有效租約的 Worker 可照常提交既有任務的結果。

從儲存庫根目錄執行 `go test ./examples/embedded -run TestHostSuspendedSubmission` 可重播拒絕送件、停止重試及恢復後重送。

## 申請正式環境的 Project Key

1. 以具有 `key.issue` 的具名管理身分，將[申請範例](prod-key-request.json)送到 `POST /v1/admin/workspaces/{workspace_id}/projects/{project_id}/key-requests`。記下 `201` 回應的申請單 ID。替換同一 Project 內的非正式環境 Key 時，在申請本文帶入既有的 `replaces_lineage_id`。
2. 由另一位涵蓋申請範圍且具 `key.approve` 的管理者，透過 `GET /v1/admin/key-requests?workspace_id={workspace_id}&project_id={project_id}&status=pending` 找到申請單。對 `POST /v1/admin/workspaces/{workspace_id}/projects/{project_id}/key-requests/{request_id}/approve` 送出選填的 `note`，或對 `/reject` 送出 `reason`。
3. 核准後，申請人以原身分呼叫 `POST /v1/admin/workspaces/{workspace_id}/projects/{project_id}/key-requests/{request_id}/issue`。從 `201` 回應取得一次性憑證，直接存入宿主的機密設定。管理台也可從「Key 申請單」開啟申請並領取。

送件後七天內須完成審核，核准後重新起算七天領取期限。平台可透過 `request_ttl_days` 調整兩段期限。領取會建立新譜系，原譜系可用到管理者撤銷或原有效期限屆滿。同範圍輪替沿用上方的輪替操作。

## 離職交接 Project Key

平台管理者在可捨棄的範例 Project，為 Key 設定範例中的 `owner_actor_id`。向 `POST /v1/admin/actors/{actor_id}/offboard` 送出 `offboard` 物件。回應依序列出撤銷的會話、角色指派與待交接 Key 筆數。重送可取得原結果。訂閱 `key.handover_pending` 可取得 Key 作用域、原負責人與交接期限。 [離職與接手請求範例](key-handover.json)

接手人可在管理台的 API Keys 頁選擇「交接狀態 → 待交接」，開啟「接手」並確認。API 對應 `POST /v1/admin/workspaces/{workspace_id}/projects/{project_id}/keys/{key_id}/claim`，需在 Key 的完整作用域內擁有 `key.issue`。送出範例中的 `claim` 物件可更新所屬團隊，省略 `owning_team` 則沿用。接手後的負責人為呼叫者。

初始治理設定為 14 天未接手則以 `handover_overdue` 暫停，暫停後再 30 天未接手則以 `handover_abandoned` 撤銷。交接逾期暫停的 Key 須先接手，再由具權限的操作者恢復。

## 確認 Project Key 複核

在管理台開啟「Key 複核」，依「到期」「逾期」「已完成」查閱譜系。透過 API 查詢時，使用 `GET /v1/admin/key-reviews?project_id=sample-project&workspace_id=reports&status=due`。查詢需要 `key.review` 或 `audit.read`。確認需要涵蓋該譜系的 `key.review`。

以清單中的 `workspace_id`、`project_id` 與 `id` 組成 `POST /v1/admin/workspaces/{workspace_id}/projects/{project_id}/key-reviews/{review_id}/attest`，送出[複核範例](key-review.json)中的單筆 JSON。`keep` 會從確認時間起排定下次複核。`revoke` 請在可捨棄的範例譜系試用，會撤銷同一譜系的有效 Key 並取消相關工作。完成後可在「已完成」查看紀錄，或以 `action=key_review` 篩選稽核匯出。

逾期滿寬限期會以 `review_overdue` 暫停。取得 `401 credential_suspended` 時可沿用上方的暫停與恢復流程。複核、事件與瀏覽器案例的重跑入口見[GA12 驗收](../../integration/README.md#key-定期複核ga12)。

## 變更 Project 狀態

使用該 Workspace 的管理者或平台管理者身分，將[狀態範例](project-status.json)中的單筆物件送至 `PUT /v1/admin/workspaces/{workspace_id}/projects/{project_id}/status`。依序選用 `suspend` 與 `resume`，可先停止接收新任務與租約，再恢復接收。暫停期間，新建請求回 `403 project_suspended`，原呼叫者仍可查閱既有任務。

請在可捨棄的範例 Project 試用 `archive`。封存會撤銷全部 Key 並取消未完成的任務。Project 封存後僅供查閱，後續狀態變更回 `409 invalid_state`。管理台會在送出封存前再次要求確認。

## 透過 MCP 讀取筆記

加上 `-mcp` 後，宿主會在 loopback 啟動 `2026-07-28` 的無狀態 Streamable HTTP MCP 伺服器，以專用 Bearer 保護端點，並把既有的 `notes.read` 綁到伺服器的 `read_note`。Worker 先送出 `server/discover` 及 `tools/list` 探索 `inputSchema`，再以宿主的 Project key 消費單次 grant，最後呼叫 `tools/call`。伺服器驗證每次請求的協定標頭、使用者範圍與 `note_id` 後回傳筆記。

```sh
go run ./examples/embedded -state "$demo_state" -demo -mcp run first-note-mcp
```

預期收到 `status: succeeded`，輸出包含 `Welcome note: The notes stay in the host's local collection.`。使用新的冪等鍵可以再次跑過 MCP 工具流程。省略 `-mcp` 時由既有 Go 工具轉接器執行。[MCP 設定與授權契約](../../contracts/mcp.md)
