# 企業 Gateway E4 維運

涵蓋監控、告警與正式上線前的簽認項目。[企業版驗收條件](../docs/requirements/enterprise-agent-gateway/spec.md#驗收條件)

## 監控與告警

獨立 Gateway 預設關閉監控。經簽認後，在核准的監控網路設定 `GATEWAY_METRICS_ADDR` 與 `GATEWAY_METRICS_TOKEN`。權杖與管理憑證分開，長度至少 32 bytes 且不含空白。收集器以 Bearer 權杖讀取獨立監聽器的 `GET /metrics`。同主機可綁定 loopback，跨主機由私用 TLS 入口轉送。監控入口與權杖由維運人員管理。內嵌宿主可用 `OpenWithMetrics(ctx, cfg, admin)` 啟用收集，在受保護的監聽器掛載 `MetricsHandler()`。

```yaml
rule_files: [enterprise-e4-alerts.example.yml]
scrape_configs:
  - job_name: corgi-gateway
    scheme: https
    scrape_interval: 15s
    scrape_timeout: 5s
    authorization:
      type: Bearer
      credentials_file: /run/secrets/corgi_metrics_token
    static_configs:
      - targets: [gateway-1.monitoring.example, gateway-2.monitoring.example]
```

每組指標以同一個部署拓撲為單位收集。Prometheus 的 job 與 instance 標籤用於區分部署和實例，Gateway 僅輸出路由樣板、HTTP 狀態類別、租約種類及連線狀態。無匹配的路徑顯示為 `other`。樣本只包含數值與上述有限標籤。[Prometheus 指標格式](https://prometheus.io/docs/instrumenting/exposition_formats/)

| 指標（共用前綴 `corgi_gateway_`） | 查閱方式 |
| --- | --- |
| `queue_oldest_wait_seconds`、`queue_sample_available` | 量測共用 PostgreSQL 佇列中等待最久的任務，自該任務最近一次入列起算。同一資料庫的多實例快照取最大值。讀取失敗時 availability 為 `0`。 |
| `lease_issued_total`、`lease_expired_total` | 依 `kind=task`／`resource` 統計已提交的交易。Task 派工吞吐取新租約每秒速率。逾期比用同視窗的逾期與新租約增量，另保留逾期件數處理先前領取的租約。 |
| `http_requests_total`、`http_request_duration_seconds` | 以狀態類別計算 HTTP 錯誤率，並以路由直方圖算 p95。HTTP 5xx 為服務錯誤，204 領件為正常空佇列回應。用戶端在回應前取消且 Gateway 未寫出狀態時，兩項指標略過該請求。A2A 的 HTTP 統計採傳輸層狀態。 |
| `db_connections`、`db_connection_limit`、`db_pool_wait_total`、`db_pool_wait_seconds_total` | 每個 Gateway 的 Go 連線池狀態與累計等待。觀察飽和時一起查看使用中連線及等待增量。 |
| `db_advisory_lock_acquire_duration_seconds`、`db_advisory_lock_errors_total` | 取得共用交易鎖的延遲包含 PostgreSQL 往返。與 Go 連線池等待及 E0 的 PostgreSQL 端鎖等待取樣對照。 |
| `export_backlog_available`、`export_backlog_events` | 加總各有效 E3 checkpoint 的待送事件數。讀取失敗時 availability 為 `0`。快照可讀且沒有待送事件時，backlog 為 `0`。 |

佇列與外送積壓是共用資料庫的全域快照，跨實例取最大值。每個 checkpoint 依自身的 Project／Workspace 與事件篩選條件，計數 `acknowledged_id` 之後仍在外送保存期內的事件。已交付但尚未 ACK 的事件仍計入。同一事件屬於兩個訂閱時各計一次。

範例規則使用合成門檻，涵蓋佇列、派工、租約、HTTP、資料庫及匯出。正式上線前，用簽認過的負載、p95、接收者與通知時程替換範例值，再驗證整合環境可觸發及解除告警。[告警規則範例](enterprise-e4-alerts.example.yml) · [Prometheus 規則文件](https://prometheus.io/docs/prometheus/latest/configuration/alerting_rules/)

```sh
promtool check rules deploy/enterprise-e4-alerts.example.yml
promtool test rules integration/monitoring/alerts.test.yml
```

## 正式上線待簽認

| 項目 | 簽認內容 |
| --- | --- |
| 容量與告警 | 平台與 SRE 確認負載、服務目標、樣本視窗、各項門檻及通知對象。 |
| 備份與還原 | 資安、平台與 SRE 簽認備份、對應加密金鑰與實測 RPO／RTO。核對可復原的歷史、模型及帳務。 |
| 站點主機 | 由獲授權的操作者安排變更時段與入口調整。 |
