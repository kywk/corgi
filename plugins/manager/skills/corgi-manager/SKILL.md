---
name: corgi-manager
description: 配置 Corgi 推論供應服務（model provider，manager.py），確認模型清冊、並行名額與連線授權，以 inbound 或 outbound 模式啟動並驗證。與 Manager 模式（工頭，管理 Worker 池並領件）是不同角色。
---

# 推論供應服務

本 Skill 設定的是「推論供應服務」：把已核准的模型清冊與並行名額提供給 Corgi Gateway，由 Gateway 轉送推論。它**不是** Manager 模式（工頭）；Manager 模式由 Worker 池領件並執行任務，兩者的設定、憑證與 session 路徑（`/v1/model-providers/…` 對 `/v1/nodes/…`）互不相通。

| 連線模式 | `connection_mode` | 方向 | 適用 |
| --- | --- | --- | --- |
| inbound（預設） | 省略或 `inbound` | Gateway 連到本服務的 HTTPS `/mcp` | 服務有 Gateway 可達的位址 |
| outbound | `outbound` | 本服務主動連到 Gateway，不需開放入站埠 | 服務在防火牆或 NAT 後方 |

以下步驟 1–3、5 兩種模式共通；步驟 4 為 inbound、步驟 6 為 outbound，依模式選擇其一。步驟 1 的「Gateway 能連到的 HTTPS /mcp 網址」與監聽位址只適用 inbound。

1. 詢問 Gateway 管理網址、Provider ID，以及連線模式；inbound 另問 Gateway 能連到的 Manager HTTPS /mcp 網址、反向代理及本機監聽位址。確認模型上游為支援非串流 Chat Completions 的完整 URL。向部署者取得環境變數名稱，由部署者在服務環境注入密鑰。跨主機連線使用 TLS。
2. 請使用者逐一勾選允許 Corgi 使用的精確模型 ID，指定可授權的 Workspace 及正整數 Worker 並行上限。解釋每個 Worker 名額代表本服務執行中的一次推論，多個模型共用上限。每個核准池只啟動一個 Manager 程序。上游服務可能另行收費。
3. 回述端點、模型、範圍、並行量、清冊 revision 與啟動位置，取得使用者明確同意後才寫入配置或啟用。變更授權時重新確認，清冊變更遞增 revision。尚未回答的欄位保持待定。
4. **inbound**：依下列結構產生部署專用 JSON，數值使用同意結果。設定 CORGI_MANAGER_TOKEN 作為 Gateway 連入的專用密鑰，upstream_token_env 指向上游憑證。從本 Skill 目錄先執行 `python3 scripts/manager.py --check-config /絕對路徑/manager.json`，再執行 `python3 scripts/manager.py /絕對路徑/manager.json`。服務只使用 Python 3 標準函式庫，也可由服務管理器直接啟動，確認反向代理轉到 /mcp。
   
   ```json
   {"manager_id":"example","revision":1,"listen":"127.0.0.1","port":8765,"chat_url":"https://upstream.example/v1/chat/completions","upstream_token_env":"MODEL_TOKEN","models":["summary-model", "coding-model"],"max_workers":1}
   ```

5. 由有權限的管理者在工作台建立同 ID 的 mcp_manager Provider，填入 HTTPS 端點及專用憑證。同一 chat_url 可供應多個核准模型，請逐項核對上游接受的模型 ID。同步後比對模型清冊與工作台「最近同步的推論容量」（使用中／上限），只對已同意的 Workspace 建立 grant。使用授權範圍做一次經同意的測試呼叫，記錄成功、拒絕或尚待驗證。停用時先撤回 grant，再停止服務。

6. **outbound**：改用 `manager.outbound.example.json` 的結構，數值使用同意結果。
   - 設定 `connection_mode: "outbound"`、`gateway_url`（Gateway 的 HTTPS 根網址）與 `manager_id`（須等於 Provider ID）；不需要 `listen`、`port`。Gateway 內網自簽憑證時以 `gateway_ca_file` 指定 CA。
   - 工作台對應的 Provider 須為 `connection_mode: outbound`（endpoint 留空）。由有權限的管理者核發 Bearer token（只顯示一次），交給部署者。token 只從環境變數（預設 `CORGI_MANAGER_TOKEN`，可用 `token_env` 改名）或權限為 0600 的 `token_file` 讀取；不得寫入 JSON、命令列或紀錄。
   - `max_workers` 為本服務同時推論的名額，每個名額同一時間只處理一筆。清冊變更須遞增 `revision` 並重啟；revision 比 Gateway 記錄的舊，或同 revision 內容不同，會回 `manager_revision_conflict` 並停止。
   - 傳輸預設 `transport: "auto"`：先試 WebSocket（需安裝 `pip install websockets`，否則自動使用長輪詢），Proxy 擋住升級就改長輪詢，並每 30 分鐘左右重試 WebSocket。可設 `"long_poll"` 強制長輪詢。除 `websockets` 外只用 Python 3 標準函式庫。
   - 驗證：`python3 scripts/manager.py --check-config /絕對路徑/manager.json`，再啟動 `python3 scripts/manager.py /絕對路徑/manager.json`。工作台 Provider 的 `connection_state` 應為 `connected`，模型清冊與容量隨 session 同步；再做一次經同意的測試呼叫並記錄結果。
   - 行為：收到 `offers` 後先 `accept` 取得推論內容，依名額平行呼叫上游（上游逾時 = 截止時間 − 現在 − 5 秒），再以 `result` 提交（網路失敗時以同一內容重送，Gateway 以冪等鍵吸收）。名額已滿、模型或 revision 不符、時間不足為 `not_sent`；上游回確定錯誤為 `upstream_failed`；逾時或回覆無法驗證為 `unknown`。連線失敗以 0→30 秒完全隨機抖動退避；持有已接受的呼叫時上限改為 2 秒（Retry-After 最多等 2 秒）。憑證無效（401／4001）或被較新 session 取代（4009）時停止，不自動重開，請部署者處理。
