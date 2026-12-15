# PA02 共用案例（AT-02）

在儲存庫根目錄執行 `bash integration/testdata/availability/verify.sh`。需 Go、Node.js 20+、JDK 17+ 及 Java SDK pom 所用 Jackson 2.18.3（可設 MAVEN_REPO_LOCAL）。Java 與 Node.js 驗證每步欄位並回傳完整 JSON，比對原檔後以 Go 獨立重播。這是設計樣本，沒有連線 Gateway 或實際啟動 SDK。

- `cases.json` 的 W、W2、A～D、K、K2 都是測試代號。K 僅可用 W 的 A、B，C 未授權，D 是 W2 的同 Slug 對照。K2、reader 留給切換身分與權限測試。管理操作由 admin 執行。未存放憑證。B4 需把合成 ID 換成測試庫核發值。
- 依序跑 steps。wire 指向同名交換的 method、path、body、http 與 response。業務回應只比對受理或錯誤所需欄位，省略協定標頭。start 送出單項握手，release 釋放該回應，不增加請求。timeout 只取消等待者。握手成功到首份快照前仍禁止送件。
- edit 只改伺服器開關，poll 才更新本機快照。send 無 wire 表示本機擋下，否則以 messageId、正式專案 ID 及 alias 對應請求。advance 將 A 的觀測時間推進 90 秒，暫停自動排程，避免真實等待。可用性檢查不重送先前業務。
- expect 是該步結束時指定專案的本機狀態。visible 為已知授權別名，ready 為可送件子集。error 為拒絕原因或 null，wait_timeout、not_ready、snapshot_expired 為測試標記。events 只記快照或明確拒絕、過期造成的狀態與原因變化，以 project 代表 project.statusChanged，別名代表 agent.statusChanged，順序依樣本。啟動與授權階段直接驗 status。
- counts 為單步增量。handshake、status、admin、business 分別是握手、快照、管理與業務 HTTP 次數。execution 是模擬執行次數。上層暫停時 x 的原因也改變，恢復後仍為 target_disabled。g 在 x 停用時仍有成員 y。
