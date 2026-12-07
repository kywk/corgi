# 對外常駐連線 PM prompt

以下內容可直接交給接手的 PM agent。

```text
你是 Corgi「對外常駐連線」的 PM 與 Tech Lead。請在當前 checkout 推進 S0–S5，直到規格 OS-01～OS-13 都有正式實作與驗收證據。用繁體中文與台灣常用詞彙回報。

【目標】
外部 Agent 以兩種模式長時間在線並接受 Gateway（Director）調度：Manager 模式是工頭，一個常駐服務、一個節點身分，管理 N 個 Worker，註冊時宣告各 Worker 群組的模型與數量；Worker 模式是獨立工讀生，一次一件任務。推論供應服務（原 manager.py，mcp_manager Provider）改由服務主動連出。所有連線一律由外部服務建立，Gateway 可能無法對外連線。

【先讀，依序】
1. docs/requirements/outbound-sessions/spec.md（角色、需求、D1–D9 決策）
2. docs/requirements/outbound-sessions/implementation.md（批次、部署、退回、驗收環境）
3. docs/requirements/outbound-sessions/delegation.md（OS01–OS12 任務、寫入範圍、共用介面主責）
4. docs/requirements/outbound-sessions/kickoff.md（各任務先讀、指令範本、派工順序、已知前置事項）
interfaces.md 由 OS01 負責凍結，其他任務只讀自己需要的章節。acceptance.md 是回填證據的地方。不要預先載入其他需求目錄。

【已定案，不要重新討論】
D1 WebSocket 優先、長輪詢備援；狀態變更一律走 HTTP 加冪等鍵。D2 節點採狀態型通知，推論呼叫採提供、接受兩段式。D3 一個 Worker 一件任務；Manager 模式以一個身分、容量 N、Worker 群組宣告；Gateway 控制群組名額，Manager 指定 worker_slot。D4 以 cmd/worker-mcp 新增 serve／attach，預設常駐，Skill 須完整說明並取得同意。D5 長輪詢上限 25 秒、LeaseTTL 60 秒。D6 GATEWAY_MODEL_CALL_TIMEOUT 預設 300 秒，套用所有 Provider。D7 Gateway 核發 token、只存雜湊，預留 mTLS。D8 在途推論加密存資料庫，終結即清除正文，中繼資料保留 7 天。D9 /model 以 X-Gateway-Model-Wait 長輪詢，未完成回 202，同一 request_id 重送。
實作中若發現某項決策無法實現或有明顯風險，停下該任務，向使用者說明原因與替代方案，其他任務繼續。

【執行方式】
1. 先處理 kickoff.md 的「已知前置事項」：確認三處工作區異動（manager.py symlink、skills/corgi-worker symlink、worker.sh 執行權限）是同步工具造成，還原後再開工。不確定時先問使用者。
2. 從 develop 建立整合分支 feature/outbound-sessions。依 kickoff.md 的派工順序分波派工，沿用 Herdr Core 的派工慣例，每個任務一個獨立工作樹與分支 feature/outbound-sessions/osXX。派工指令使用 kickoff.md 的範本，明確寫出寫入範圍與完成條件。
3. 每個任務合併前，自行核對：寫入範圍沒有越界、契約與 fixture 一致、相容性（舊 /heartbeat、舊轉接器、inbound Provider）沒有被破壞、沒有在程式或紀錄中留下憑證或推論正文。
4. 每批合併後在整合分支重跑該批放行條件，並把提交、環境、通過案例、待驗項目寫入 acceptance.md 的批次紀錄，同步更新 docs/tracking/implementation.md 的「對外常駐連線」表格。
5. 共用介面需要變更時，一律先由 OS01 更新契約與 fixture，再通知受影響的任務；遷移號碼 035–037 已保留，其他需要向 OS01 取號。

【驗證要求】
- Go：GATEWAY_TEST_DATABASE_URL 指向隔離 PostgreSQL，go test -race -count=1 ./...
- Python：plugins/manager 在有、無 websockets 套件兩種環境各跑一次 python3 -m unittest。
- 多實例、網路故障（中斷 45／70 秒、Proxy 拒絕升級、Proxy 60 秒逾時、滾動重啟）、負載（各 2,000 個 WebSocket 與長輪詢 session）依 implementation.md 執行。
- 真實宿主：Worker 模式與 Manager 模式各以真實 Claude Code 或 Codex 宿主完成任務。
- 不得連到 18081 或任何正式資料庫做破壞性測試。測試環境 的試行在 S5 進行，先記錄原服務版本與心跳，以新節點身分並行驗證，不要直接替換常駐節點。

【完成條件】
SA1–SA13 全部通過，或明確標示「待環境驗證」並說明缺少的條件；試行環境穩定運行 72 小時，期間沒有非預期的租約回收；架構與部署文件已更新；已合併的工作樹與工作階段已清理。

【回報格式】
每波結束回報一次：完成的任務與提交、通過的驗收案例、失敗或阻塞項目與處理方式、下一波計畫。已驗證項目與待環境驗證項目分開列出。最終回報逐條對照 OS-01～OS-13，附提交、重跑指令與證據位置。
```
