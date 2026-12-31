# 變更紀錄

v1 契約自 `1.0.0-rc.1` 起[凍結](docs/adr/0021-freeze-v1-contract-at-rc1.md)。每版列出新增、修正，以及升級時要做的事。

## 1.0.0-rc.1（尚未發布）

第一個凍結的版本。Java、Node.js SDK、Gateway 與 `corgi-bridge` 使用同一個版本號。Go SDK 獨立編號，以 v0.1.0 為相容基準，新增公開介面比對。呼叫方式、預設值與錯誤處理不變。SDK 需要 Go 1.26、Node.js 20 或 Java 17 以上。

### 新增

- Outbound 增加受管領件紀錄及取消補送。修正取消時提早歸還槽位。使用 [Bridge 監督模式](docs/guides/upstream-agent-integration.md#受管宿主的取消與退出) 回報退出與釋放，缺證時持續保留容量。

- 專案管理者可為上游 Agent 掛載指定版本的技能與 Harness。Gateway 在派工時送出全文，並記錄每次執行使用的版本。見 [ADR-0020](docs/adr/0020-resource-mounts-belong-to-agent-version.md)。
- 技能與 Harness 的版本可以撤銷，也能查詢哪些 Agent 正在使用。
- 消費端可從目錄與 `resources/v1` 讀取使用的版本。三語 SDK 提供對應的方法。
- `corgi-gateway create-admin` 建立第一位管理者。管理台與 API 可管理帳號、成員與角色。
- 登入失敗次數限制，超過時回 429 與 `Retry-After`。
- `/healthz` 與 `/readyz`，四種模式都提供。
- 所有環境設定都可用 `GATEWAY_` 變數指定，敏感值可改用 `_FILE` 從檔案讀取。
- 請求不符規格時，400 的 `detail` 指出欄位。
- 控制面錯誤可附上原因代碼 `code` 與 `params`，原有說明與狀態碼不變。三語 SDK 的 ProblemDetail 提供這兩個欄位。
- 三語 SDK 可離線驗證 Agent Card 簽章，也可設定公鑰，在名片未通過驗證時停止查件。預設不檢查，行為不變。見[驗證名片與成果](docs/guides/consumer-integration.md#驗證名片與成果)。
- 三語 SDK 可取得送件、查件、取消與串流的原始回應，並取出成果的原始位元組來驗證回條。原方法的回傳型別不變。
- 消費端可用 `usage/v1` 讀取每件任務最近一次執行的模型、Token 數與估計費用，由 Agent 自行回報。三語 SDK 預設請求，並提供 `ReportedUsage`（Go）、`Usage.reported`（Java）與 `reportedUsage`（Node.js）。見[讀取任務用量](docs/guides/consumer-integration.md#讀取任務用量)。上游 Agent 回報的內容因此會交給任務的消費端。
- 別名暫停、發布目標停用或發布新版本後，仍可用原訊息鍵查回已受理的任務。三語 SDK 新增 `RecoverTask`／`recoverTask`，不需要讀取名片。見[暫停時的查件](contracts/a2a.md#暫停時的查件)。
- README 改以英文為主並附中文版，使用、部署與串接文件的英文版在 [docs/en](docs/en)。
- 採用 Apache License 2.0。SDK、UI 套件、容器映像與發布目錄都附上 LICENSE 與 NOTICE。
- `deploy/quickstart` 可用 Docker Compose 在本機試用單一 Gateway。

### 修正

- 用量帳本改與任務完成狀態在同一交易寫入，不會再出現任務已完成但用量遺漏的空窗。帳本寫入失敗不影響任務完成。
- 帳本區分沒有回報與回報為 0 的 Token 數。管理端的費用清單輸出不變。
- Go SDK 的 `CreateSubproject` 在請求送出後斷線時不再自動重送，改為回傳錯誤。以同一個 `Idempotency-Key` 再呼叫一次，或先依 externalProjectId 查回。Java 與 Node.js 原本就不會重送。
- 授權的 `targets` 只填 `*` 時代表整個專案，與契約和管理台說明一致。先前 `*` 被當成一般別名，目錄會是空的，送件也會被拒絕。`*` 與其他別名並列時仍當成一般別名。升級前請檢查既有設定，填了 `*` 的授權會開始生效。

- 監控任務清單依時間排序時由資料庫分頁，長期間查詢明顯加快。回應內容與順序不變。
- 監控畫面以名稱取代識別碼，耗時改用秒、分、時顯示，並以文字說明缺資料的原因。相關任務先列 5 筆。
- 送件、查件與讀取名片的資料庫查詢次數減少 17% 至 33%，Direct Agent 的連線改為重用。授權判斷與回應內容不變。
- 一個緩慢的 Webhook 端點不再拖住其他事件的投遞。
- 監控畫面在分頁隱藏時停止輪詢。趨勢圖可指讀各時段數值，篩選列的按鈕與欄位對齊。
- 更新 Go、前端、Java 與容器映像的相依套件，排除已知漏洞。各執行環境的最低版本不變。
- 彙總程序會一併清除同一分鐘的重複待辦，縮短大量補登後的追趕時間。

### 從先前的開發版升級

- **資料庫**：重建，或做[一次性轉換](deploy/container/README.zh-TW.md#rc1-之前建立的站台)。
- **Redis**：鍵名加上前綴，Outbound Agent 會重新連線。
- **回條與停止證據**：`receipt/v1`、`stop/v1` 的 `nodeId` 改為 `agentId`。SDK 要與 Gateway 一起更新。
- **目錄**：移除重複的 `agentCardUrl`，改讀 `cardUrl`。
- **事件**：信封欄位改用 camelCase，只保留 `task.updated` 與 `publication.changed`。
- **管理 API**：建立群組、送審與子專案授權改回 201。群組、覆核與事件訂閱清單改為 `{"items": […]}`。移除沒有實作的操作。
- **管理台**：`VITE_ADMIN_TOKEN_LOGIN` 與 `VITE_GATEWAY_PUBLIC_URL` 不再使用，改由 Gateway 在執行時提供。
- **Go SDK**：最低版本由 1.23 提高到 1.26，與官方 `a2a-go` v2.9.0 一致。
- **Go SDK 模組路徑**：改為 `github.com/kywk/corgi/sdks/go`，與實際儲存庫相同，可直接以 `go get` 取得。使用舊路徑的程式要改匯入路徑，並移除原有的來源映射。套件名稱、型別與行為不變。Go 模組以 `sdks/go/v…` 標籤發布，第一版為 `v0.1.0`。

### 已知限制

- 工頭可以委派給尚未送審的工班，這時使用工班目前草稿的掛載。需要完整覆核時，先核准工班再開放委派。
