# AT-21 遙測驗收

使用隔離測試資料庫與合成流量。Prometheus 透過獨立授權的監控端點擷取指標，設定 job 為 `corgi-gateway`。將 [AT-21 規則](at21.rules.yml) 加入 Prometheus 的 `rule_files`。只有預期節點常駐連線的環境才啟用 `CorgiNodeDisconnected`，此規則以所有實例的 WebSocket 和長輪詢總數判斷全部斷線。

在儲存庫根目錄執行下列指令。PostgreSQL 案例需先設定 `GATEWAY_TEST_DATABASE_URL`，由測試工具從 Flyway 範本建立隔離資料庫。

```sh
go test ./internal/telemetry ./internal/gateway -run 'TestOTLPIsolationAndRecovery|TestMeasuredProtocolRoutes|TestPostgresMetricsCommittedLeasesAndBacklog|TestSessionMetricsExposition' -count=1 -v
promtool test rules integration/monitoring/alerts.test.yml
```

## 實機驗收流程

1. 不設定 `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` 啟動 Gateway。執行授權委派與領取，確認任務、稽核與 Prometheus 正常，沒有 OTLP 系列。
2. 設定完整 OTLP/HTTP JSON 追蹤網址，例如 `https://collector.example.invalid/v1/traces`，重啟後重做上述操作。網址不得含帳密、查詢字串或片段。確認 `corgi_gateway_otlp_sent_total` 增加。檢查 `corgi-gateway` 的 HTTP span 與 `task.commit` 子 span。跨請求以 `corgi.task.hash` 和 `corgi.attempt.hash` 關聯，值為識別碼 SHA-256 前 16 bytes 的小寫十六進位字串，僅在交易事件有對應識別碼時提供。檢查兩種輸出都沒有測試權杖、發布別名、任務原始 ID、內容或下載網址。
3. 中斷 Collector 並持續委派。確認稽核與結算仍完成，`corgi_gateway_otlp_failed_total` 上升，恢復後新資料能送達且 `CorgiOTLPLoss` 解除。背景單工每批最多 32 筆、逾時 2 秒，失敗後等 1 秒，不重送。部分拒收也計整批失敗。佇列上限 256 筆，額滿時捨棄新資料並累計 `corgi_gateway_otlp_dropped_total`，停止時捨棄待送資料。
4. 暫停事件接收端、斷開所有節點並製造遠端受理後回應遺失。持續兩分鐘後確認積壓、斷線與待對帳告警。恢復接收、重連並完成對帳，確認告警解除且未重複結算。若 `corgi_gateway_event_sample_available` 為 0，先排除資料庫讀取故障，缺值不可視為零。
