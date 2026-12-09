# 消費端調度 v1

Project 是發布與送件邊界。HTTP 使用 Gateway 驗證的 Project bearer 與由宿主驗證的 `X-Gateway-User-ID`。Key 固定一組 `(workspace_id, project_id)`，伺服器依 Key 決定範圍。內嵌宿主可呼叫 `SubmitWorkbenchTask` 並提供已驗證的 `WorkbenchConsumerIdentity`（`Scope`、`SourceKeyID`、`UserID`），Gateway 會再檢查來源 Key 的有效期與撤銷。

| 操作 | 契約 |
| --- | --- |
| `GET /v1/targets` | 回傳目前發布的 `publication_revision` 與可派工的 `targets`。目標使用 `type`、`id`，Group 另帶 `strategy`。Group 啟用且至少一位成員合格時才會列出。尚無發布時回傳 revision `0` 與空陣列。 |
| `POST /v1/tasks` | 僅接受 `target`、`input`、`idempotency_key`。目標型別為 `agent` 或 `group`。受理和可重送的請求均回 `202 {"task_id":"…"}`。 |
| `GET /v1/tasks/{id}` | 同一 Project 的原使用者可取得 `{task, dispatch?}`。經調度受理的任務附 `dispatch`，含發布版、原選路順序、略過原因、歷次 attempt、實際 Provider／Model、各版號與待對帳狀態。 |

Key 或使用者無效回 `401 unauthenticated`。角色或生效政策禁止回 `403`，未發布、超出範圍或其他使用者的任務回 `404 not_found`。格式或額外欄位回 `400 invalid_request`。冪等範圍為 `(workspace_id, project_id, 使用者, Key 譜系, idempotency_key)`：同範圍重用冪等鍵但改變目標型別、目標或正規化輸入，回 `409 idempotency_conflict`；不同使用者或不同 Key 譜系重用同一鍵，各自建立獨立任務。相同請求重送回原 `task_id` 與原始快照，並依目前的目標與授權重新驗證。

## 執行與費用

- Dispatch 讀取已發布版及固定的公司版本、Project Agent 配置與資源。Agent 固定一組 `provider_id` 與 `model_id`，兩者皆必填；公司 Agent 版本與 Project 分配都保存這組配對。發布清冊、Workspace 的 Provider 授權和執行政策在派工時重新核對。
- 調度依目前發布版檢查 Group 停用狀態。停用時送件及冪等重送回 `404 not_found`，排隊領件與後續備援皆無法再選該 Group 的成員，既有租約仍依目前清冊重新驗權。完成的結果與記錄的配置、版本和歷次 attempt 仍依原授權讀取。恢復發布後，新派工以新發布版為準。
- `ordered` 使用發布順序。`round_robin` 按 Project、Group 與發布版分開推進，每筆首次成功提交只推進一次。各 Gateway 共用資料庫交易鎖，首次受理保存候選次序。略過無法派工的候選會留下原因，第一個成功取得租約的候選才會佔用 Project 併行與模型請求額度。
- Group 僅在 runtime 回報已回收且確認未送出、Gateway 帳本證實上游連線建立失敗、當次所有模型路徑均已釋放、無已消耗工具 grant 時換用下一位原候選。直接調用固定指定 Agent。續行沿用原 Agent 及前次執行狀態。
- Gateway 已確認連線建立失敗時，`gateway` 路由的受管模型請求回 `502 workbench_model_not_sent`。受管 chat runtime 在 `finish` 回報 `status: "failed"`、`reclaimed: true` 與 `dispatch_outcome: "not_sent"`。
- `node_direct` 路由的內建 runtime 也會自動回報上述 `finish` 欄位。當次推論的每條直連路由須成功結算為 `not_sent`，且至少一筆結算的 `route_failure` 為 `provider_connect_failed`。單一路由可用有效的 `dispatch_token` 在結算時提交該原因，Gateway 將原因記入帳本，冷卻判定仍適用於有備援的路由。若全部路由在冷卻中，或有任何路由可能已送出、需要對帳、結算失敗或租約失效，runtime 會省略 `dispatch_outcome`。
- Gateway 核對整次 attempt 的帳本與工具 grant。可能已送出的逾時或失聯會停止選路並保留原模型預留。runtime 回報 `not_sent` 後，Gateway 若查到已消耗的工具 grant，會將 attempt 判定為 `unknown`，Group 會停止備援。模型若確定未送達，其預留仍可釋放。
- 每次領件保存獨立快照，包含實際 Agent、Provider、模型、政策與資源版本。Gateway 使用既有收據就原價目及幣別對帳。已確認未送達的模型預留會釋放，唯一成功任務費依最終成功的 Agent 快照計費。

合成案例與重播資料見 [單軌 fixture](fixtures/single-track/README.md)。

## Gateway 整合

- Gateway 的一般建置直接接上發布清冊與 Provider 授權，使用相同的目標型別。每次解析核對發布版號，再交由派工交易處理。
- Provider 即時檢查與 Agent、模型政策放在同一個條件內，讓仍在排隊的 Group 由領件重新挑選候選。
- Gateway 保存原始受理快照、每次嘗試、略過原因及分流游標。工作追查以 `task_id`、`attempt_id` 串接任務、模型收據及帳本。任務內容依既有留存政策清除時，調度留下識別與版號。

## 版本紀錄

| 版本 | 日期 | 變更 |
| --- | --- | --- |
| v1 | 2026-12-10 | 內建直連 runtime 根據已結算收據自動回報 `not_sent`，Gateway 接受單一直連路由的連線建立失敗結算證據。 |
