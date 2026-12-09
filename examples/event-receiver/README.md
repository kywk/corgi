# 消費端事件收端

範例在 `POST /events` 驗證原始 HTTP body 的 HMAC、時間戳和事件 ID，再把事件 ID 的 SHA-256 寫成持久化紀錄。同一事件重試或重送時回 204，程式重啟後會沿用紀錄目錄。

將管理台建立訂閱或輪替時顯示的簽章金鑰存入受保護的檔案，並設定檔案路徑及持久化目錄。

```sh
go run ./examples/event-receiver/cmd/receiver \
  -key-file "$CORGI_RECEIVER_KEY_FILE" \
  -state-dir "$CORGI_RECEIVER_STATE_DIR"
go test ./examples/event-receiver/...
```

正式接收時由 HTTPS 入口轉送到收端。隔離測試可在 Gateway 啟用 `GATEWAY_EVENT_ALLOW_HTTP_LOOPBACK=true`，並將訂閱 URL 設為 `http://127.0.0.1:8090/events`。輪替時可加上 `-previous-key-file` 並重新啟動收端。Gateway 會在 24 小時內並行簽章。

串接實際業務時，請在同一個持久化交易中記錄事件 ID 並完成業務寫入，提交成功後才回 2xx。[消費端事件 v1](../../contracts/consumer-events-v1.md)

## 試跑閒置處理與到期提醒

先以 Flyway 建立資料庫 schema，再由具訂閱管理權限的身分將 [訂閱範例](key-lifecycle-subscription.json) 送到 `PUT /v1/admin/event-subscriptions/key-lifecycle`。`workspace_id` 與 `project_id` 一起指定要接收 `key.idle`、`key.expiring` 和 `key.suspended` 的 Project。若要訂閱整個 Workspace，提供 `workspace_id` 並省略 `project_id`。

用已設定 `GATEWAY_DATABASE_URL` 的環境執行唯讀報表。回應中的 `action` 是預計產生的事件，`days_before_expiry` 只在到期提醒列中出現。

```sh
go run ./cmd/consumer-key-idle-report
```

確認清單後，在要執行排程的 Gateway 設定 `GATEWAY_KEY_LIFECYCLE_SWEEP=true` 並重新啟動。排程預設關閉，啟用後依既有心跳週期執行。閒置門檻依 Key 的環境與治理設定判定。到期提醒使用 30、7、1 天各區間，短效 Key 或停機後恢復會從當下所在的區間開始。

管理台 Project 的「API Keys」可用「生命週期」篩選閒置或 30 天內到期的 Key。具平台治理設定讀取權限的使用者可依目前閒置門檻篩選有效 Key。

[事件契約](../../contracts/consumer-events-v1.md#事件目錄) · [GA13 驗收](../../integration/README.md#消費端-key-閒置與到期提醒ga13)

在允許測試 fixture 複製 Flyway 資料庫的隔離環境，執行 `go test -count=1 ./integration -run '^TestGA13KeyLifecycleSweep$'` 驗證投遞。
