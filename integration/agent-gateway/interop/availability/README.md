# PA41 三語多專案驗收

從儲存庫根目錄執行。使用本機 HTTP 假伺服器與 B0 共用的 cases.json，無須資料庫。預設略過，指定環境變數才執行。可把測試篩選改成 `-run TestPA41/java/snapshot` 單跑一例。

```sh
CORGI_PA41=1 env -u GOROOT go test -race -count=1 -v -run TestPA41 ./integration/agent-gateway/interop
```

需要根模組指定的 Go、JDK 17 以上、Node.js 20 以上與 npm。Java 使用 Maven 本機儲存庫（可設 `MAVEN_REPO_LOCAL`）的 Jackson 2.18.3 annotations、core、databind、datatype-jsr310。Node 使用 sdks/node/node_modules 或 npm 離線快取。缺少相依套件時先依各 SDK 的 README 安裝。驅動在暫存目錄建置，直接取用工作樹內三套 SDK。

## 接入 Gateway 的 Go 測試

匯入 `github.com/whippet/corgi/integration/agent-gateway/interop`。測試先準備同一 Workspace 的兩個不同專案、具備探索和呼叫權的同一把 Key、可接受文字且回傳完成任務的 A/x、A/y、B/x。使用受信任的 HTTPS，或以本機 HTTP 測試伺服器代理到內嵌 Gateway。自簽 TLS 需三語均信任。

```go
cfg := interop.Config{
    Endpoint: server.URL, APIKey: key,
    ProjectA: slugA, ProjectB: idB, X: "x", Y: "y",
}
for _, lang := range []string{"go", "java", "node"} {
    t.Run(lang, func(t *testing.T) {
        interop.Run(t, lang, cfg, func(enabled bool) {
            setPublicationEnabled(t, idA, cfg.X, enabled)
        })
    })
}
```

由呼叫端實作範例中的管理函式，依序提交停用與恢復，確認成功後才返回。各語言循序執行，若共用資料請在測試清理時確保 A/x 恢復。每個程式只建立一個 Client，每 250 毫秒更新快照，停用後最多等 15 秒取得較新 revision 和 target_disabled。每語建置和執行共用 3 分鐘期限，管理回呼須自行限制時間。

| Config | 程式環境變數 | 值 |
| --- | --- | --- |
| Endpoint | CORGI_ENDPOINT | Gateway 根網址，不含 /v1 |
| APIKey | CORGI_API_KEY | Workspace Key 原值，不含 Bearer |
| ProjectA、ProjectB | PA41_A、PA41_B | 各自的 Slug 或正式 ID |
| X、Y | PA41_X、PA41_Y | 共用別名與 A 的另一個別名 |
| Stale | 由 stdin 選擇 | 預設 false，只有控制快照回應時才設 true |

## 訊號與計數

每個訊號獨占一行。Go 驅動讀取 stdout，管理操作完成後寫入 stdin。獨立執行可在本目錄用 `bash build.sh node "$out"`（或 go、java），out 指向新建的絕對暫存目錄。設定上表六個環境變數後在該目錄執行 `./probe`。

1. 收到 READY 代表 A/x、A/y、B/x 依序完成。停用 A/x，回覆 DISABLED。
2. 收到 BLOCKED 代表 A/x 已在本機以指定 SDK 例外拒絕，A/y 和 B/x 仍完成。恢復 A/x，回覆 ENABLED。
3. 收到 RESTORED 代表 A/x 的新請求完成且任務 ID 不同於首次。仍須確認程式結束碼為零。

舊快取案例改回覆 STALE。控制測試伺服器持續提供停用前的 A 快照，直到 A/x 新送件由 Gateway 回覆 403 target_disabled，才提供新快照。避免用睡眠猜測輪詢時機。

每語每例核對單項握手各一次、兩次管理切換、六次完成，舊快取例另有一次 403。本機阻擋的 pa41-blocked 不得抵達伺服器。假伺服器檢查專案 ID 路徑、訊息順序、唯一 messageId 並分列快照次數。真實測試由宿主另記 Gateway HTTP 和上游執行計數，確認無誤送、重播或拒絕後執行。假伺服器結果不涵蓋實際授權與派工。
