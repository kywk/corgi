# 消費端調度 v1

Project 是發布與送件邊界。透過[發布名片或 MCP](a2a.md) 選擇已授權的 Agent 或 Group。Gateway 依[消費端身分](agent-consumers.md)重新檢查動作、別名與發布版。受理時固定候選順序、業務契約及執行快照。A2A 重送沿用原訊息識別碼與輸入，兩種綁定共用去重結果。

消費端從協議回應取得成果。授權管理者可從[任務診斷](http-v1.md#企業任務診斷與稽核)追查實際成員、略過原因、版本與待對帳狀態。

## 執行與費用

- Dispatch 讀取已發布版及固定的公司版本、Project Agent 配置與資源。受管模型 Agent 固定一組 `provider_id` 與 `model_id`，遠端 Agent 依[遠端設定](remote-agents.md)執行；公司 Agent 版本與 Project 分配都保存這組配對。發布清冊、Workspace 的 Provider 授權和執行政策在派工時重新核對。
- 調度依目前發布版檢查 Group 停用狀態。停用時送件及冪等重送均遭拒絕，排隊領件與後續備援皆無法再選該 Group 的成員，既有租約仍依目前清冊重新驗權。完成的結果與記錄的配置、版本和歷次 attempt 仍依原授權讀取。恢復發布後，新派工以新發布版為準。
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
