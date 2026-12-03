# 專案工作台消費端調度 v1

工作台以 Project 為發布與送件邊界。HTTP 使用 Gateway 驗證的 Project bearer 與由宿主驗證的 `X-Gateway-User-ID`。Key 必須限定在一組已確認對照的 Project／Workspace，伺服器依 Key 決定範圍。內嵌宿主可呼叫 `SubmitWorkbenchTask` 並提供已驗證的 `WorkbenchConsumerIdentity`，Gateway 會再檢查來源 Key 的有效期、撤銷及對照。

| 操作 | 契約 |
| --- | --- |
| `GET /v1/workbench/targets` | 回傳目前發布的 `publication_revision` 與可派工的 `targets`。目標使用 `type`、`id`，Group 另帶 `strategy`。至少一位成員合格的 Group 才會列出。尚無發布時回傳 revision `0` 與空陣列。 |
| `POST /v1/workbench/tasks` | 僅接受 `target`、`input`、`idempotency_key`。目標型別為 `agent` 或 `group`。受理和可重送的請求均回 `202 {"task_id":"…"}`。 |
| `GET /v1/workbench/tasks/{id}` | 同一 Project 的原使用者可取得 `task`。新調度另附 `dispatch`，含發布版、原選路順序、略過原因、歷次 attempt、實際 Provider／Model、各版號與待對帳狀態。既有工作以相同 task ID 讀取。 |

Key 或使用者無效回 `401 unauthenticated`。角色或生效政策禁止回 `403`，未發布、超出範圍或其他使用者的任務回 `404 not_found`。格式或額外欄位回 `400 invalid_request`。在同一原 Project 重用冪等鍵但改變原使用者、Workspace、目標型別、目標或正規化輸入，回 `409 idempotency_conflict`。同意圖的 typed Agent 與舊 `POST /v1/tasks` 共用任務與原始快照。重送依目前的目標與授權重新驗證。

## 執行與費用

- Dispatch 讀取 PW07 已發布版及固定的公司版本、分配與資源。Agent 的單一 `model_id` 指向 PW05 受管模型別名，該別名固定一組 Provider／Model。既有模型及 Agent 配置入口負責管理此綁定。發布清冊、Workspace grant 和執行政策在派工時重新核對。
- `ordered` 使用發布順序。`round_robin` 按 Project、Group 與發布版分開推進，每筆首次成功提交只推進一次。各 Gateway 共用資料庫交易鎖，首次受理保存候選次序。略過無法派工的候選會留下原因，第一個成功取得租約的候選才會佔用 Project 併行與模型請求額度。
- Group 僅在 runtime 回報已回收且確認未送出、Gateway 帳本證實上游連線建立失敗、當次所有模型路徑均已釋放、無已消耗工具 grant 時換用下一位原候選。直接調用固定指定 Agent。續行沿用原 Agent 及前次執行狀態。
- Gateway 已確認連線建立失敗時，typed 租約的受管模型請求回 `502 workbench_model_not_sent`。受管 chat runtime 在 `finish` 回報 `status: "failed"`、`reclaimed: true` 與 `dispatch_outcome: "not_sent"`。Gateway 再核對持久化證據。可能已送出的逾時或失聯會停止選路並保留原模型預留。已消耗工具 grant 也會阻止備援，模型若確定未送達，其預留仍可釋放。
- 每次領件保存獨立快照，包含實際 Agent、Provider、模型、政策與資源版本。Gateway 使用既有收據就原價目及幣別對帳。已確認未送達的模型預留會釋放，唯一成功任務費依最終成功的 Agent 快照計費。

既有 `/v1/agents`、`/v1/tasks` 以及結果、取消、續行、租約、A2A 路徑延續原契約。型別化目標的合成案例與重播位置見 [API fixture](fixtures/project-workbench/api/README.md)。

## Gateway 整合

- 併入 PW03、PW05、PW07 後，以 `pw06_integration` 建置所有提供調度的 Gateway。接線沿用 `WorkbenchTarget`、`workbenchPublishedCatalog`、`resolveWorkbenchAttempt`、`ProviderModelRef`、`requireProviderModel`。各相依就位後，可移除獨立測試的 `workbench_dispatch_standalone.go` 與接線檔的暫用建置條件。
- 保留 PW05 在既有入口的 Provider 即時檢查。調整例行到期檢查時，將 Provider 條件和 Agent、模型政策放在同一個條件內，讓仍在排隊的 typed Group 由領件重新挑選候選。
- Migration 032 保存原始受理快照、每次嘗試、略過原因及分流游標。工作追查以 `gateway_workbench_dispatches.task_id`、`gateway_workbench_dispatch_attempts.attempt_id` 串接既有任務、模型收據及帳本。任務內容依既有留存政策清除時，調度留下識別與版號。
